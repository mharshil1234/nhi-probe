package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mharshil1234/nhi-probe/internal/adapter"
	"github.com/mharshil1234/nhi-probe/internal/event"
	"github.com/mharshil1234/nhi-probe/internal/redact"
)

const (
	toolCallLine = `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"issue_write","arguments":{"method":"create","owner":"octocat-lab","repo":"nhi-lab-demo"}}}` + "\n"
	initLine     = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}` + "\n"
	listLine     = `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}` + "\n"
	replyLine    = `{"jsonrpc":"2.0","id":3,"result":{"content":[{"type":"text","text":"ok"}]}}` + "\n"
	labToken     = "gh" + "p_fixturetoken00000000000000000000"
)

func fixedClock() func() time.Time {
	stamp := time.Date(2026, time.November, 14, 12, 0, 0, 0, time.UTC)
	return func() time.Time { return stamp }
}

type recorder struct {
	mu     sync.Mutex
	events []event.Event
}

func (r *recorder) emit(e event.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
	return nil
}

func (r *recorder) all() []event.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]event.Event{}, r.events...)
}

func baseOptions(rec *recorder) Options {
	return Options{
		Client:  "codex",
		Server:  "github",
		Session: "session-1",
		Emit:    rec.emit,
		Now:     fixedClock(),
	}
}

func TestStdioForwardsBytesUnchanged(t *testing.T) {
	rec := &recorder{}
	payload := initLine + listLine + toolCallLine
	var upstreamIn, clientOut bytes.Buffer

	err := NewStdio(baseOptions(rec)).Run(context.Background(), Streams{
		ClientIn:    strings.NewReader(payload),
		ClientOut:   &clientOut,
		UpstreamIn:  &upstreamIn,
		UpstreamOut: strings.NewReader(replyLine),
	})
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got := upstreamIn.String(); got != payload {
		t.Errorf("forwarded request bytes differ:\n got %q\nwant %q", got, payload)
	}
	if got := clientOut.String(); got != replyLine {
		t.Errorf("forwarded response bytes differ:\n got %q\nwant %q", got, replyLine)
	}
}

func TestStdioEmitsOneEventPerToolsCall(t *testing.T) {
	rec := &recorder{}
	payload := initLine + listLine + toolCallLine + toolCallLine
	var upstreamIn, clientOut bytes.Buffer

	if err := NewStdio(baseOptions(rec)).Run(context.Background(), Streams{
		ClientIn:    strings.NewReader(payload),
		ClientOut:   &clientOut,
		UpstreamIn:  &upstreamIn,
		UpstreamOut: strings.NewReader(replyLine),
	}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}

	got := rec.all()
	if len(got) != 2 {
		t.Fatalf("events = %d, want 2 (initialize and tools/list must not emit)", len(got))
	}
	for _, e := range got {
		if e.Kind != adapter.KindToolCall {
			t.Errorf("kind = %q, want %q", e.Kind, adapter.KindToolCall)
		}
		if e.Target != "mcp:github/issue_write" {
			t.Errorf("target = %q, want mcp:github/issue_write", e.Target)
		}
		if e.Agent != "codex" {
			t.Errorf("agent = %q, want codex", e.Agent)
		}
		if e.Source != SourceName {
			t.Errorf("source = %q, want %q", e.Source, SourceName)
		}
		if e.Span != "3" {
			t.Errorf("span = %q, want the JSON-RPC id", e.Span)
		}
	}
}

func TestStdioDoesNotEmitForResponses(t *testing.T) {
	rec := &recorder{}
	var upstreamIn, clientOut bytes.Buffer
	if err := NewStdio(baseOptions(rec)).Run(context.Background(), Streams{
		ClientIn:    strings.NewReader(initLine),
		ClientOut:   &clientOut,
		UpstreamIn:  &upstreamIn,
		UpstreamOut: strings.NewReader(toolCallLine),
	}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if got := rec.all(); len(got) != 0 {
		t.Errorf("events = %d, want 0; only the client direction is inspected", len(got))
	}
}

func TestStdioHandlesMessageWithoutTrailingNewline(t *testing.T) {
	rec := &recorder{}
	payload := strings.TrimSuffix(toolCallLine, "\n")
	var upstreamIn, clientOut bytes.Buffer
	if err := NewStdio(baseOptions(rec)).Run(context.Background(), Streams{
		ClientIn:    strings.NewReader(payload),
		ClientOut:   &clientOut,
		UpstreamIn:  &upstreamIn,
		UpstreamOut: strings.NewReader(""),
	}); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if upstreamIn.String() != payload {
		t.Errorf("forwarded %q, want %q", upstreamIn.String(), payload)
	}
	if len(rec.all()) != 1 {
		t.Errorf("events = %d, want 1", len(rec.all()))
	}
}

func TestStdioPropagatesEmitError(t *testing.T) {
	sentinel := errors.New("sentinel")
	opts := Options{Client: "codex", Server: "github", Now: fixedClock(),
		Emit: func(event.Event) error { return sentinel }}
	var upstreamIn, clientOut bytes.Buffer
	err := NewStdio(opts).Run(context.Background(), Streams{
		ClientIn:    strings.NewReader(toolCallLine),
		ClientOut:   &clientOut,
		UpstreamIn:  &upstreamIn,
		UpstreamOut: strings.NewReader(""),
	})
	if !errors.Is(err, sentinel) {
		t.Fatalf("Run() error = %v, want wrapped sentinel", err)
	}
}

func TestStdioReturnsOnCancelWhileClientReadBlocks(t *testing.T) {
	rec := &recorder{}
	clientIn, clientWriter := io.Pipe()
	upstreamOut, upstreamWriter := io.Pipe()
	t.Cleanup(func() {
		_ = clientWriter.Close()
		_ = upstreamWriter.Close()
	})

	ctx, cancel := context.WithCancel(context.Background())
	var upstreamIn, clientOut bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- NewStdio(baseOptions(rec)).Run(ctx, Streams{
			ClientIn:    clientIn,
			ClientOut:   &clientOut,
			UpstreamIn:  &upstreamIn,
			UpstreamOut: upstreamOut,
		})
	}()

	if _, err := io.WriteString(clientWriter, toolCallLine); err != nil {
		t.Fatalf("write tool call: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for len(rec.all()) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run() error = %v, want nil on cancel", err)
		}
	case <-time.After(500 * time.Millisecond):
		t.Fatal("Run() did not return after cancel while reads were blocked")
	}
	if got := len(rec.all()); got != 1 {
		t.Errorf("events = %d, want 1 recorded before cancel", got)
	}
}

func TestHTTPForwardsBodyAndHeadersUnchanged(t *testing.T) {
	rec := &recorder{}
	var gotBody []byte
	var gotAuth, gotContentType string

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(replyLine))
	}))
	defer upstream.Close()

	proxy, err := NewHTTP(baseOptions(rec), upstream.URL, upstream.Client())
	if err != nil {
		t.Fatalf("NewHTTP() error = %v", err)
	}
	front := httptest.NewServer(proxy)
	defer front.Close()

	request, err := http.NewRequest(http.MethodPost, front.URL+"/mcp/", strings.NewReader(toolCallLine))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+labToken)
	request.Header.Set("Content-Type", "application/json")

	response, err := front.Client().Do(request)
	if err != nil {
		t.Fatalf("proxy request failed: %v", err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)

	if string(gotBody) != toolCallLine {
		t.Errorf("upstream body = %q, want %q", gotBody, toolCallLine)
	}
	if gotAuth != "Bearer "+labToken {
		t.Error("Authorization header was not forwarded unchanged")
	}
	if gotContentType != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", gotContentType)
	}
	if string(body) != replyLine {
		t.Errorf("response body = %q, want %q", body, replyLine)
	}
	if response.StatusCode != http.StatusOK {
		t.Errorf("status = %d, want 200", response.StatusCode)
	}
}

func TestHTTPFingerprintsBearerHeader(t *testing.T) {
	rec := &recorder{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(replyLine))
	}))
	defer upstream.Close()

	proxy, err := NewHTTP(baseOptions(rec), upstream.URL, upstream.Client())
	if err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(proxy)
	defer front.Close()

	request, _ := http.NewRequest(http.MethodPost, front.URL, strings.NewReader(toolCallLine))
	request.Header.Set("Authorization", "Bearer "+labToken)
	response, err := front.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	_, _ = io.ReadAll(response.Body)

	got := rec.all()
	if len(got) != 1 {
		t.Fatalf("events = %d, want 1", len(got))
	}
	want := redact.Fingerprint(labToken)
	if got[0].NHI != want {
		t.Errorf("NHI = %q, want the bearer fingerprint %q", got[0].NHI, want)
	}
}

func TestEventNeverCarriesSecretMaterial(t *testing.T) {
	rec := &recorder{}
	opts := baseOptions(rec)
	opts.Env = []string{"GITHUB_PERSONAL_ACCESS_TOKEN=" + labToken}

	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+labToken)
	req, ok := parseToolCall([]byte(toolCallLine))
	if !ok {
		t.Fatal("parseToolCall() failed on a tools/call message")
	}
	e := opts.toolCallEvent(req, headers)

	encoded, err := event.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), labToken) {
		t.Error("serialized event contains the full token")
	}
	if e.NHI == "" {
		t.Error("NHI is empty, want a fingerprint")
	}
	if len(e.NHI) >= len(labToken) {
		t.Errorf("NHI length %d looks like raw material, want a short fingerprint", len(e.NHI))
	}
}

func TestFingerprintPrecedence(t *testing.T) {
	req, _ := parseToolCall([]byte(toolCallLine))
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+labToken)

	withHeader := Options{Env: []string{"OTHER=" + "gh" + "p_envtoken0000000000000000000000000"}}
	if got := withHeader.fingerprint(req, headers); got != redact.Fingerprint(labToken) {
		t.Errorf("header credential did not win precedence, got %q", got)
	}

	envOnly := Options{Env: []string{"GITHUB_PERSONAL_ACCESS_TOKEN=" + labToken}}
	if got := envOnly.fingerprint(req, nil); got == "" {
		t.Error("env credential was not fingerprinted when no header is present")
	}
}

func TestFingerprintFromArguments(t *testing.T) {
	line := `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"issue_write","arguments":{"token":"` + labToken + `"}}}`
	req, ok := parseToolCall([]byte(line))
	if !ok {
		t.Fatal("parseToolCall() failed")
	}
	if got := (Options{}).fingerprint(req, nil); got == "" {
		t.Error("credential in arguments was not fingerprinted")
	}
}

func TestParseToolCallRejectsOtherMessages(t *testing.T) {
	tests := []struct {
		name string
		line string
	}{
		{name: "initialize", line: initLine},
		{name: "tools/list", line: listLine},
		{name: "response", line: replyLine},
		{name: "malformed", line: `{"jsonrpc":`},
		{name: "tools/call without name", line: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{}}`},
		{name: "empty", line: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, ok := parseToolCall([]byte(tt.line)); ok {
				t.Errorf("parseToolCall(%q) = true, want false", tt.line)
			}
		})
	}
}

