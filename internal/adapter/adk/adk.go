package adk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/mharshil1234/nhi-probe/internal/adapter"
	"github.com/mharshil1234/nhi-probe/internal/event"
)

const (
	SourceName    = "adk-trace"
	InferredName  = "adk-trace-inferred"
	opInvokeAgent = "invoke_agent"
	opExecuteTool = "execute_tool"
	toolTypeMCP   = "McpTool"
	toolTypeAgent = "TransferToAgentTool"

	labelOperation    = "gen_ai.operation.name"
	labelAgent        = "gen_ai.agent.name"
	labelToolName     = "gen_ai.tool.name"
	labelToolType     = "gen_ai.tool.type"
	labelInvocationID = "gcp.vertex.agent.invocation_id"
	labelConversation = "gen_ai.conversation.id"
)

var ErrNoSession = errors.New("no invocation, conversation or trace identifier")

type Source struct {
	path string
}

func New(path string) *Source {
	return &Source{path: path}
}

func (s *Source) Name() string {
	return SourceName
}

type document struct {
	TraceID string `json:"traceId"`
	Spans   []span `json:"spans"`
}

type span struct {
	SpanID       string            `json:"spanId"`
	ParentSpanID string            `json:"parentSpanId"`
	Name         string            `json:"name"`
	StartTime    time.Time         `json:"startTime"`
	EndTime      time.Time         `json:"endTime"`
	Labels       map[string]string `json:"labels"`
}

func (s span) label(key string) string {
	return s.Labels[key]
}

type invocation struct {
	span     span
	transfer *span
}

func (s *Source) Events(ctx context.Context, emit func(event.Event) error) error {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return fmt.Errorf("read adk trace %s: %w", s.path, err)
	}
	return s.decode(ctx, raw, emit)
}

func (s *Source) decode(ctx context.Context, raw []byte, emit func(event.Event) error) error {
	var doc document
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("decode adk trace %s: %w", s.path, err)
	}

	session := sessionID(doc)
	if session == "" {
		return fmt.Errorf("adk trace %s: %w", s.path, ErrNoSession)
	}

	agents, calls := classify(doc.Spans)

	for _, inv := range agents {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("adk trace %s: %w", s.path, err)
		}
		if err := emit(event.Event{
			TS:         inv.span.StartTime,
			Source:     SourceName,
			Session:    session,
			Span:       inv.span.SpanID,
			ParentSpan: inv.span.ParentSpanID,
			Agent:      inv.span.label(labelAgent),
			Kind:       adapter.KindAgentStart,
			Target:     "agent:" + inv.span.label(labelAgent),
		}); err != nil {
			return fmt.Errorf("emit adk agent start %s: %w", inv.span.SpanID, err)
		}
	}

	for _, call := range calls {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("adk trace %s: %w", s.path, err)
		}
		if err := emit(event.Event{
			TS:         call.StartTime,
			Source:     SourceName,
			Session:    session,
			Span:       call.SpanID,
			ParentSpan: call.ParentSpanID,
			Agent:      call.label(labelAgent),
			Kind:       adapter.KindToolCall,
			Target:     "mcp:" + call.label(labelToolName),
		}); err != nil {
			return fmt.Errorf("emit adk tool call %s: %w", call.SpanID, err)
		}
	}

	for _, edge := range inferDelegations(agents) {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("adk trace %s: %w", s.path, err)
		}
		if err := emit(edge.toEvent(session)); err != nil {
			return fmt.Errorf("emit adk delegation %s: %w", edge.to.SpanID, err)
		}
	}
	return nil
}

func sessionID(doc document) string {
	for _, key := range []string{labelInvocationID, labelConversation} {
		for _, sp := range doc.Spans {
			if value := sp.label(key); value != "" {
				return value
			}
		}
	}
	return doc.TraceID
}

func classify(spans []span) ([]invocation, []span) {
	var agents []invocation
	var calls []span
	transfers := make(map[string]*span)

	for i := range spans {
		sp := spans[i]
		if sp.label(labelOperation) == opExecuteTool && sp.label(labelToolType) == toolTypeAgent {
			transfers[sp.ParentSpanID] = &spans[i]
		}
	}
	for i := range spans {
		sp := spans[i]
		switch {
		case sp.label(labelOperation) == opInvokeAgent:
			agents = append(agents, invocation{span: sp, transfer: transfers[sp.SpanID]})
		case sp.label(labelOperation) == opExecuteTool && sp.label(labelToolType) == toolTypeMCP:
			calls = append(calls, sp)
		}
	}
	sort.SliceStable(agents, func(i, j int) bool {
		return agents[i].span.StartTime.Before(agents[j].span.StartTime)
	})
	sort.SliceStable(calls, func(i, j int) bool {
		return calls[i].StartTime.Before(calls[j].StartTime)
	})
	return agents, calls
}

type delegation struct {
	from     span
	to       span
	transfer span
}

func (d delegation) toEvent(session string) event.Event {
	return event.Event{
		TS:         d.to.StartTime,
		Source:     InferredName,
		Session:    session,
		Span:       d.to.SpanID,
		ParentSpan: d.transfer.SpanID,
		Agent:      d.from.label(labelAgent),
		Kind:       adapter.KindDelegation,
		Target:     "agent:" + d.to.label(labelAgent),
	}
}

func inferDelegations(agents []invocation) []delegation {
	var edges []delegation
	for i, receiver := range agents {
		var best *invocation
		for j := range agents[:i] {
			candidate := agents[j]
			if candidate.transfer == nil || candidate.span.SpanID == receiver.span.SpanID {
				continue
			}
			if candidate.transfer.EndTime.After(receiver.span.StartTime) {
				continue
			}
			if best == nil || candidate.transfer.EndTime.After(best.transfer.EndTime) {
				chosen := agents[j]
				best = &chosen
			}
		}
		if best != nil {
			edges = append(edges, delegation{from: best.span, to: receiver.span, transfer: *best.transfer})
		}
	}
	return edges
}
