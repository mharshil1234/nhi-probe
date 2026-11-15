package proxy

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/mharshil1234/nhi-probe/internal/adapter"
	"github.com/mharshil1234/nhi-probe/internal/detect"
	"github.com/mharshil1234/nhi-probe/internal/event"
	"github.com/mharshil1234/nhi-probe/internal/redact"
)

const (
	SourceName      = "proxy"
	methodToolsCall = "tools/call"
	bearerPrefix    = "Bearer "
	sessionHeader   = "Mcp-Session-Id"
)

var credentialHeaders = []string{"Authorization", "Proxy-Authorization", "X-Api-Key"}

type Options struct {
	Client  string
	Server  string
	Env     []string
	Session string
	Emit    func(event.Event) error
	Now     func() time.Time
}

func (o Options) now() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now().UTC()
}

func (o Options) emit(e event.Event) error {
	if o.Emit == nil {
		return nil
	}
	if err := o.Emit(e); err != nil {
		return fmt.Errorf("emit proxy event %s: %w", e.Span, err)
	}
	return nil
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"params"`
}

func parseToolCall(message []byte) (request, bool) {
	var req request
	if err := json.Unmarshal(message, &req); err != nil {
		return request{}, false
	}
	if req.Method != methodToolsCall || req.Params.Name == "" {
		return request{}, false
	}
	return req, true
}

func (o Options) toolCallEvent(req request, headers http.Header) event.Event {
	fingerprints := o.fingerprints(req, headers)
	e := event.Event{
		TS:      o.now(),
		Source:  SourceName,
		Session: o.session(headers),
		Span:    strings.Trim(string(req.ID), `"`),
		Agent:   o.Client,
		Kind:    adapter.KindToolCall,
		Target:  fmt.Sprintf("mcp:%s/%s", o.Server, req.Params.Name),
	}
	if len(fingerprints) > 0 {
		e.NHI = fingerprints[0]
		e.NHIs = fingerprints
	}
	return e
}

func (o Options) session(headers http.Header) string {
	if o.Session != "" || headers == nil {
		return o.Session
	}
	return headers.Get(sessionHeader)
}

func (o Options) fingerprint(req request, headers http.Header) string {
	if all := o.fingerprints(req, headers); len(all) > 0 {
		return all[0]
	}
	return ""
}

func (o Options) fingerprints(req request, headers http.Header) []string {
	var out []string
	seen := make(map[string]bool)
	add := func(fps []string) {
		for _, fp := range fps {
			if fp != "" && !seen[fp] {
				seen[fp] = true
				out = append(out, fp)
			}
		}
	}
	add(fingerprintHeaders(headers))
	add(fingerprintPayload(req.Params.Arguments))
	add(fingerprintEnv(o.Env))
	return out
}

func fingerprintHeaders(headers http.Header) []string {
	if len(headers) == 0 {
		return nil
	}
	var out []string
	for _, name := range credentialHeaders {
		for _, value := range headers.Values(name) {
			credential := strings.TrimSpace(strings.TrimPrefix(value, bearerPrefix))
			if credential == "" {
				continue
			}
			if findings := detect.Match(credential, detect.Context{}); len(findings) > 0 {
				out = append(out, findings[0].Fingerprint)
				continue
			}
			out = append(out, redact.Fingerprint(credential))
		}
	}
	names := make([]string, 0, len(headers))
	for name := range headers {
		if !isCredentialHeader(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		for _, value := range headers[name] {
			for _, finding := range detect.Match(value, detect.Context{EnvVar: name}) {
				out = append(out, finding.Fingerprint)
			}
		}
	}
	return out
}

func isCredentialHeader(name string) bool {
	canonical := http.CanonicalHeaderKey(name)
	for _, candidate := range credentialHeaders {
		if candidate == canonical {
			return true
		}
	}
	return false
}

func fingerprintPayload(payload json.RawMessage) []string {
	if len(payload) == 0 {
		return nil
	}
	var out []string
	for _, finding := range detect.Match(string(payload), detect.Context{}) {
		out = append(out, finding.Fingerprint)
	}
	return out
}

func fingerprintEnv(env []string) []string {
	entries := append([]string(nil), env...)
	sort.Strings(entries)
	var out []string
	for _, entry := range entries {
		name, value, found := strings.Cut(entry, "=")
		if !found || value == "" {
			continue
		}
		for _, finding := range detect.Match(value, detect.Context{EnvVar: name}) {
			out = append(out, finding.Fingerprint)
		}
	}
	return out
}