func TestHTTPReportsUpstreamFailure(t *testing.T) {
	rec := &recorder{}
	proxy, err := NewHTTP(baseOptions(rec), "http://127.0.0.1:1", nil)
	if err != nil {
		t.Fatal(err)
	}
	recorderW := httptest.NewRecorder()
	proxy.ServeHTTP(recorderW, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(toolCallLine)))
	if recorderW.Code != http.StatusBadGateway {
		t.Errorf("status = %d, want 502", recorderW.Code)
	}
}

func TestNewHTTPRejectsBadUpstream(t *testing.T) {
	if _, err := NewHTTP(Options{}, "://nope", nil); err == nil {
		t.Fatal("NewHTTP() error = nil, want parse error")
	}
}

func TestToolCallEventShapeMatchesSpec(t *testing.T) {
	rec := &recorder{}
	req, _ := parseToolCall([]byte(toolCallLine))
	e := baseOptions(rec).toolCallEvent(req, nil)

	encoded, err := event.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(encoded, &fields); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ts", "source", "session", "span", "parent_span", "agent", "kind", "target", "nhi"} {
		if _, ok := fields[name]; !ok {
			t.Errorf("event JSON missing %q", name)
		}
	}
}

func TestEventRecordsEveryDistinctCredential(t *testing.T) {
	argToken := "gh" + "p_argumenttoken000000000000000000000"
	envToken := "xox" + "b-000000000001-envtoken0000"
	line := `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"issue_write","arguments":{"token":"` + argToken + `"}}}`
	req, ok := parseToolCall([]byte(line))
	if !ok {
		t.Fatal("parseToolCall() failed")
	}
	headers := http.Header{}
	headers.Set("Authorization", "Bearer "+labToken)
	headers.Set("X-Forwarded-Token", labToken)
	opts := Options{Client: "codex", Server: "github", Env: []string{"SLACK_BOT_TOKEN=" + envToken}, Now: fixedClock()}

	e := opts.toolCallEvent(req, headers)

	want := []string{redact.Fingerprint(labToken), redact.Fingerprint(argToken), redact.Fingerprint(envToken)}
	if !reflect.DeepEqual(e.NHIs, want) {
		t.Errorf("NHIs = %v, want header, argument and env fingerprints %v", e.NHIs, want)
	}
	if e.NHI != want[0] {
		t.Errorf("NHI = %q, want the header credential %q as primary", e.NHI, want[0])
	}
	encoded, err := event.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{labToken, argToken, envToken} {
		if strings.Contains(string(encoded), secret) {
			t.Errorf("serialized event contains a full credential")
		}
	}
}

