package detect

type googleDetector struct{}

func (googleDetector) Name() string {
	return "google_api_key"
}

func (googleDetector) Match(line string, _ Context) []Finding {
	return regexFindings("google_api_key", `AIza[0-9A-Za-z_-]{35}`, "https://generativelanguage.googleapis.com/v1/models", line)
}

func init() {
	Register(googleDetector{})
}
