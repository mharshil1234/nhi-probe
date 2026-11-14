package detect

import "regexp"

var slackPattern = regexp.MustCompile(`xox[baprs]-[A-Za-z0-9-]{10,}`)

type slackDetector struct{}

func (slackDetector) Name() string {
	return "slack"
}

func (slackDetector) Match(line string, _ Context) []Finding {
	return regexFindings("slack", slackPattern, "https://slack.com/api/auth.test", line)
}

func init() {
	Register(slackDetector{})
}
