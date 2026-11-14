package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"
)

const shutdownBudget = 2 * time.Second

var errUsage = errors.New("usage")

func main() {
	if err := run(os.Args[1:]); err != nil {
		if errors.Is(err, errUsage) {
			usage()
			os.Exit(2)
		}
		fmt.Fprintf(os.Stderr, "nhi-probe: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errUsage
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go watchdog(ctx)

	switch args[0] {
	case "scan":
		return runScan(ctx, args[1:])
	case "proxy":
		return runProxy(ctx, args[1:])
	case "trace":
		return runTrace(ctx, args[1:])
	case "-h", "--help", "help":
		usage()
		return nil
	default:
		return fmt.Errorf("unknown command %q: %w", args[0], errUsage)
	}
}

func watchdog(ctx context.Context) {
	<-ctx.Done()
	timer := time.NewTimer(shutdownBudget)
	defer timer.Stop()
	<-timer.C
	fmt.Fprintf(os.Stderr, "nhi-probe: shutdown exceeded %s, exiting\n", shutdownBudget)
	os.Exit(0)
}

func usage() {
	fmt.Fprint(os.Stderr, `nhi-probe maps which agent used which credential.

usage:
  nhi-probe scan   [flags]   parse agent configs and report credential wiring
  nhi-probe proxy  [flags]   run a transparent MCP proxy and record tool calls
  nhi-probe trace  [flags]   build the credential consumption graph

run a command with -h for its flags.
`)
}
