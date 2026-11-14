package detect

type anthropicDetector struct{}

func (anthropicDetector) Name() string {
	return "anthropic"
}

func (anthropicDetector) Match(line string, _ Context) []Finding {
	return regexFindings("anthropic", `sk-ant-[A-Za-z0-9_-]{20,}`, "https://api.anthropic.com/v1/models", line)
}

func init() {
	Register(anthropicDetector{})
}
