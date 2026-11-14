package detect

import (
	"regexp"
	"strings"

	"github.com/mharshil1234/nhi-probe/internal/redact"
)

type Context struct {
	EnvVar string
	Host   string
}

type Finding struct {
	Provider       string
	Fingerprint    string
	Masked         string
	VerifyEndpoint string
}

type Detector interface {
	Name() string
	Match(line string, ctx Context) []Finding
}

type Registry struct {
	detectors []Detector
}

func NewRegistry() *Registry {
	return &Registry{}
}

func (r *Registry) Register(detector Detector) {
	if detector == nil {
		return
	}
	r.detectors = append(r.detectors, detector)
}

func (r *Registry) Match(line string, ctx Context) []Finding {
	var findings []Finding
	for _, detector := range r.detectors {
		findings = append(findings, detector.Match(line, ctx)...)
	}
	return findings
}

var defaultRegistry = NewRegistry()

func Register(detector Detector) {
	defaultRegistry.Register(detector)
}

func Match(line string, ctx Context) []Finding {
	return defaultRegistry.Match(line, ctx)
}

func regexFindings(provider string, pattern *regexp.Regexp, endpoint, line string) []Finding {
	matches := pattern.FindAllString(line, -1)
	if len(matches) == 0 {
		return nil
	}
	findings := make([]Finding, 0, len(matches))
	for _, value := range matches {
		findings = append(findings, finding(provider, value, endpoint))
	}
	return findings
}

func finding(provider, value, endpoint string) Finding {
	return Finding{
		Provider:       provider,
		Fingerprint:    redact.Fingerprint(value),
		Masked:         redact.Mask(value),
		VerifyEndpoint: endpoint,
	}
}

func contextValue(line string) string {
	value := line
	if index := strings.IndexByte(value, '='); index > 0 && index < len(value)-1 && !strings.ContainsAny(value[:index], " \t\r\n") {
		value = value[index+1:]
	}
	return strings.Trim(strings.TrimSpace(value), "\"'` ")
}

func containsAny(value string, parts ...string) bool {
	for _, part := range parts {
		if strings.Contains(value, part) {
			return true
		}
	}
	return false
}

func normalizedContext(ctx Context) (string, string) {
	return strings.ToUpper(ctx.EnvVar), strings.ToLower(ctx.Host)
}
