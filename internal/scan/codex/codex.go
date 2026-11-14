package codex

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/mharshil1234/nhi-probe/internal/detect"
	"github.com/mharshil1234/nhi-probe/internal/scan"
)

const (
	parserName = "codex-config"
	agentName  = "codex"
)

type Parser struct{}

func New() Parser {
	return Parser{}
}

func (Parser) Name() string {
	return parserName
}

type config struct {
	MCPServers map[string]server `toml:"mcp_servers"`
	Projects   map[string]struct {
		TrustLevel string `toml:"trust_level"`
	} `toml:"projects"`
}

type server struct {
	URL               string            `toml:"url"`
	Command           string            `toml:"command"`
	BearerTokenEnvVar string            `toml:"bearer_token_env_var"`
	Env               map[string]string `toml:"env"`
	EnvVars           []string          `toml:"env_vars"`
}

func (s server) transport() string {
	if s.URL != "" {
		return "streamable-http"
	}
	return "stdio"
}

func (p Parser) Parse(ctx context.Context, path string, emit func(scan.Wiring) error) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read codex config %s: %w", path, err)
	}

	var cfg config
	if err := toml.Unmarshal(raw, &cfg); err != nil {
		return fmt.Errorf("decode codex config %s: %w", path, err)
	}

	names := make([]string, 0, len(cfg.MCPServers))
	for name := range cfg.MCPServers {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("codex config %s: %w", path, err)
		}
		for _, wiring := range wirings(name, cfg.MCPServers[name], path) {
			if err := emit(wiring); err != nil {
				return fmt.Errorf("emit codex wiring %s: %w", name, err)
			}
		}
	}
	return nil
}

func wirings(name string, srv server, path string) []scan.Wiring {
	base := scan.Wiring{
		Agent:      agentName,
		Server:     name,
		Transport:  srv.transport(),
		URL:        srv.URL,
		EnvVar:     srv.BearerTokenEnvVar,
		Resolution: scan.ResolutionReference,
		ConfigPath: path,
	}
	if srv.BearerTokenEnvVar != "" {
		base.Resolution = scan.ResolutionEnvName
	}

	keys := make([]string, 0, len(srv.Env))
	for key := range srv.Env {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	out := make([]scan.Wiring, 0, len(keys))
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		wiring := base
		wiring.EnvVar = key
		if findings := detect.Match(srv.Env[key], detect.Context{EnvVar: key}); len(findings) > 0 {
			wiring.Resolution = scan.ResolutionValue
			wiring.Fingerprint = findings[0].Fingerprint
			wiring.Masked = findings[0].Masked
			wiring.Provider = findings[0].Provider
			seen[key] = true
			out = append(out, wiring)
			continue
		}
		if !credentialName(key) {
			continue
		}
		wiring.Resolution = scan.ResolutionEnvName
		seen[key] = true
		out = append(out, wiring)
	}

	passthrough := append([]string(nil), srv.EnvVars...)
	sort.Strings(passthrough)
	for _, key := range passthrough {
		if seen[key] || !credentialName(key) {
			continue
		}
		seen[key] = true
		wiring := base
		wiring.EnvVar = key
		wiring.Resolution = scan.ResolutionEnvName
		out = append(out, wiring)
	}
	if len(out) == 0 {
		return []scan.Wiring{base}
	}
	return out
}

var credentialSuffixes = []string{"TOKEN", "SECRET", "KEY", "PAT", "PASSWORD", "CREDENTIAL", "CREDENTIALS"}

func credentialName(key string) bool {
	upper := strings.ToUpper(key)
	for _, suffix := range credentialSuffixes {
		if strings.HasSuffix(upper, suffix) {
			return true
		}
	}
	return false
}

func (p Parser) TrustedProjects(path string) (int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("read codex config %s: %w", path, err)
	}
	var cfg config
	if err := toml.Unmarshal(raw, &cfg); err != nil {
		return 0, fmt.Errorf("decode codex config %s: %w", path, err)
	}
	trusted := 0
	for _, project := range cfg.Projects {
		if project.TrustLevel == "trusted" {
			trusted++
		}
	}
	return trusted, nil
}
