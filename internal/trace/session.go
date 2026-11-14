package trace

import (
	"sort"
	"strings"

	"github.com/mharshil1234/nhi-probe/internal/adapter"
	"github.com/mharshil1234/nhi-probe/internal/event"
	"github.com/mharshil1234/nhi-probe/internal/scan"
)

const (
	pathSeparator  = " > "
	inferredMarker = "-inferred"
)

type session struct {
	id        string
	calls     []event.Event
	delegated map[string]delegationEdge
	agents    map[string]bool
}

type delegationEdge struct {
	from     string
	inferred bool
}

func newSession(id string) *session {
	return &session{
		id:        id,
		delegated: make(map[string]delegationEdge),
		agents:    make(map[string]bool),
	}
}

func (s *session) observe(e event.Event) {
	switch e.Kind {
	case adapter.KindToolCall:
		s.calls = append(s.calls, e)
		s.agents[e.Agent] = true
	case adapter.KindDelegation:
		to := strings.TrimPrefix(e.Target, "agent:")
		s.delegated[to] = delegationEdge{from: e.Agent, inferred: strings.HasSuffix(e.Source, inferredMarker)}
		s.agents[e.Agent] = true
		s.agents[to] = true
	case adapter.KindAgentStart:
		s.agents[e.Agent] = true
	}
}

func (s *session) chain(agent string) ([]string, bool) {
	var out []string
	inferred := false
	seen := make(map[string]bool)
	current := agent
	for {
		if seen[current] {
			break
		}
		seen[current] = true
		out = append(out, current)
		edge, ok := s.delegated[current]
		if !ok {
			break
		}
		inferred = inferred || edge.inferred
		current = edge.from
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, inferred
}

func (s *session) resolve(wiring *scan.Result, into *table) {
	sort.SliceStable(s.calls, func(i, j int) bool {
		if !s.calls[i].TS.Equal(s.calls[j].TS) {
			return s.calls[i].TS.Before(s.calls[j].TS)
		}
		return s.calls[i].Span < s.calls[j].Span
	})

	for _, call := range s.calls {
		chain, inferred := s.chain(call.Agent)
		target := qualify(call, wiring)
		path := strings.Join(append(append([]string{}, chain...), target), pathSeparator)

		nhi, use := identify(call, wiring)
		if nhi == "" {
			continue
		}

		into.add(Edge{
			NHI:       nhi,
			Agent:     call.Agent,
			Path:      path,
			Use:       use,
			Calls:     1,
			FirstSeen: call.TS,
			LastSeen:  call.TS,
			Inferred:  inferred,
		})

		for _, upstream := range chain[:max(len(chain)-1, 0)] {
			into.add(Edge{
				NHI:       nhi,
				Agent:     upstream,
				Path:      path,
				Use:       UseDelegated,
				Calls:     1,
				FirstSeen: call.TS,
				LastSeen:  call.TS,
				Inferred:  inferred,
			})
		}
	}
}

func identify(call event.Event, wiring *scan.Result) (string, Use) {
	if call.NHI != "" {
		return "fp:" + call.NHI, UseDirect
	}
	for _, w := range wiring.Wirings {
		if w.Agent != call.Agent || w.EnvVar == "" {
			continue
		}
		return "env:" + w.EnvVar, UseImplicit
	}
	return "", UseImplicit
}

func qualify(call event.Event, wiring *scan.Result) string {
	target := call.Target
	if !strings.HasPrefix(target, "mcp:") || strings.Contains(strings.TrimPrefix(target, "mcp:"), "/") {
		return target
	}
	tool := strings.TrimPrefix(target, "mcp:")
	if server, ok := wiring.ServerFor(call.Agent, tool); ok && server != "" {
		return "mcp:" + server + "/" + tool
	}
	return target
}
