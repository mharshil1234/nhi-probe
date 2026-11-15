package codex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mharshil1234/nhi-probe/internal/adapter"
	"github.com/mharshil1234/nhi-probe/internal/event"
)

const fixture = "../testdata/codex_session.jsonl"

func collect(t *testing.T, path string) []event.Event {
	t.Helper()
	var got []event.Event
	if err := New(path).Events(context.Background(), func(e event.Event) error {
		got = append(got, e)
		return nil
	}); err != nil {
		t.Fatalf("Events() error = %v", err)
	}
	return got
}

func TestEventsFromRealSession(t *testing.T) {
	got := collect(t, fixture)

	want := []struct {
		target string
		kind   string
	}{
		{target: "mcp:github/get_me", kind: adapter.KindToolCall},
		{target: "mcp:github/issue_write", kind: adapter.KindToolCall},
	}
	if len(got) != len(want) {
		t.Fatalf("Events() returned %d events, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].Target != w.target {
			t.Errorf("event %d target = %q, want %q", i, got[i].Target, w.target)
		}
		if got[i].Kind != w.kind {
			t.Errorf("event %d kind = %q, want %q", i, got[i].Kind, w.kind)
		}
	}
}

func TestEventsCarryNoFingerprint(t *testing.T) {
	for _, got := range collect(t, fixture) {
		if got.NHI != "" {
			t.Errorf("event %s NHI = %q, want empty because the session log never holds the token", got.Span, got.NHI)
		}
	}
}

func TestEventsShareSessionAndAgent(t *testing.T) {
	got := collect(t, fixture)
	for _, e := range got {
		if e.Session != got[0].Session {
			t.Errorf("event %s session = %q, want %q", e.Span, e.Session, got[0].Session)
		}
		if e.Session == "" {
			t.Error("event session is empty, want session_meta session_id")
		}
		if e.Agent != "codex" {
			t.Errorf("event %s agent = %q, want codex", e.Span, e.Agent)
		}
		if e.Source != "codex-session" {
			t.Errorf("event %s source = %q, want codex-session", e.Span, e.Source)
		}
		if e.ParentSpan != "" {
			t.Errorf("event %s parent_span = %q, want empty because codex logs carry no parent", e.Span, e.ParentSpan)
		}
	}
}

func TestEventsUseCallIDAsSpan(t *testing.T) {
	seen := make(map[string]bool)
	for _, e := range collect(t, fixture) {
		if !strings.HasPrefix(e.Span, "call_") {
			t.Errorf("span = %q, want the record call_id", e.Span)
		}
		if seen[e.Span] {
			t.Errorf("span %q emitted twice", e.Span)
		}
		seen[e.Span] = true
	}
}

func TestEventsAreOrderedByOrdinal(t *testing.T) {
	got := collect(t, fixture)
	for i := 1; i < len(got); i++ {
		if got[i].TS.Before(got[i-1].TS) {
			t.Errorf("event %d at %s precedes event %d at %s", i, got[i].TS, i-1, got[i-1].TS)
		}
	}
}

func TestEventsSkipNonMCPExec(t *testing.T) {
	for _, e := range collect(t, fixture) {
		if !strings.HasPrefix(e.Target, "mcp:") {
			t.Errorf("target = %q, want only mcp: targets", e.Target)
		}
	}
}

func TestEventsPropagatesEmitError(t *testing.T) {
	sentinel := errors.New("sentinel")
	err := New(fixture).Events(context.Background(), func(event.Event) error { return sentinel })
	if !errors.Is(err, sentinel) {
		t.Fatalf("Events() error = %v, want wrapped sentinel", err)
	}
}

func TestEventsHonoursCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := New(fixture).Events(ctx, func(event.Event) error { return nil })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Events() error = %v, want wrapped context.Canceled", err)
	}
}

func TestEventsMissingFile(t *testing.T) {
	err := New(filepath.Join(t.TempDir(), "absent.jsonl")).Events(context.Background(), func(event.Event) error { return nil })
	if err == nil {
		t.Fatal("Events() error = nil, want error for missing file")
	}
}

func TestSourceName(t *testing.T) {
	var _ adapter.Source = New(fixture)
	if got := New(fixture).Name(); got != "codex-session" {
		t.Errorf("Name() = %q, want codex-session", got)
	}
}

func FuzzDecodeOnlyEmitsMCPToolCalls(f *testing.F) {
	real, err := os.ReadFile(fixture)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(string(real))
	f.Add(`{"type":"session_meta","payload":{"session_id":"s"}}` + "\n" +
		`{"ordinal":1,"type":"response_item","payload":{"type":"custom_tool_call","call_id":"c","name":"exec","input":"tools.mcp__github__Get_Me({})"}}`)
	f.Add(`{"type":"response_item","payload":{"type":"custom_tool_call","input":"tools.mcp__x__y("}}`)
	f.Add("{")

	f.Fuzz(func(t *testing.T, data string) {
		src := New("fuzz.jsonl")
		_ = src.decode(context.Background(), strings.NewReader(data), func(e event.Event) error {
			if e.Kind != adapter.KindToolCall {
				t.Fatalf("emitted kind %q, want only tool calls", e.Kind)
			}
			if !strings.HasPrefix(e.Target, "mcp:") || strings.Count(e.Target, "/") != 1 {
				t.Fatalf("target %q is not mcp:<server>/<tool>", e.Target)
			}
			if e.NHI != "" {
				t.Fatalf("a session log that never holds the token produced NHI %q", e.NHI)
			}
			if e.Session == "" {
				t.Fatal("emitted an event without a session")
			}
			return nil
		})
	})
}
