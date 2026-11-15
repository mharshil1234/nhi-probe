package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mharshil1234/nhi-probe/internal/adapter"
	adkadapter "github.com/mharshil1234/nhi-probe/internal/adapter/adk"
	codexadapter "github.com/mharshil1234/nhi-probe/internal/adapter/codex"
	"github.com/mharshil1234/nhi-probe/internal/event"
)

const (
	argsEnv      = "NHI_PROBE_TEST_ARGS"
	argSeparator = "\x1f"
	exitBudget   = 2 * time.Second
)

func TestMain(m *testing.M) {
	if joined, ok := os.LookupEnv(argsEnv); ok {
		os.Args = append([]string{"nhi-probe"}, strings.Split(joined, argSeparator)...)
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func probe(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("interrupt signals are not deliverable to a child process on windows")
	}
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), argsEnv+"="+strings.Join(args, argSeparator))
	return cmd
}

func interruptAndTime(t *testing.T, cmd *exec.Cmd) time.Duration {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	start := time.Now()
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("send interrupt: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("process exited with %v after interrupt", err)
		}
		elapsed := time.Since(start)
		t.Logf("exited %s after interrupt", elapsed)
		return elapsed
	case <-time.After(2 * exitBudget):
		_ = cmd.Process.Kill()
		<-done
		t.Fatalf("process still running %s after interrupt", 2*exitBudget)
		return 0
	}
}

func replayLines(t *testing.T) [][]byte {
	t.Helper()
	sources := []adapter.Source{
		codexadapter.New("../../captures/codex_session.jsonl"),
		adkadapter.New("../../captures/adk_trace.json"),
	}
	var lines [][]byte
	for _, src := range sources {
		err := src.Events(context.Background(), func(e event.Event) error {
			encoded, err := event.Marshal(e)
			if err != nil {
				return err
			}
			lines = append(lines, encoded)
			return nil
		})
		if err != nil {
			t.Fatalf("read %s: %v", src.Name(), err)
		}
	}
	return lines
}

func TestTraceInterruptWritesValidPartialOutputWithinBudget(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	cmd := probe(t, "trace", "-json", "-workers", "4",
		"-proxy-events", "/dev/fd/3",
		"-codex-config", "../../captures/codex_config.toml",
		"-adk-source", "../../captures/adk_coder_agent.py")
	cmd.ExtraFiles = []*os.File{reader}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = reader.Close()

	lines := replayLines(t)
	stopWriting := make(chan struct{})
	written := make(chan int, 1)
	go func() {
		defer writer.Close()
		buffered := bufio.NewWriter(writer)
		count := 0
		for cycle := 0; ; cycle++ {
			select {
			case <-stopWriting:
				written <- count
				return
			default:
			}
			for _, line := range lines {
				var e event.Event
				_ = json.Unmarshal(line, &e)
				e.Session = fmt.Sprintf("s-%d", cycle%1000)
				encoded, _ := event.Marshal(e)
				if _, err := buffered.Write(append(encoded, '\n')); err != nil {
					written <- count
					return
				}
				count++
			}
		}
	}()

	time.Sleep(500 * time.Millisecond)
	elapsed := interruptAndTime(t, cmd)
	close(stopWriting)
	if n := <-written; n == 0 {
		t.Fatal("no events were written before the interrupt")
	}

	if elapsed > exitBudget {
		t.Errorf("trace took %s to exit after interrupt, budget %s", elapsed, exitBudget)
	}
	var graph struct {
		Edges   []json.RawMessage `json:"edges"`
		Partial bool              `json:"partial"`
		Events  int               `json:"events"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &graph); err != nil {
		t.Fatalf("stdout is not valid JSON after interrupt: %v\n%s", err, stdout.String())
	}
	if !graph.Partial {
		t.Error("partial = false, want true after interrupt")
	}
	if graph.Events == 0 || len(graph.Edges) == 0 {
		t.Errorf("events = %d, edges = %d, want a non-empty partial graph", graph.Events, len(graph.Edges))
	}
	if !strings.Contains(stderr.String(), "partial but valid") {
		t.Errorf("stderr does not announce partial output:\n%s", stderr.String())
	}
}

func TestStdioProxyInterruptFlushesEventsWithinBudget(t *testing.T) {
	events := filepath.Join(t.TempDir(), "events.jsonl")
	cmd := probe(t, "proxy", "-mode", "stdio", "-command", "sleep 30",
		"-client", "codex", "-server", "github", "-session", "s-1", "-events", events)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	call := `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"get_me","arguments":{}}}` + "\n"
	if _, err := io.WriteString(stdin, call); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)

	if elapsed := interruptAndTime(t, cmd); elapsed > exitBudget {
		t.Errorf("proxy took %s to exit after interrupt, budget %s", elapsed, exitBudget)
	}
	recorded, err := os.ReadFile(events)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(recorded)), "\n")
	if len(lines) != 1 {
		t.Fatalf("recorded %d event line(s), want 1:\n%s", len(lines), recorded)
	}
	e, err := event.Unmarshal([]byte(lines[0]))
	if err != nil {
		t.Fatalf("recorded event is not valid: %v", err)
	}
	if e.Target != "mcp:github/get_me" || e.Kind != adapter.KindToolCall {
		t.Errorf("recorded event = %+v, want a get_me tool call", e)
	}
}

func TestUpstreamClientBoundsConnectionsPerHost(t *testing.T) {
	tests := []struct {
		name  string
		conns int
		want  int
	}{
		{name: "explicit", conns: 64, want: 64},
		{name: "default when unset", conns: 0, want: defaultUpstreamConns},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			transport, ok := upstreamClient(tt.conns).Transport.(*http.Transport)
			if !ok {
				t.Fatal("upstream client does not use an *http.Transport")
			}
			if transport.MaxConnsPerHost != tt.want {
				t.Errorf("MaxConnsPerHost = %d, want %d: unbounded dials pile up behind a slow upstream", transport.MaxConnsPerHost, tt.want)
			}
			if transport.MaxIdleConnsPerHost != tt.want {
				t.Errorf("MaxIdleConnsPerHost = %d, want %d", transport.MaxIdleConnsPerHost, tt.want)
			}
		})
	}
}
