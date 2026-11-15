package adk

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"

	"github.com/mharshil1234/nhi-probe/internal/scan"
)

const (
	parserName         = "adk-source"
	transportHTTP      = "streamable-http"
	transportStdio     = "stdio"
	credentialNameHint = "TOKEN|PAT|KEY|SECRET|PASSWORD"
)

var (
	agentName     = regexp.MustCompile(`name\s*=\s*"([a-z0-9_]+)"`)
	envAssignment = regexp.MustCompile(`([a-z_][a-z0-9_]*)\s*=\s*os\.environ(?:\.get)?[\[(]\s*"([A-Z0-9_]+)"`)
	envLookup     = regexp.MustCompile(`os\.environ(?:\.get)?[\[(]\s*"([A-Z0-9_]+)"`)
	connectionURL = regexp.MustCompile(`url\s*=\s*"(https?://[^"]+)"`)
	bearerHeader  = regexp.MustCompile(`"Authorization"\s*:\s*f?"Bearer \{([a-z_]+)\}"`)
	toolsetName   = regexp.MustCompile(`([a-z][a-z0-9]*)_tools\s*=\s*McpToolset\(`)
	stdioParams   = regexp.MustCompile(`StdioConnectionParams\(`)
	envDictStart  = regexp.MustCompile(`\benv\s*=\s*\{`)
	envDictEntry  = regexp.MustCompile(`"([A-Z0-9_]+)"\s*:\s*([a-z_][a-z0-9_]*)`)
	toolEntry     = regexp.MustCompile(`^\s*"([A-Za-z0-9_-]+)",?\s*$`)
	toolFilter    = regexp.MustCompile(`tool_filter\s*=\s*\[`)
	credentialEnv = regexp.MustCompile(`(?:` + credentialNameHint + `)`)
	loopbackURL   = regexp.MustCompile(`^https?://(?:127\.[0-9.]+|localhost|\[::1\])(?::[0-9]+)?(?:/|$)`)
)

type Parser struct{}

func New() Parser {
	return Parser{}
}

func (Parser) Name() string {
	return parserName
}

type source struct {
	agent      string
	firstEnv   string
	envOf      map[string]string
	url        string
	bearerVar  string
	toolset    string
	stdio      bool
	childEnv   map[string]string
	childOrder []string
	tools      []string
}

func (Parser) Parse(ctx context.Context, path string, emit func(scan.Wiring) error) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("read adk agent source %s: %w", path, err)
	}
	defer file.Close()

	src := source{envOf: make(map[string]string), childEnv: make(map[string]string)}
	inFilter, inEnv := false, false

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("adk agent source %s: %w", path, err)
		}
		line := scanner.Text()

		if match := envAssignment.FindStringSubmatch(line); match != nil {
			src.envOf[match[1]] = match[2]
		}
		if match := envLookup.FindStringSubmatch(line); match != nil && src.firstEnv == "" {
			src.firstEnv = match[1]
		}
		if match := connectionURL.FindStringSubmatch(line); match != nil && src.url == "" {
			src.url = match[1]
		}
		if match := bearerHeader.FindStringSubmatch(line); match != nil {
			src.bearerVar = match[1]
		}
		if match := toolsetName.FindStringSubmatch(line); match != nil && src.toolset == "" {
			src.toolset = match[1]
		}
		if stdioParams.MatchString(line) {
			src.stdio = true
		}
		if match := agentName.FindStringSubmatch(line); match != nil {
			src.agent = match[1]
		}
		if envDictStart.MatchString(line) {
			inEnv = true
		}
		if inEnv {
			for _, entry := range envDictEntry.FindAllStringSubmatch(line, -1) {
				if _, seen := src.childEnv[entry[1]]; !seen {
					src.childOrder = append(src.childOrder, entry[1])
				}
				src.childEnv[entry[1]] = entry[2]
			}
			if strings.Contains(line, "}") {
				inEnv = false
			}
		}
		if toolFilter.MatchString(line) {
			inFilter = true
			continue
		}
		if inFilter {
			if match := toolEntry.FindStringSubmatch(line); match != nil {
				src.tools = append(src.tools, match[1])
				continue
			}
			inFilter = false
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read adk agent source %s: %w", path, err)
	}

	envVar, plumbed := src.credential()
	if src.agent == "" || envVar == "" {
		return nil
	}

	sort.Strings(src.tools)
	wiring := scan.Wiring{
		Agent:      src.agent,
		Server:     src.server(),
		Transport:  transportHTTP,
		URL:        src.url,
		EnvVar:     envVar,
		Resolution: scan.ResolutionReference,
		Tools:      src.tools,
		ConfigPath: path,
	}
	if src.stdio {
		wiring.Transport = transportStdio
		wiring.URL = ""
	}
	if plumbed {
		wiring.Resolution = scan.ResolutionEnvName
	}
	if err := emit(wiring); err != nil {
		return fmt.Errorf("emit adk wiring %s: %w", src.agent, err)
	}
	return nil
}

func (s source) credential() (string, bool) {
	if s.bearerVar != "" {
		if env, ok := s.envOf[s.bearerVar]; ok {
			return env, true
		}
		return s.firstEnv, s.firstEnv != ""
	}
	for _, key := range s.childOrder {
		env, ok := s.envOf[s.childEnv[key]]
		if ok && credentialEnv.MatchString(env) {
			return env, true
		}
	}
	return s.firstEnv, false
}

func (s source) server() string {
	if s.url != "" && !loopbackURL.MatchString(s.url) {
		if server := serverFromURL(s.url); server != "" {
			return server
		}
	}
	return s.toolset
}

var host = regexp.MustCompile(`https?://(?:api\.)?([a-z0-9-]+)`)

func serverFromURL(url string) string {
	match := host.FindStringSubmatch(url)
	if match == nil {
		return ""
	}
	if match[1] == "githubcopilot" {
		return "github"
	}
	return match[1]
}
