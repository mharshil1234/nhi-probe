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
	roots := flags.String("root", "", "comma separated directory trees to walk for plaintext secrets")
	workers := flags.Int("workers", scan.DefaultWalkWorkers, "workers for the directory walk")
	asJSON := flags.Bool("json", false, "emit JSON instead of a table")
	cpuProfile := flags.String("cpuprofile", "", "write a CPU profile to this path")
	memProfile := flags.String("memprofile", "", "write a heap profile to this path")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("parse scan flags: %w", err)
	}

	if *cpuProfile != "" {
		stop, err := startCPUProfile(*cpuProfile)
		if err != nil {
			return err
		}
		defer stop()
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

	var secrets []scan.Secret
	var stats scan.WalkStats
	if targets := splitList(*roots); len(targets) > 0 {
		timing := startStats()
		walker := scan.NewWalker(*workers)
		seen := make(map[string]bool)
		for _, target := range targets {
			found, walked, err := walker.Walk(ctx, target)
			if err != nil {
				return err
			}
			for _, secret := range found {
				if seen[secret.Fingerprint] {
					continue
				}
				seen[secret.Fingerprint] = true
				secrets = append(secrets, secret)
			}
			stats.FilesSeen += walked.FilesSeen
			stats.FilesScanned += walked.FilesScanned
			stats.BytesScanned += walked.BytesScanned
		}
		fmt.Fprintf(os.Stderr, "walked %d file(s) across %d root(s), scanned %d (%.2f GiB of text)\n",
			stats.FilesSeen, len(targets), stats.FilesScanned, float64(stats.BytesScanned)/(1<<30))
		timing.report(fmt.Sprintf("scan at %d worker(s)", *workers), int(stats.FilesScanned), "files")
		if *memProfile != "" {
			if err := writeHeapProfile(*memProfile); err != nil {
				return err
			}
		}
	}

	partial := ctx.Err() != nil
	if *asJSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(struct {
			Wirings []scan.Wiring `json:"wirings"`
			Secrets []scan.Secret `json:"secrets"`
			Partial bool          `json:"partial"`
		}{Wirings: result.Wirings, Secrets: secrets, Partial: partial}); err != nil {
			return fmt.Errorf("encode scan result: %w", err)
		}
		if partial {
			fmt.Fprintln(os.Stderr, "interrupted: output above is partial but valid")
		}
		return nil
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
	if len(secrets) > 0 {
		fmt.Println()
		secretWriter := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
		fmt.Fprintln(secretWriter, "PROVIDER\tFINGERPRINT\tMASKED\tPATH")
		for _, s := range secrets {
			fmt.Fprintf(secretWriter, "%s\t%s\t%s\t%s:%d\n", s.Provider, s.Fingerprint, s.Masked, s.Path, s.Line)
		}
		if err := secretWriter.Flush(); err != nil {
			return fmt.Errorf("write secret table: %w", err)
		}
	}

	fmt.Fprintf(os.Stderr, "\n%d wiring(s), %d plaintext secret(s), %d distinct fingerprint(s)\n",
		len(result.Wirings), len(secrets), len(result.Fingerprints()))
	if partial {
		fmt.Fprintln(os.Stderr, "interrupted: output above is partial but valid")
	}
	return nil
}
