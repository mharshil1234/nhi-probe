package adk

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"regexp"
	"sort"

	"github.com/mharshil1234/nhi-probe/internal/scan"
)

const (
	parserName = "adk-source"
	transport  = "streamable-http"
)

var (
	agentName     = regexp.MustCompile(`name\s*=\s*"([a-z0-9_]+)"`)
	envLookup     = regexp.MustCompile(`os\.environ(?:\.get)?[\[(]\s*"([A-Z0-9_]+)"`)
	connectionURL = regexp.MustCompile(`url\s*=\s*"(https?://[^"]+)"`)
	bearerHeader  = regexp.MustCompile(`"Authorization"\s*:\s*f?"Bearer \{([a-z_]+)\}"`)
	toolEntry     = regexp.MustCompile(`^\s*"([a-z0-9_]+)",?\s*$`)
	toolFilter    = regexp.MustCompile(`tool_filter\s*=\s*\[`)
)

type Parser struct{}

func New() Parser {
	return Parser{}
}

func (Parser) Name() string {
	return parserName
}

func (Parser) Parse(ctx context.Context, path string, emit func(scan.Wiring) error) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("read adk agent source %s: %w", path, err)
	}
	defer file.Close()

	var (
		agent     string
		envVar    string
		url       string
		bearerVar string
		tools     []string
		inFilter  bool
	)

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("adk agent source %s: %w", path, err)
		}
		line := scanner.Text()

		if match := envLookup.FindStringSubmatch(line); match != nil && envVar == "" {
			envVar = match[1]
		}
		if match := connectionURL.FindStringSubmatch(line); match != nil && url == "" {
			url = match[1]
		}
		if match := bearerHeader.FindStringSubmatch(line); match != nil {
			bearerVar = match[1]
		}
		if match := agentName.FindStringSubmatch(line); match != nil {
			agent = match[1]
		}
		if toolFilter.MatchString(line) {
			inFilter = true
			continue
		}
		if inFilter {
			if match := toolEntry.FindStringSubmatch(line); match != nil {
				tools = append(tools, match[1])
				continue
			}
			inFilter = false
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("read adk agent source %s: %w", path, err)
	}
	if agent == "" || envVar == "" {
		return nil
	}

	sort.Strings(tools)
	resolution := scan.ResolutionReference
	if envVar != "" {
		resolution = scan.ResolutionEnvName
	}
	wiring := scan.Wiring{
		Agent:      agent,
		Server:     serverFromURL(url),
		Transport:  transport,
		URL:        url,
		EnvVar:     envVar,
		Resolution: resolution,
		Tools:      tools,
		ConfigPath: path,
	}
	if bearerVar == "" {
		wiring.Resolution = scan.ResolutionReference
	}
	if err := emit(wiring); err != nil {
		return fmt.Errorf("emit adk wiring %s: %w", agent, err)
	}
	return nil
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
