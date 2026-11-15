package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sync"
	"time"

	"github.com/mharshil1234/nhi-probe/internal/event"
	"github.com/mharshil1234/nhi-probe/internal/proxy"
)

func runProxy(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("proxy", flag.ContinueOnError)
	mode := flags.String("mode", "stdio", "transport: stdio or http")
	upstream := flags.String("upstream", "", "upstream MCP URL (http mode)")
	listen := flags.String("listen", "127.0.0.1:8808", "listen address (http mode)")
	command := flags.String("command", "", "upstream MCP command to launch (stdio mode)")
	client := flags.String("client", "unknown", "client agent name recorded on events")
	server := flags.String("server", "unknown", "MCP server name recorded on events")
	session := flags.String("session", "", "session id recorded on events")
	eventsPath := flags.String("events", "", "append recorded events as JSONL to this path")
	includeEnv := flags.Bool("include-env", false, "fingerprint credentials in this process environment")
	upstreamConns := flags.Int("upstream-conns", defaultUpstreamConns, "upstream connections per host, idle and active (http mode)")
	cpuProfile := flags.String("cpuprofile", "", "write a CPU profile to this path")
	memProfile := flags.String("memprofile", "", "write a heap profile to this path on exit")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("parse proxy flags: %w", err)
	}

	if *cpuProfile != "" {
		stop, err := startCPUProfile(*cpuProfile)
		if err != nil {
			return err
		}
		defer stop()
	}
	if *memProfile != "" {
		defer func() {
			if err := writeHeapProfile(*memProfile); err != nil {
				fmt.Fprintf(os.Stderr, "nhi-probe: %v\n", err)
			}
		}()
	}
	stats := startStats()
	defer stats.report("proxy", 0, "")

	sink, closeSink, err := eventSink(*eventsPath)
	if err != nil {
		return err
	}
	defer closeSink()

	opts := proxy.Options{
		Client:  *client,
		Server:  *server,
		Session: *session,
		Emit:    sink,
	}
	if *includeEnv {
		opts.Env = os.Environ()
	}

	switch *mode {
	case "stdio":
		return runStdioProxy(ctx, opts, *command)
	case "http":
		return runHTTPProxy(ctx, opts, *upstream, *listen, *upstreamConns)
	default:
		return fmt.Errorf("unknown mode %q: %w", *mode, errUsage)
	}
}

const (
	defaultUpstreamConns = 1024
	flushInterval        = 250 * time.Millisecond
	drainBudget          = 1500 * time.Millisecond
	childWaitDelay       = 500 * time.Millisecond
)

func upstreamClient(conns int) *http.Client {
	if conns <= 0 {
		conns = defaultUpstreamConns
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConns = conns
	transport.MaxIdleConnsPerHost = conns
	transport.MaxConnsPerHost = conns
	transport.IdleConnTimeout = 90 * time.Second
	return &http.Client{Transport: transport}
}

func eventSink(path string) (func(event.Event) error, func(), error) {
	if path == "" {
		return func(event.Event) error { return nil }, func() {}, nil
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, nil, fmt.Errorf("open events file %s: %w", path, err)
	}
	buffered := bufio.NewWriterSize(file, 1<<20)
	var mu sync.Mutex
	emit := func(e event.Event) error {
		encoded, marshalErr := event.Marshal(e)
		if marshalErr != nil {
			return marshalErr
		}
		mu.Lock()
		defer mu.Unlock()
		if _, writeErr := buffered.Write(append(encoded, '\n')); writeErr != nil {
			return fmt.Errorf("write event: %w", writeErr)
		}
		return nil
	}
	done := make(chan struct{})
	var flushing sync.WaitGroup
	flushing.Add(1)
	go func() {
		defer flushing.Done()
		ticker := time.NewTicker(flushInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				mu.Lock()
				_ = buffered.Flush()
				mu.Unlock()
			case <-done:
				return
			}
		}
	}()

	return emit, func() {
		close(done)
		flushing.Wait()
		mu.Lock()
		defer mu.Unlock()
		_ = buffered.Flush()
		_ = file.Close()
	}, nil
}

func runStdioProxy(ctx context.Context, opts proxy.Options, command string) error {
	if command == "" {
		return fmt.Errorf("stdio mode needs -command: %w", errUsage)
	}

	child := exec.CommandContext(ctx, "sh", "-c", command)
	child.Stderr = os.Stderr
	child.WaitDelay = childWaitDelay
	upstreamIn, err := child.StdinPipe()
	if err != nil {
		return fmt.Errorf("upstream stdin: %w", err)
	}
	upstreamOut, err := child.StdoutPipe()
	if err != nil {
		return fmt.Errorf("upstream stdout: %w", err)
	}
	if err := child.Start(); err != nil {
		return fmt.Errorf("start upstream %q: %w", command, err)
	}

	runErr := proxy.NewStdio(opts).Run(ctx, proxy.Streams{
		ClientIn:    os.Stdin,
		ClientOut:   os.Stdout,
		UpstreamIn:  upstreamIn,
		UpstreamOut: upstreamOut,
	})
	_ = upstreamIn.Close()
	waitErr := child.Wait()

	if runErr != nil {
		return runErr
	}
	if waitErr != nil && ctx.Err() == nil {
		return fmt.Errorf("upstream exited: %w", waitErr)
	}
	return nil
}

func runHTTPProxy(ctx context.Context, opts proxy.Options, upstream, listen string, upstreamConns int) error {
	if upstream == "" {
		return fmt.Errorf("http mode needs -upstream: %w", errUsage)
	}

	handler, err := proxy.NewHTTP(opts, upstream, upstreamClient(upstreamConns))
	if err != nil {
		return err
	}

	listener, err := net.Listen("tcp", listen)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", listen, err)
	}

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		fmt.Fprintf(os.Stderr, "proxy listening on %s, forwarding to %s\n", listener.Addr(), upstream)
		serveErr <- server.Serve(listener)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), drainBudget)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown proxy: %w", err)
		}
		return nil
	case err := <-serveErr:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve proxy: %w", err)
	}
}
