package trace

import (
	"strings"
	"time"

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
	calls     map[callKey]*callCount
	delegated map[string]delegationEdge
	agents    map[string]bool
}

type callKey struct {
	agent  string
	target string
	nhi    string
}

type callCount struct {
	calls     int
	firstSeen time.Time
	lastSeen  time.Time
}

type delegationEdge struct {
	from     string
	inferred bool
}

func newSession(id string) *session {
	return &session{
		id:        id,
		calls:     make(map[callKey]*callCount),
		delegated: make(map[string]delegationEdge),
		agents:    make(map[string]bool),
	}
}

func (s *session) observe(e event.Event) {
	switch e.Kind {
	case adapter.KindToolCall:
		for _, nhi := range credentialsOf(e) {
			s.count(callKey{agent: e.Agent, target: e.Target, nhi: nhi}, e.TS)
		}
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

func (s *session) count(key callKey, ts time.Time) {
	seen, ok := s.calls[key]
	if !ok {
		s.calls[key] = &callCount{calls: 1, firstSeen: ts, lastSeen: ts}
		return
	}
	seen.calls++
	if ts.Before(seen.firstSeen) {
		seen.firstSeen = ts
	}
	if ts.After(seen.lastSeen) {
		seen.lastSeen = ts
	}
}

func credentialsOf(e event.Event) []string {
	if len(e.NHIs) == 0 {
		return []string{e.NHI}
	}
	out := e.NHIs
	if e.NHI != "" && !contains(out, e.NHI) {
		out = append([]string{e.NHI}, out...)
	}
	return out
}

func contains(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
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
	for key, seen := range s.calls {
		chain, inferred := s.chain(key.agent)
		target := qualify(key.agent, key.target, wiring)
		path := strings.Join(append(append([]string{}, chain...), target), pathSeparator)

		nhi, use := identify(key.agent, target, key.nhi, wiring)
		if nhi == "" {
			continue
		}

		into.add(Edge{
			NHI:       nhi,
			Agent:     key.agent,
			Path:      path,
			Use:       use,
			Calls:     seen.calls,
			FirstSeen: seen.firstSeen,
			LastSeen:  seen.lastSeen,
			Inferred:  inferred,
		})

		for _, upstream := range chain[:max(len(chain)-1, 0)] {
			into.add(Edge{
				NHI:       nhi,
				Agent:     upstream,
				Path:      path,
				Use:       UseDelegated,
				Calls:     seen.calls,
				FirstSeen: seen.firstSeen,
				LastSeen:  seen.lastSeen,
				Inferred:  inferred,
			})
		}
	}
}

func identify(agent, target, nhi string, wiring *scan.Result) (string, Use) {
	if nhi != "" {
		return "fp:" + nhi, UseDirect
	}
	if server := serverFromPath(target); server != unknownValue {
		for _, w := range wiring.WiringsFor(agent, server) {
			if id := wiringNHI(w); id != "" {
				return id, UseImplicit
			}
		}
		return "", UseImplicit
	}
	for _, w := range wiring.Wirings {
		if w.Agent != agent {
			continue
		}
		if id := wiringNHI(w); id != "" {
			return id, UseImplicit
		}
	}
	return "", UseImplicit
}

func qualify(agent, target string, wiring *scan.Result) string {
	if !strings.HasPrefix(target, "mcp:") || strings.Contains(strings.TrimPrefix(target, "mcp:"), "/") {
		return target
	}
	tool := strings.TrimPrefix(target, "mcp:")
	if server, ok := wiring.ServerFor(agent, tool); ok && server != "" {
		return "mcp:" + server + "/" + tool
	}
	return target
}
