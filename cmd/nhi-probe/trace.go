package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/mharshil1234/nhi-probe/internal/adapter"
	adkadapter "github.com/mharshil1234/nhi-probe/internal/adapter/adk"
	codexadapter "github.com/mharshil1234/nhi-probe/internal/adapter/codex"
	"github.com/mharshil1234/nhi-probe/internal/adapter/proxylog"
	"github.com/mharshil1234/nhi-probe/internal/scan"
	adkscan "github.com/mharshil1234/nhi-probe/internal/scan/adk"
	codexscan "github.com/mharshil1234/nhi-probe/internal/scan/codex"
	"github.com/mharshil1234/nhi-probe/internal/trace"
)

func runTrace(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("trace", flag.ContinueOnError)
	codexSessions := flags.String("codex-session", "", "comma separated Codex rollout JSONL files")
	adkTraces := flags.String("adk-trace", "", "comma separated ADK Cloud Trace JSON files")
	proxyLogs := flags.String("proxy-events", "", "comma separated proxy event JSONL files")
	codexConfig := flags.String("codex-config", "", "path to a Codex config.toml for credential wiring")
	adkSources := flags.String("adk-source", "", "comma separated ADK agent source files for credential wiring")
	workers := flags.Int("workers", trace.DefaultWorkers, "session shard workers")
	decoders := flags.Int("decoders", 0, "decode workers per source (0 = same as -workers)")
	buffer := flags.Int("buffer", trace.DefaultBuffer, "bounded channel capacity per stage")
	asJSON := flags.Bool("json", false, "emit JSON instead of a table")
	cpuProfile := flags.String("cpuprofile", "", "write a CPU profile to this path")
	memProfile := flags.String("memprofile", "", "write a heap profile to this path")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("parse trace flags: %w", err)
	}

	if *decoders <= 0 {
		*decoders = *workers
	}

	wiring := &scan.Result{}
	add := func(w scan.Wiring) error {
		wiring.Add(w)
		return nil
	}
	if *codexConfig != "" {
		if err := codexscan.New().Parse(ctx, *codexConfig, add); err != nil {
			return err
		}
	}
	for _, path := range splitList(*adkSources) {
		if err := adkscan.New().Parse(ctx, path, add); err != nil {
			return err
		}
	}
	wiring.Sort()

	var sources []adapter.Source
	for _, path := range splitList(*codexSessions) {
		sources = append(sources, codexadapter.New(path))
	}
	for _, path := range splitList(*adkTraces) {
		sources = append(sources, adkadapter.New(path))
	}
	for _, path := range splitList(*proxyLogs) {
		sources = append(sources, proxylog.NewWithWorkers(path, *decoders))
	}
	if len(sources) == 0 {
		return fmt.Errorf("no sources given: %w", errUsage)
	}

	if *cpuProfile != "" {
		stop, err := startCPUProfile(*cpuProfile)
		if err != nil {
			return err
		}
		defer stop()
	}

	stats := startStats()
	graph, err := trace.New(trace.Config{Workers: *workers, Buffer: *buffer}, wiring, sources...).Run(ctx)
	if err != nil {
		return err
	}
	defer stats.report(fmt.Sprintf("trace at %d worker(s)", *workers), graph.Events, "events")

	if *asJSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		if encodeErr := encoder.Encode(graph); encodeErr != nil {
			return fmt.Errorf("encode graph: %w", encodeErr)
		}
	} else if err := printGraph(graph); err != nil {
		return err
	}

	if graph.Partial {
		fmt.Fprintln(os.Stderr, "\ninterrupted: output above is partial but valid")
	}
	if *memProfile != "" {
		if err := writeHeapProfile(*memProfile); err != nil {
			return err
		}
	}
	return nil
}

const seenLayout = "2006-01-02 15:04:05"

func printGraph(graph trace.Graph) error {
	writer := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
	fmt.Fprintln(writer, "NHI\tAGENT\tUSE\tCALLS\tINFERRED\tFIRST SEEN (UTC)\tLAST SEEN (UTC)\tPATH")
	for _, e := range graph.Edges {
		nhi := e.NHI
		if e.Alias != "" {
			nhi += " (" + e.Alias + ")"
		}
		fmt.Fprintf(writer, "%s\t%s\t%s\t%d\t%t\t%s\t%s\t%s\n",
			nhi, e.Agent, e.Use, e.Calls, e.Inferred,
			e.FirstSeen.UTC().Format(seenLayout), e.LastSeen.UTC().Format(seenLayout), e.Path)
	}
	if err := writer.Flush(); err != nil {
		return fmt.Errorf("write edge table: %w", err)
	}

	for _, r := range graph.Reconciled {
		fmt.Fprintf(os.Stderr, "reconciled %s to %s (observed on %s against %s)\n",
			r.Reference, r.Fingerprint, r.Agent, r.Server)
	}

	if len(graph.Risks) > 0 {
		fmt.Println()
		riskWriter := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
		fmt.Fprintln(riskWriter, "RISK\tSEVERITY\tNHI\tAGENTS\tDETAIL")
		for _, r := range graph.Risks {
			fmt.Fprintf(riskWriter, "%s\t%s\t%s\t%s\t%s\n",
				r.Kind, r.Severity, r.NHI, strings.Join(r.Agents, ","), r.Detail)
		}
		if err := riskWriter.Flush(); err != nil {
			return fmt.Errorf("write risk table: %w", err)
		}
	}

	fmt.Fprintf(os.Stderr, "\n%d edge(s), %d risk(s) from %d session(s) and %d event(s)\n",
		len(graph.Edges), len(graph.Risks), graph.Sessions, graph.Events)
	return nil
}

func splitList(value string) []string {
	var out []string
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}
