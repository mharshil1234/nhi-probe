package detect

type githubDetector struct{}

func (githubDetector) Name() string {
	return "github_pat"
}

func (githubDetector) Match(line string, _ Context) []Finding {
	return regexFindings("github_pat", `(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{20,})`, "https://api.github.com/user", line)
}

func init() {
	Register(githubDetector{})
}
