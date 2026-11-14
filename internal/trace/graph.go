package trace

import (
	"sort"
	"time"
)

type Use string

const (
	UseDirect    Use = "direct"
	UseImplicit  Use = "implicit"
	UseDelegated Use = "delegated"
)

type EdgeKey struct {
	NHI   string
	Agent string
	Path  string
	Use   Use
}

type Edge struct {
	NHI        string    `json:"nhi"`
	Agent      string    `json:"agent"`
	Path       string    `json:"path"`
	Use        Use       `json:"use"`
	Calls      int       `json:"calls"`
	FirstSeen  time.Time `json:"first_seen"`
	LastSeen   time.Time `json:"last_seen"`
	Inferred   bool      `json:"inferred"`
	Reconciled bool      `json:"reconciled,omitempty"`
	Alias      string    `json:"alias,omitempty"`
}

func (e Edge) key() EdgeKey {
	return EdgeKey{NHI: e.NHI, Agent: e.Agent, Path: e.Path, Use: e.Use}
}

type table struct {
	edges map[EdgeKey]Edge
}

func newTable() *table {
	return &table{edges: make(map[EdgeKey]Edge)}
}

func (t *table) add(e Edge) {
	key := e.key()
	existing, ok := t.edges[key]
	if !ok {
		t.edges[key] = e
		return
	}
	t.edges[key] = merge(existing, e)
}

func (t *table) mergeAll(other *table) {
	for _, e := range other.edges {
		t.add(e)
	}
}

func merge(a, b Edge) Edge {
	out := a
	out.Calls = a.Calls + b.Calls
	if b.FirstSeen.Before(out.FirstSeen) {
		out.FirstSeen = b.FirstSeen
	}
	if b.LastSeen.After(out.LastSeen) {
		out.LastSeen = b.LastSeen
	}
	out.Inferred = a.Inferred || b.Inferred
	out.Reconciled = a.Reconciled || b.Reconciled
	if out.Alias == "" {
		out.Alias = b.Alias
	}
	return out
}

func (t *table) sorted() []Edge {
	out := make([]Edge, 0, len(t.edges))
	for _, e := range t.edges {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].NHI != out[j].NHI {
			return out[i].NHI < out[j].NHI
		}
		if out[i].Agent != out[j].Agent {
			return out[i].Agent < out[j].Agent
		}
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Use < out[j].Use
	})
	return out
}

type Graph struct {
	Edges      []Edge       `json:"edges"`
	Risks      []Risk       `json:"risks"`
	Reconciled []Reconciled `json:"reconciled,omitempty"`
	Sessions   int          `json:"sessions"`
	Events     int          `json:"events"`
	Partial    bool         `json:"partial"`
}

type Reconciled struct {
	Reference   string `json:"reference"`
	Fingerprint string `json:"fingerprint"`
	Agent       string `json:"agent"`
	Server      string `json:"server"`
}
