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

func TestParseLabAgents(t *testing.T) {
	tests := []struct {
		name      string
		path      string
		agent     string
		server    string
		transport string
		url       string
		envVar    string
		tools     []string
	}{
		{
			name: "github over http", path: fixture,
			agent: "coder_agent", server: "github", transport: "streamable-http",
			url: "https://api.githubcopilot.com/mcp/", envVar: "GITHUB_PAT_CODER",
			tools: []string{"add_issue_comment", "get_me", "issue_read", "issue_write", "list_issues"},
		},
		{
			name: "github through a loopback proxy keeps its server name", path: "../testdata/adk_coder_agent_proxied.py",
			agent: "coder_agent", server: "github", transport: "streamable-http",
			url: "http://127.0.0.1:8808/", envVar: "GITHUB_PAT_CODER",
			tools: []string{"add_issue_comment", "get_me", "issue_read", "issue_write", "list_issues"},
		},
		{
			name: "notion over stdio with the token in the child env", path: "../testdata/adk_notion_agent.py",
			agent: "notion_agent", server: "notion", transport: "stdio", envVar: "NOTION_TOKEN",
			tools: []string{"API-get-block-children", "API-get-self", "API-post-search", "API-retrieve-a-page", "API-retrieve-page-markdown"},
		},
		{
			name: "slack picks the token, not the team id or the proxy path", path: "../testdata/adk_slack_agent.py",
			agent: "slack_agent", server: "slack", transport: "stdio", envVar: "SLACK_BOT_TOKEN",
			tools: []string{"slack_get_channel_history", "slack_get_thread_replies", "slack_list_channels", "slack_post_message"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := collect(t, tt.path)
			if len(got) != 1 {
				t.Fatalf("Parse() returned %d wirings, want 1", len(got))
			}
			w := got[0]
			want := scan.Wiring{
				Agent: tt.agent, Server: tt.server, Transport: tt.transport, URL: tt.url,
				EnvVar: tt.envVar, Resolution: scan.ResolutionEnvName, Tools: tt.tools, ConfigPath: tt.path,
			}
			if !reflect.DeepEqual(w, want) {
				t.Errorf("wiring =\n %+v\nwant\n %+v", w, want)
			}
		})
	}
}

func TestParseLeavesUnplumbedEnvLookupsAsReferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.py")
	source := `import os
binary = os.environ.get("NHI_PROBE_BIN", "/usr/local/bin/nhi-probe")
notion_tools = McpToolset(
    connection_params=StdioConnectionParams(
        server_params=StdioServerParameters(command=binary, args=[]),
    ),
)
notion_agent = Agent(name="notion_agent", tools=[notion_tools])
`
	if err := os.WriteFile(path, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	got := collect(t, path)
	if len(got) != 1 {
		t.Fatalf("Parse() returned %d wirings, want 1", len(got))
	}
	if got[0].Resolution != scan.ResolutionReference {
		t.Errorf("resolution = %q, want %q: a lookup that never reaches a credential slot is only a reference", got[0].Resolution, scan.ResolutionReference)
	}
}
