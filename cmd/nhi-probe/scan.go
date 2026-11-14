package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/mharshil1234/nhi-probe/internal/scan"
	adkscan "github.com/mharshil1234/nhi-probe/internal/scan/adk"
	codexscan "github.com/mharshil1234/nhi-probe/internal/scan/codex"
)

func runScan(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("scan", flag.ContinueOnError)
	codexConfig := flags.String("codex-config", "", "path to a Codex config.toml")
	adkSources := flags.String("adk-source", "", "comma separated ADK agent source files")
	asJSON := flags.Bool("json", false, "emit JSON instead of a table")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("parse scan flags: %w", err)
	}

	result := &scan.Result{}
	add := func(w scan.Wiring) error {
		result.Add(w)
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
	result.Sort()

	if *asJSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(result.Wirings)
	}

	writer := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
	fmt.Fprintln(writer, "AGENT\tSERVER\tTRANSPORT\tENV VAR\tRESOLUTION\tFINGERPRINT")
	for _, w := range result.Wirings {
		fingerprint := w.Fingerprint
		if fingerprint == "" {
			fingerprint = "-"
		}
		fmt.Fprintf(writer, "%s\t%s\t%s\t%s\t%s\t%s\n",
			w.Agent, w.Server, w.Transport, w.EnvVar, w.Resolution, fingerprint)
	}
	if err := writer.Flush(); err != nil {
		return fmt.Errorf("write scan table: %w", err)
	}
	fmt.Fprintf(os.Stderr, "\n%d wiring(s), %d distinct fingerprint(s)\n",
		len(result.Wirings), len(result.Fingerprints()))
	return nil
}
