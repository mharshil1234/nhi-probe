package detect

import "regexp"

var notionPattern = regexp.MustCompile(`secret_[A-Za-z0-9]{32,}\b`)

type notionDetector struct{}

func (notionDetector) Name() string {
	return "notion"
}

func (notionDetector) Match(line string, _ Context) []Finding {
	return regexFindings("notion", notionPattern, "https://api.notion.com/v1/users/me", line)
}

func init() {
	Register(notionDetector{})
}
