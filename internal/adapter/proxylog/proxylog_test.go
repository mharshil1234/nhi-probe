package proxylog

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mharshil1234/nhi-probe/internal/adapter"
	"github.com/mharshil1234/nhi-probe/internal/event"
)

const recorded = `{"ts":"2026-11-14T18:50:09Z","source":"proxy","session":"s-1","span":"1","parent_span":"","agent":"coder_agent","kind":"tool_call","target":"mcp:github/issue_write","nhi":"291c139d9921"}
{"ts":"2026-11-14T18:50:11Z","source":"proxy","session":"s-1","span":"2","parent_span":"","agent":"coder_agent","kind":"tool_call","target":"mcp:github/get_me","nhi":"291c139d9921"}
`

func write(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "events.jsonl")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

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

func TestEventsRoundTripProxyLog(t *testing.T) {
	got := collect(t, write(t, recorded))
	if len(got) != 2 {
		t.Fatalf("events = %d, want 2", len(got))
	}
	if got[0].NHI != "291c139d9921" {
		t.Errorf("NHI = %q, want the recorded fingerprint", got[0].NHI)
	}
	if got[0].Kind != adapter.KindToolCall {
		t.Errorf("kind = %q, want %q", got[0].Kind, adapter.KindToolCall)
	}
	if got[1].Target != "mcp:github/get_me" {
		t.Errorf("target = %q, want mcp:github/get_me", got[1].Target)
	}
}

func TestEventsSkipsBlankLines(t *testing.T) {
	if got := collect(t, write(t, "\n"+recorded+"\n\n")); len(got) != 2 {
		t.Errorf("events = %d, want 2 with blank lines ignored", len(got))
	}
}

func TestEventsRejectsMalformedLine(t *testing.T) {
	err := New(write(t, `{"ts":`)).Events(context.Background(), func(event.Event) error { return nil })
	if err == nil {
		t.Fatal("Events() error = nil, want decode error naming the line")
	}
}

func TestEventsPropagatesEmitError(t *testing.T) {
	sentinel := errors.New("sentinel")
	err := New(write(t, recorded)).Events(context.Background(), func(event.Event) error { return sentinel })
	if !errors.Is(err, sentinel) {
		t.Fatalf("Events() error = %v, want wrapped sentinel", err)
	}
}

func TestEventsHonoursCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := New(write(t, recorded)).Events(ctx, func(event.Event) error { return nil })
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
	var _ adapter.Source = New("x")
	if got := New("x").Name(); got != "proxy-log" {
		t.Errorf("Name() = %q, want proxy-log", got)
	}
}

func TestEventsReturnsOnCancelWhileReadBlocks(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Close()
	path := fmt.Sprintf("/dev/fd/%d", reader.Fd())
	if _, statErr := os.Stat(path); statErr != nil {
		t.Skipf("no /dev/fd on this platform: %v", statErr)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- NewWithWorkers(path, 2).Events(ctx, func(event.Event) error { return nil })
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Events() stayed blocked on an idle pipe after cancel")
	}
	_ = reader.Close()
}
