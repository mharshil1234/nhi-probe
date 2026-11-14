package codex

import (
	"context"
	"fmt"
	"os"
	"sort"

	"github.com/BurntSushi/toml"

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
	URL               string   `toml:"url"`
	Command           string   `toml:"command"`
	BearerTokenEnvVar string   `toml:"bearer_token_env_var"`
	Env               []string `toml:"env"`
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
		srv := cfg.MCPServers[name]
		resolution := scan.ResolutionReference
		if srv.BearerTokenEnvVar != "" {
			resolution = scan.ResolutionEnvName
		}
		if err := emit(scan.Wiring{
			Agent:      agentName,
			Server:     name,
			Transport:  srv.transport(),
			URL:        srv.URL,
			EnvVar:     srv.BearerTokenEnvVar,
			Resolution: resolution,
			ConfigPath: path,
		}); err != nil {
			return fmt.Errorf("emit codex wiring %s: %w", name, err)
		}
	}
	return nil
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
