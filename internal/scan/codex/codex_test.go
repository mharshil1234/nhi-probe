package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mharshil1234/nhi-probe/internal/redact"
	"github.com/mharshil1234/nhi-probe/internal/scan"
	"github.com/mharshil1234/nhi-probe/internal/testsecret"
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
	if len(got) != 3 {
		t.Fatalf("Parse() returned %d wirings, want 3", len(got))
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

func TestParseStopsAtEnvVarNameForRemoteServers(t *testing.T) {
	for _, w := range collect(t, fixture) {
		if w.Transport != "streamable-http" {
			continue
		}
		if w.Resolution != scan.ResolutionEnvName {
			t.Errorf("%s resolution = %q, want %q", w.Server, w.Resolution, scan.ResolutionEnvName)
		}
		if w.Fingerprint != "" {
			t.Errorf("%s fingerprint = %q, want empty because the value is never read", w.Server, w.Fingerprint)
		}
		if w.Masked != "" {
			t.Errorf("%s masked = %q, want empty because the value is never read", w.Server, w.Masked)
		}
	}
}

func TestParseResolvesEveryServer(t *testing.T) {
	want := map[string]struct {
		envVar     string
		transport  string
		resolution scan.Resolution
	}{
		"github": {"GITHUB_PERSONAL_ACCESS_TOKEN", "streamable-http", scan.ResolutionEnvName},
		"notion": {"NOTION_TOKEN", "stdio", scan.ResolutionEnvName},
		"slack":  {"SLACK_BOT_TOKEN", "stdio", scan.ResolutionEnvName},
	}
	for _, w := range collect(t, fixture) {
		expected, ok := want[w.Server]
		if !ok {
			t.Errorf("unexpected server %q", w.Server)
			continue
		}
		if w.EnvVar != expected.envVar {
			t.Errorf("%s env var = %q, want %q", w.Server, w.EnvVar, expected.envVar)
		}
		if w.Transport != expected.transport {
			t.Errorf("%s transport = %q, want %q", w.Server, w.Transport, expected.transport)
		}
		if w.Resolution != expected.resolution {
			t.Errorf("%s resolution = %q, want %q", w.Server, w.Resolution, expected.resolution)
		}
		delete(want, w.Server)
	}
	for server := range want {
		t.Errorf("server %q missing from wirings", server)
	}
}

func inlineSecretConfig(t *testing.T) (string, string) {
	t.Helper()
	token := testsecret.Slack("2411443154-4287713491237-GkqRiNwVoZeFzLbTxHsMdJuP")
	path := filepath.Join(t.TempDir(), "config.toml")
	content := "[mcp_servers.slack]\ncommand = \"npx\"\nenv = { SLACK_BOT_TOKEN = \"" + token + "\", SLACK_TEAM_ID = \"T04ABCDEFGH\" }\n"
	if err := writeFile(path, content); err != nil {
		t.Fatal(err)
	}
	return path, token
}

func TestParseFingerprintsInlineEnvSecret(t *testing.T) {
	path, token := inlineSecretConfig(t)
	got := collect(t, path)
	if len(got) != 1 {
		t.Fatalf("Parse() returned %d wirings, want 1", len(got))
	}
	slack := got[0]
	if slack.Resolution != scan.ResolutionValue {
		t.Errorf("resolution = %q, want %q", slack.Resolution, scan.ResolutionValue)
	}
	if slack.EnvVar != "SLACK_BOT_TOKEN" {
		t.Errorf("env var = %q, want SLACK_BOT_TOKEN", slack.EnvVar)
	}
	if slack.Provider != "slack" {
		t.Errorf("provider = %q, want slack", slack.Provider)
	}
	if slack.Fingerprint != redact.Fingerprint(token) {
		t.Errorf("fingerprint = %q, want %q", slack.Fingerprint, redact.Fingerprint(token))
	}
	if slack.Masked != redact.Mask(token) {
		t.Errorf("masked = %q, want %q", slack.Masked, redact.Mask(token))
	}
}

func TestParseResolvesPassthroughEnvVarNames(t *testing.T) {
	for _, w := range collect(t, fixture) {
		if w.Server != "slack" {
			continue
		}
		if w.EnvVar != "SLACK_BOT_TOKEN" {
			t.Errorf("env var = %q, want SLACK_BOT_TOKEN from env_vars", w.EnvVar)
		}
		if w.Resolution != scan.ResolutionEnvName {
			t.Errorf("resolution = %q, want %q: env_vars names a variable but holds no value", w.Resolution, scan.ResolutionEnvName)
		}
		if w.Fingerprint != "" {
			t.Errorf("fingerprint = %q, want empty: env_vars never carries a value", w.Fingerprint)
		}
	}
}

func TestParseResolvesRedactedEnvVarByName(t *testing.T) {
	for _, w := range collect(t, fixture) {
		if w.Server != "notion" {
			continue
		}
		if w.EnvVar != "NOTION_TOKEN" {
			t.Errorf("env var = %q, want NOTION_TOKEN", w.EnvVar)
		}
		if w.Resolution != scan.ResolutionEnvName {
			t.Errorf("resolution = %q, want %q for a redacted value", w.Resolution, scan.ResolutionEnvName)
		}
		if w.Fingerprint != "" {
			t.Errorf("fingerprint = %q, want empty for a redacted value", w.Fingerprint)
		}
	}
}

func TestParseSkipsEnvValuesThatAreNotSecrets(t *testing.T) {
	for _, w := range collect(t, fixture) {
		if w.EnvVar == "SLACK_TEAM_ID" {
			t.Errorf("SLACK_TEAM_ID emitted as a credential wiring")
		}
	}
}

func TestParseNeverReturnsAFullSecret(t *testing.T) {
	path, token := inlineSecretConfig(t)
	for _, w := range collect(t, path) {
		for _, field := range []string{w.EnvVar, w.Fingerprint, w.Masked, w.URL, w.Provider, w.ConfigPath} {
			if strings.Contains(field, token) {
				t.Errorf("wiring for %s leaked the full secret in %q", w.Server, field)
			}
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
