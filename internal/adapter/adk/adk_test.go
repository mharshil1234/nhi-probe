package adk

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mharshil1234/nhi-probe/internal/adapter"
	"github.com/mharshil1234/nhi-probe/internal/event"
)

const fixture = "../testdata/adk_trace.json"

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

func byKind(events []event.Event, kind string) []event.Event {
	var out []event.Event
	for _, e := range events {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

func TestAgentStartsFromRealTrace(t *testing.T) {
	starts := byKind(collect(t, fixture), adapter.KindAgentStart)
	want := []string{"root_agent", "coder_agent"}
	if len(starts) != len(want) {
		t.Fatalf("agent starts = %d, want %d", len(starts), len(want))
	}
	for i, name := range want {
		if starts[i].Agent != name {
			t.Errorf("agent start %d = %q, want %q", i, starts[i].Agent, name)
		}
	}
}

func TestToolCallsOnlyIncludeMCPTools(t *testing.T) {
	calls := byKind(collect(t, fixture), adapter.KindToolCall)
	if len(calls) != 1 {
		t.Fatalf("tool calls = %d, want 1 (issue_write); transfer_to_agent must not count", len(calls))
	}
	if calls[0].Target != "mcp:issue_write" {
		t.Errorf("target = %q, want mcp:issue_write", calls[0].Target)
	}
	if calls[0].Agent != "coder_agent" {
		t.Errorf("agent = %q, want coder_agent", calls[0].Agent)
	}
}

func TestDelegationIsInferredFromTransferTiming(t *testing.T) {
	edges := byKind(collect(t, fixture), adapter.KindDelegation)
	if len(edges) != 1 {
		t.Fatalf("delegation edges = %d, want 1", len(edges))
	}
	edge := edges[0]
	if edge.Agent != "root_agent" {
		t.Errorf("delegation from %q, want root_agent", edge.Agent)
	}
	if edge.Target != "agent:coder_agent" {
		t.Errorf("delegation to %q, want agent:coder_agent", edge.Target)
	}
}

func TestInferredEdgesAreMarkedSeparately(t *testing.T) {
	for _, e := range collect(t, fixture) {
		switch e.Kind {
		case adapter.KindDelegation:
			if e.Source != InferredName {
				t.Errorf("delegation source = %q, want %q so inference is visible in output", e.Source, InferredName)
			}
		default:
			if e.Source != SourceName {
				t.Errorf("observed event source = %q, want %q", e.Source, SourceName)
			}
		}
	}
}

func TestOriginalParentSpanIsPreserved(t *testing.T) {
	events := collect(t, fixture)
	calls := byKind(events, adapter.KindToolCall)
	if got := calls[0].ParentSpan; got != "00000000000000000008" {
		t.Errorf("tool call parent_span = %q, want the coder_agent invoke span", got)
	}
	edges := byKind(events, adapter.KindDelegation)
	if got := edges[0].ParentSpan; got != "00000000000000000007" {
		t.Errorf("delegation parent_span = %q, want the transfer_to_agent span for provenance", got)
	}
}

func TestEventsCarryNoFingerprint(t *testing.T) {
	for _, e := range collect(t, fixture) {
		if e.NHI != "" {
			t.Errorf("event %s NHI = %q, want empty because the trace exposes no credential", e.Span, e.NHI)
		}
	}
}

func TestEventsShareOneSession(t *testing.T) {
	events := collect(t, fixture)
	for _, e := range events {
		if e.Session != events[0].Session {
			t.Errorf("event %s session = %q, want %q", e.Span, e.Session, events[0].Session)
		}
	}
	if events[0].Session == "" {
		t.Error("session is empty, want the ADK invocation id")
	}
}

func TestMCPProtocolSpansAreNotToolCalls(t *testing.T) {
	for _, e := range collect(t, fixture) {
		if e.Target == "mcp:initialize" || e.Target == "mcp:tools/list" {
			t.Errorf("protocol span emitted as event: %+v", e)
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
	err := New(filepath.Join(t.TempDir(), "absent.json")).Events(context.Background(), func(event.Event) error { return nil })
	if err == nil {
		t.Fatal("Events() error = nil, want error for missing file")
	}
}

func TestSourceName(t *testing.T) {
	var _ adapter.Source = New(fixture)
	if got := New(fixture).Name(); got != SourceName {
		t.Errorf("Name() = %q, want %q", got, SourceName)
	}
}

func testSpan(id, agent string, start, end int, labels map[string]string) span {
	at := func(sec int) time.Time {
		return time.Date(2026, 1, 1, 0, 0, sec, 0, time.UTC)
	}
	all := map[string]string{labelAgent: agent}
	for k, v := range labels {
		all[k] = v
	}
	return span{SpanID: id, StartTime: at(start), EndTime: at(end), Labels: all}
}

func testInvocation(agent string, start, end, transferStart, transferEnd int) invocation {
	agentSpan := testSpan("inv-"+agent, agent, start, end, map[string]string{
		labelOperation: opInvokeAgent,
	})
	transfer := testSpan("tr-"+agent, agent, transferStart, transferEnd, map[string]string{
		labelOperation: opExecuteTool,
		labelToolName:  "transfer_to_agent",
		labelToolType:  toolTypeAgent,
	})
	return invocation{span: agentSpan, transfer: &transfer}
}

func TestInferDelegationsChainsEveryHop(t *testing.T) {
	agents := []invocation{
		testInvocation("agent_a", 1, 40, 2, 3),
		testInvocation("agent_b", 5, 39, 6, 7),
		{span: testSpan("inv-agent_c", "agent_c", 10, 38, map[string]string{
			labelOperation: opInvokeAgent,
		})},
	}

	got := inferDelegations(agents)
	if len(got) != 2 {
		t.Fatalf("delegations = %d, want 2: a two-hop handoff yields one edge per hop", len(got))
	}
	want := []struct{ from, to string }{{"agent_a", "agent_b"}, {"agent_b", "agent_c"}}
	for i, w := range want {
		if from := got[i].from.label(labelAgent); from != w.from {
			t.Errorf("delegation %d from = %q, want %q", i, from, w.from)
		}
		if to := got[i].to.label(labelAgent); to != w.to {
			t.Errorf("delegation %d to = %q, want %q", i, to, w.to)
		}
	}
}

func TestInferDelegationsPicksTheNearestTransfer(t *testing.T) {
	agents := []invocation{
		testInvocation("agent_a", 1, 40, 2, 3),
		testInvocation("agent_b", 5, 39, 6, 7),
		{span: testSpan("inv-agent_c", "agent_c", 10, 38, map[string]string{
			labelOperation: opInvokeAgent,
		})},
	}

	for _, d := range inferDelegations(agents) {
		if d.to.label(labelAgent) != "agent_c" {
			continue
		}
		if from := d.from.label(labelAgent); from != "agent_b" {
			t.Errorf("agent_c delegated from %q, want agent_b: the nearest preceding transfer wins, and blaming the outermost agent would misattribute the credential", from)
		}
		return
	}
	t.Error("no delegation to agent_c")
}

func FuzzDecodeNeverPanicsAndOnlyEmitsKnownKinds(f *testing.F) {
	real, err := os.ReadFile(fixture)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(real)
	f.Add([]byte(`{"traceId":"t","spans":[]}`))
	f.Add([]byte(`{"traceId":"t","spans":[{"spanId":"1","name":"invoke_agent a","labels":{"gen_ai.agent.name":"a","gen_ai.operation.name":"invoke_agent"}}]}`))
	f.Add([]byte(`not json`))

	kinds := map[string]bool{adapter.KindAgentStart: true, adapter.KindToolCall: true, adapter.KindDelegation: true}
	f.Fuzz(func(t *testing.T, raw []byte) {
		src := New("fuzz.json")
		_ = src.decode(context.Background(), raw, func(e event.Event) error {
			if !kinds[e.Kind] {
				t.Fatalf("emitted unknown kind %q", e.Kind)
			}
			if e.NHI != "" {
				t.Fatalf("a trace that carries no credential produced NHI %q", e.NHI)
			}
			if e.Session == "" {
				t.Fatal("emitted an event without a session")
			}
			return nil
		})
	})
}
