package detect

import "regexp"

var anthropicPattern = regexp.MustCompile(`sk-ant-[A-Za-z0-9_-]{20,}`)

type anthropicDetector struct{}

func (anthropicDetector) Name() string {
	return "anthropic"
}

func (anthropicDetector) Match(line string, _ Context) []Finding {
	return regexFindings("anthropic", anthropicPattern, "https://api.anthropic.com/v1/models", line)
}

func init() {
	Register(anthropicDetector{})
}
