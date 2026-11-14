package proxy

import (
	"encoding/json"
	"fmt"
	"net/http"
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
)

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
	return event.Event{
		TS:      o.now(),
		Source:  SourceName,
		Session: o.Session,
		Span:    strings.Trim(string(req.ID), `"`),
		Agent:   o.Client,
		Kind:    adapter.KindToolCall,
		Target:  fmt.Sprintf("mcp:%s/%s", o.Server, req.Params.Name),
		NHI:     o.fingerprint(req, headers),
	}
}

func (o Options) fingerprint(req request, headers http.Header) string {
	if fp := fingerprintHeaders(headers); fp != "" {
		return fp
	}
	if fp := fingerprintPayload(req.Params.Arguments); fp != "" {
		return fp
	}
	return fingerprintEnv(o.Env)
}

func fingerprintHeaders(headers http.Header) string {
	if headers == nil {
		return ""
	}
	for _, name := range []string{"Authorization", "Proxy-Authorization", "X-Api-Key"} {
		value := headers.Get(name)
		if value == "" {
			continue
		}
		credential := strings.TrimPrefix(value, bearerPrefix)
		if credential == "" {
			continue
		}
		if findings := detect.Match(credential, detect.Context{}); len(findings) > 0 {
			return findings[0].Fingerprint
		}
		return redact.Fingerprint(credential)
	}
	return ""
}

func fingerprintPayload(payload json.RawMessage) string {
	if len(payload) == 0 {
		return ""
	}
	if findings := detect.Match(string(payload), detect.Context{}); len(findings) > 0 {
		return findings[0].Fingerprint
	}
	return ""
}

func fingerprintEnv(env []string) string {
	for _, entry := range env {
		name, value, found := strings.Cut(entry, "=")
		if !found || value == "" {
			continue
		}
		if findings := detect.Match(value, detect.Context{EnvVar: name}); len(findings) > 0 {
			return findings[0].Fingerprint
		}
	}
	return ""
}