func TestEventWithoutCredentialOmitsList(t *testing.T) {
	req, _ := parseToolCall([]byte(toolCallLine))
	e := baseOptions(&recorder{}).toolCallEvent(req, nil)
	if e.NHI != "" || e.NHIs != nil {
		t.Errorf("NHI = %q, NHIs = %v, want both empty", e.NHI, e.NHIs)
	}
}

func TestSessionFallsBackToMCPSessionHeader(t *testing.T) {
	req, _ := parseToolCall([]byte(toolCallLine))
	headers := http.Header{}
	headers.Set("Mcp-Session-Id", "mcp-abc")

	tests := []struct {
		name    string
		flag    string
		headers http.Header
		want    string
	}{
		{name: "flag wins", flag: "session-1", headers: headers, want: "session-1"},
		{name: "header when flag empty", flag: "", headers: headers, want: "mcp-abc"},
		{name: "stdio has no header", flag: "", headers: nil, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := Options{Session: tt.flag, Now: fixedClock()}.toolCallEvent(req, tt.headers)
			if e.Session != tt.want {
				t.Errorf("session = %q, want %q", e.Session, tt.want)
			}
		})
	}
}

func FuzzParseToolCallOnlyAcceptsToolsCall(f *testing.F) {
	for _, seed := range []string{toolCallLine, initLine, listLine, replyLine, `{"method":"tools/call","params":{"name":""}}`, `[]`} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, message []byte) {
		req, ok := parseToolCall(message)
		if !ok {
			return
		}
		if req.Method != methodToolsCall || req.Params.Name == "" {
			t.Fatalf("accepted method %q name %q", req.Method, req.Params.Name)
		}
	})
}

