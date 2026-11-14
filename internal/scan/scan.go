package scan

import (
	"context"
	"sort"
)

type Resolution string

const (
	ResolutionReference Resolution = "reference_discovered"
	ResolutionEnvName   Resolution = "env_name_resolved"
	ResolutionValue     Resolution = "value_fingerprinted"
)

type Wiring struct {
	Agent       string
	Server      string
	Transport   string
	URL         string
	EnvVar      string
	Resolution  Resolution
	Fingerprint string
	Masked      string
	Provider    string
	Tools       []string
	ConfigPath  string
}

type Parser interface {
	Name() string
	Parse(ctx context.Context, path string, emit func(Wiring) error) error
}

type Result struct {
	Wirings []Wiring
}

func (r *Result) Add(w Wiring) {
	r.Wirings = append(r.Wirings, w)
}

func (r *Result) Sort() {
	sort.SliceStable(r.Wirings, func(i, j int) bool {
		a, b := r.Wirings[i], r.Wirings[j]
		if a.Agent != b.Agent {
			return a.Agent < b.Agent
		}
		if a.Server != b.Server {
			return a.Server < b.Server
		}
		return a.EnvVar < b.EnvVar
	})
}

func (r *Result) Fingerprints() []string {
	seen := make(map[string]bool)
	var out []string
	for _, w := range r.Wirings {
		if w.Fingerprint == "" || seen[w.Fingerprint] {
			continue
		}
		seen[w.Fingerprint] = true
		out = append(out, w.Fingerprint)
	}
	sort.Strings(out)
	return out
}

func (r *Result) ServerFor(agent, tool string) (string, bool) {
	for _, w := range r.Wirings {
		if w.Agent != agent {
			continue
		}
		if len(w.Tools) == 0 {
			return w.Server, true
		}
		for _, candidate := range w.Tools {
			if candidate == tool {
				return w.Server, true
			}
		}
	}
	return "", false
}

func (r *Result) WiringsFor(agent, server string) []Wiring {
	var out []Wiring
	for _, w := range r.Wirings {
		if w.Agent == agent && w.Server == server {
			out = append(out, w)
		}
	}
	return out
}
