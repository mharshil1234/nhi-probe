package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/mharshil1234/nhi-probe/internal/scan"
)

const fixture = "../testdata/codex_config.toml"

func collect(t *testing.T, path string) []scan.Wiring {
	t.Helper()
	var got []scan.Wiring
	if err := New().Parse(context.Background(), path, func(w scan.Wiring) error {
		got = append(got, w)
		return nil
	}); err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	return got
}

func TestParseRealConfig(t *testing.T) {
	got := collect(t, fixture)
	if len(got) != 1 {
		t.Fatalf("Parse() returned %d wirings, want 1", len(got))
	}
	w := got[0]
	if w.Agent != "codex" {
		t.Errorf("agent = %q, want codex", w.Agent)
	}
	if w.Server != "github" {
		t.Errorf("server = %q, want github", w.Server)
	}
	if w.EnvVar != "GITHUB_PERSONAL_ACCESS_TOKEN" {
		t.Errorf("env var = %q, want GITHUB_PERSONAL_ACCESS_TOKEN", w.EnvVar)
	}
	if w.URL != "https://api.githubcopilot.com/mcp/" {
		t.Errorf("url = %q, want the remote MCP endpoint", w.URL)
	}
	if w.Transport != "streamable-http" {
		t.Errorf("transport = %q, want streamable-http for a url-based server", w.Transport)
	}
}

func TestParseStopsAtEnvVarName(t *testing.T) {
	for _, w := range collect(t, fixture) {
		if w.Resolution != scan.ResolutionEnvName {
			t.Errorf("resolution = %q, want %q", w.Resolution, scan.ResolutionEnvName)
		}
		if w.Fingerprint != "" {
			t.Errorf("fingerprint = %q, want empty because the value is never read", w.Fingerprint)
		}
		if w.Masked != "" {
			t.Errorf("masked = %q, want empty because the value is never read", w.Masked)
		}
	}
}

func TestParseRecordsConfigPath(t *testing.T) {
	for _, w := range collect(t, fixture) {
		if w.ConfigPath != fixture {
			t.Errorf("config path = %q, want %q", w.ConfigPath, fixture)
		}
	}
}

func TestTrustedProjects(t *testing.T) {
	got, err := New().TrustedProjects(fixture)
	if err != nil {
		t.Fatalf("TrustedProjects() error = %v", err)
	}
	if got != 3 {
		t.Errorf("TrustedProjects() = %d, want 3", got)
	}
}

func TestParsePropagatesEmitError(t *testing.T) {
	sentinel := errors.New("sentinel")
	err := New().Parse(context.Background(), fixture, func(scan.Wiring) error { return sentinel })
	if !errors.Is(err, sentinel) {
		t.Fatalf("Parse() error = %v, want wrapped sentinel", err)
	}
}

func TestParseHonoursCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := New().Parse(ctx, fixture, func(scan.Wiring) error { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Parse() error = %v, want wrapped context.Canceled", err)
	}
}

func TestParseMissingFile(t *testing.T) {
	err := New().Parse(context.Background(), filepath.Join(t.TempDir(), "absent.toml"), func(scan.Wiring) error { return nil })
	if err == nil {
		t.Fatal("Parse() error = nil, want error for missing file")
	}
}

func TestParseMalformedConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "broken.toml")
	if err := writeFile(path, "[mcp_servers.github\nurl = "); err != nil {
		t.Fatal(err)
	}
	err := New().Parse(context.Background(), path, func(scan.Wiring) error { return nil })
	if err == nil {
		t.Fatal("Parse() error = nil, want decode error")
	}
}

func TestParserName(t *testing.T) {
	var _ scan.Parser = New()
	if got := New().Name(); got != "codex-config" {
		t.Errorf("Name() = %q, want codex-config", got)
	}
}

func writeFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o600)
}
