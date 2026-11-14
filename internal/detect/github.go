package detect

import "regexp"

var githubPattern = regexp.MustCompile(`(?:gh[pousr]_[A-Za-z0-9]{30,}\b|github_pat_[A-Za-z0-9_]{20,})`)

type githubDetector struct{}

func (githubDetector) Name() string {
	return "github_pat"
}

func (githubDetector) Match(line string, _ Context) []Finding {
	return regexFindings("github_pat", githubPattern, "https://api.github.com/user", line)
}

func init() {
	Register(githubDetector{})
}
