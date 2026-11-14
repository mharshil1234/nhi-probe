package detect

type notionDetector struct{}

func (notionDetector) Name() string {
	return "notion"
}

func (notionDetector) Match(line string, _ Context) []Finding {
	return regexFindings("notion", `secret_[A-Za-z0-9]{32,}`, "https://api.notion.com/v1/users/me", line)
}

func init() {
	Register(notionDetector{})
}
