package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"strconv"

	"github.com/mharshil1234/nhi-probe/internal/adapter"
	adkadapter "github.com/mharshil1234/nhi-probe/internal/adapter/adk"
	codexadapter "github.com/mharshil1234/nhi-probe/internal/adapter/codex"
	"github.com/mharshil1234/nhi-probe/internal/event"
)

func main() {
	codexPath := flag.String("codex-session", "", "real Codex rollout JSONL to replay")
	adkPath := flag.String("adk-trace", "", "real ADK Cloud Trace JSON to replay")
	out := flag.String("out", "", "output JSONL path")
	total := flag.Int("events", 1_000_000, "total events to write")
	sessions := flag.Int("sessions", 10_000, "distinct rewritten session ids")
	flag.Parse()

	if *out == "" || *total <= 0 || *sessions <= 0 {
		fmt.Fprintln(os.Stderr, "replay: -out, -events and -sessions are required")
		os.Exit(2)
	}

	base, err := loadBase(*codexPath, *adkPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "replay: %v\n", err)
		os.Exit(1)
	}
	if len(base) == 0 {
		fmt.Fprintln(os.Stderr, "replay: no base events; give -codex-session and/or -adk-trace")
		os.Exit(1)
	}

	file, err := os.Create(*out)
	if err != nil {
		fmt.Fprintf(os.Stderr, "replay: create %s: %v\n", *out, err)
		os.Exit(1)
	}
	defer file.Close()

	writer := bufio.NewWriterSize(file, 1<<20)
	written := 0
	for written < *total {
		for _, template := range base {
			if written >= *total {
				break
			}
			replica := template
			cycle := written / len(base)
			replica.Session = "s-" + strconv.Itoa(cycle%*sessions)
			replica.Span = template.Span + "-" + strconv.Itoa(cycle)
			if replica.ParentSpan != "" {
				replica.ParentSpan = template.ParentSpan + "-" + strconv.Itoa(cycle)
			}
			encoded, marshalErr := event.Marshal(replica)
			if marshalErr != nil {
				fmt.Fprintf(os.Stderr, "replay: %v\n", marshalErr)
				os.Exit(1)
			}
			if _, writeErr := writer.Write(append(encoded, '\n')); writeErr != nil {
				fmt.Fprintf(os.Stderr, "replay: write: %v\n", writeErr)
				os.Exit(1)
			}
			written++
		}
	}
	if err := writer.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "replay: flush: %v\n", err)
		os.Exit(1)
	}

	info, _ := file.Stat()
	fmt.Printf("wrote %d events from %d real base event(s) across %d session(s), %.1f MiB\n",
		written, len(base), *sessions, float64(info.Size())/(1<<20))
}

func loadBase(codexPath, adkPath string) ([]event.Event, error) {
	var sources []adapter.Source
	if codexPath != "" {
		sources = append(sources, codexadapter.New(codexPath))
	}
	if adkPath != "" {
		sources = append(sources, adkadapter.New(adkPath))
	}

	var base []event.Event
	for _, source := range sources {
		if err := source.Events(context.Background(), func(e event.Event) error {
			base = append(base, e)
			return nil
		}); err != nil {
			return nil, err
		}
	}
	return base, nil
}