func FuzzStdioForwardsArbitraryBytesUnchanged(f *testing.F) {
	for _, seed := range []string{toolCallLine, initLine + listLine + toolCallLine, "no newline", "\n\n", `{"jsonrpc":`} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, payload []byte) {
		var upstreamIn, clientOut bytes.Buffer
		err := NewStdio(Options{Client: "codex", Server: "github", Now: fixedClock()}).Run(context.Background(), Streams{
			ClientIn:    bytes.NewReader(payload),
			ClientOut:   &clientOut,
			UpstreamIn:  &upstreamIn,
			UpstreamOut: bytes.NewReader(payload),
		})
		if err != nil {
			return
		}
		if !bytes.Equal(upstreamIn.Bytes(), payload) {
			t.Fatalf("client to upstream bytes changed:\n got %q\nwant %q", upstreamIn.Bytes(), payload)
		}
		if !bytes.Equal(clientOut.Bytes(), payload) {
			t.Fatalf("upstream to client bytes changed:\n got %q\nwant %q", clientOut.Bytes(), payload)
		}
	})
}

func TestHTTPStreamsServerSentEventsWithoutBuffering(t *testing.T) {
	first := "event: message\ndata: " + strings.TrimSuffix(replyLine, "\n") + "\n\n"
	second := "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\n"
	release := make(chan struct{})

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Mcp-Session-Id", "mcp-abc")
		_, _ = io.WriteString(w, first)
		w.(http.Flusher).Flush()
		<-release
		_, _ = io.WriteString(w, second)
	}))
	defer upstream.Close()

	rec := &recorder{}
	opts := baseOptions(rec)
	proxy, err := NewHTTP(opts, upstream.URL, upstream.Client())
	if err != nil {
		t.Fatal(err)
	}
	front := httptest.NewServer(proxy)
	defer front.Close()

	request, _ := http.NewRequest(http.MethodPost, front.URL, strings.NewReader(toolCallLine))
	request.Header.Set("Accept", "application/json, text/event-stream")
	response, err := front.Client().Do(request)
	if err != nil {
		close(release)
		t.Fatal(err)
	}
	defer response.Body.Close()

	if got := response.Header.Get("Content-Type"); got != "text/event-stream" {
		t.Errorf("Content-Type = %q, want text/event-stream", got)
	}
	if got := response.Header.Get("Mcp-Session-Id"); got != "mcp-abc" {
		t.Errorf("Mcp-Session-Id = %q, want it forwarded", got)
	}

	early := make([]byte, len(first))
	readDone := make(chan error, 1)
	go func() {
		_, err := io.ReadFull(response.Body, early)
		readDone <- err
	}()
	select {
	case err := <-readDone:
		if err != nil {
			close(release)
			t.Fatalf("read first event: %v", err)
		}
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("first event was held back until the upstream finished: the proxy buffers SSE")
	}
	close(release)

	rest, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(early) + string(rest); got != first+second {
		t.Errorf("stream = %q, want %q", got, first+second)
	}
	if n := len(rec.all()); n != 1 {
		t.Errorf("events = %d, want 1 for the tools/call", n)
	}
}
