package detect

type openAIDetector struct{}

func (openAIDetector) Name() string {
	return "openai"
}

func (openAIDetector) Match(line string, _ Context) []Finding {
	return regexFindings("openai", `sk-(?:proj-[A-Za-z0-9_-]{20,}|[A-Za-z0-9]{20,})`, "https://api.openai.com/v1/models", line)
}

func init() {
	Register(openAIDetector{})
}
