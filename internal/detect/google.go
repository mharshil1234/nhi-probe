package detect

import (
	"encoding/json"
	"regexp"
	"strings"
)

var googlePattern = regexp.MustCompile(`AIza[0-9A-Za-z_-]{35}`)

type googleDetector struct{}

func (googleDetector) Name() string {
	return "google_api_key"
}

func (googleDetector) Match(line string, _ Context) []Finding {
	return regexFindings("google_api_key", googlePattern, "https://generativelanguage.googleapis.com/v1/models", line)
}

type googleServiceAccountDetector struct{}

func (googleServiceAccountDetector) Name() string {
	return "google_service_account_key"
}

func (googleServiceAccountDetector) Match(line string, _ Context) []Finding {
	if !strings.Contains(line, "service_account") || !strings.Contains(line, "private_key_id") {
		return nil
	}
	var credentials struct {
		Type         string `json:"type"`
		PrivateKeyID string `json:"private_key_id"`
	}
	if json.Unmarshal([]byte(line), &credentials) != nil || credentials.Type != "service_account" || credentials.PrivateKeyID == "" {
		return nil
	}
	return []Finding{finding("google_service_account_key", credentials.PrivateKeyID, "")}
}

func init() {
	Register(googleDetector{})
	Register(googleServiceAccountDetector{})
}
