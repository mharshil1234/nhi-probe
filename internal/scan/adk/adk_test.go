package adk

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mharshil1234/nhi-probe/internal/scan"
)

const fixture = "../testdata/adk_coder_agent.py"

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

func TestParseRealAgentSource(t *testing.T) {
	got := collect(t, fixture)
	if len(got) != 1 {
		t.Fatalf("Parse() returned %d wirings, want 1", len(got))
	}
	w := got[0]
	if w.Agent != "coder_agent" {
		t.Errorf("agent = %q, want coder_agent", w.Agent)
	}
	if w.EnvVar != "GITHUB_PAT_CODER" {
		t.Errorf("env var = %q, want GITHUB_PAT_CODER", w.EnvVar)
	}
	if w.Server != "github" {
		t.Errorf("server = %q, want github", w.Server)
	}
	if w.URL != "https://api.githubcopilot.com/mcp/" {
		t.Errorf("url = %q, want the remote MCP endpoint", w.URL)
	}
	if w.Transport != "streamable-http" {
		t.Errorf("transport = %q, want streamable-http", w.Transport)
	}
}

func TestParseCapturesToolFilter(t *testing.T) {
	got := collect(t, fixture)
	want := []string{"add_issue_comment", "get_me", "issue_read", "issue_write", "list_issues"}
	if !reflect.DeepEqual(got[0].Tools, want) {
		t.Errorf("tools = %v, want %v", got[0].Tools, want)
	}
}

func TestParseStopsAtEnvVarName(t *testing.T) {
	for _, w := range collect(t, fixture) {
		if w.Resolution != scan.ResolutionEnvName {
			t.Errorf("resolution = %q, want %q", w.Resolution, scan.ResolutionEnvName)
		}
		if w.Fingerprint != "" || w.Masked != "" {
			t.Errorf("wiring carries credential material: fingerprint=%q masked=%q", w.Fingerprint, w.Masked)
		}
	}
}

func TestParseDistinguishesCredentialFromCodex(t *testing.T) {
	got := collect(t, fixture)
	if got[0].EnvVar == "GITHUB_PERSONAL_ACCESS_TOKEN" {
		t.Error("ADK agent must not share the Codex env var; the lab uses two separate PATs")
	}
}

func TestParseIgnoresSourceWithoutCredential(t *testing.T) {
	path := filepath.Join(t.TempDir(), "plain.py")
	if err := os.WriteFile(path, []byte("from google.adk.agents import Agent\n\nroot = Agent(name=\"root_agent\")\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := collect(t, path); len(got) != 0 {
		t.Errorf("Parse() returned %d wirings, want 0 for a source with no credential", len(got))
	}
}

func TestServerFromURL(t *testing.T) {
	tests := []struct {
		name string
		url  string
		want string
	}{
		{name: "github copilot mcp", url: "https://api.githubcopilot.com/mcp/", want: "github"},
		{name: "other host", url: "https://api.notion.com/v1/", want: "notion"},
		{name: "no scheme", url: "githubcopilot.com", want: ""},
		{name: "empty", url: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := serverFromURL(tt.url); got != tt.want {
				t.Errorf("serverFromURL(%q) = %q, want %q", tt.url, got, tt.want)
			}
		})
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
	err := New().Parse(context.Background(), filepath.Join(t.TempDir(), "absent.py"), func(scan.Wiring) error { return nil })
	if err == nil {
		t.Fatal("Parse() error = nil, want error for missing file")
	}
}

func TestParserName(t *testing.T) {
	var _ scan.Parser = New()
	if got := New().Name(); got != "adk-source" {
		t.Errorf("Name() = %q, want adk-source", got)
	}
}
