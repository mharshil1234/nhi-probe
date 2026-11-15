package trace

import (
	"fmt"
	"sort"
	"strings"

	"github.com/mharshil1234/nhi-probe/internal/scan"
)

type Severity string

const (
	SeverityHigh   Severity = "high"
	SeverityMedium Severity = "medium"
	SeverityLow    Severity = "low"
)

const (
	sharedAgentThreshold = 3
	fingerprintPrefix    = "fp:"
)

type RiskKind string

const (
	RiskTokenPassthrough RiskKind = "token_passthrough"
	RiskSharedNHI        RiskKind = "shared_nhi"
	RiskUnusedNHI        RiskKind = "unused_nhi"
	RiskUnwiredNHI       RiskKind = "unwired_nhi"
)

type Risk struct {
	Kind     RiskKind `json:"kind"`
	Severity Severity `json:"severity"`
	NHI      string   `json:"nhi"`
	Agents   []string `json:"agents,omitempty"`
	Detail   string   `json:"detail"`
}

func risks(edges []Edge, wiring *scan.Result, bound []binding) []Risk {
	var out []Risk
	out = append(out, passthroughRisks(edges, wiring, bound)...)
	out = append(out, sharedRisks(edges)...)
	out = append(out, unusedRisks(edges, wiring, bound)...)
	out = append(out, unwiredRisks(edges, wiring, bound)...)

	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].NHI < out[j].NHI
	})
	return out
}

func passthroughRisks(edges []Edge, wiring *scan.Result, bound []binding) []Risk {
	wired, _ := wiredAgents(wiring, bound)
	byNHI := make(map[string][]string)
	for _, e := range edges {
		if e.Use == UseDelegated && !wired[e.NHI][e.Agent] {
			byNHI[e.NHI] = append(byNHI[e.NHI], e.Agent)
		}
	}
	var out []Risk
	for _, nhi := range sortedKeys(byNHI) {
		agents := unique(byNHI[nhi])
		out = append(out, Risk{
			Kind:     RiskTokenPassthrough,
			Severity: SeverityHigh,
			NHI:      nhi,
			Agents:   agents,
			Detail:   fmt.Sprintf("credential reached through %d delegating agent(s) that are not wired to it", len(agents)),
		})
	}
	return out
}

func sharedRisks(edges []Edge) []Risk {
	byNHI := make(map[string][]string)
	for _, e := range edges {
		if e.Use == UseDelegated {
			continue
		}
		byNHI[e.NHI] = append(byNHI[e.NHI], e.Agent)
	}
	var out []Risk
	for _, nhi := range sortedKeys(byNHI) {
		agents := unique(byNHI[nhi])
		if len(agents) < sharedAgentThreshold {
			continue
		}
		out = append(out, Risk{
			Kind:     RiskSharedNHI,
			Severity: SeverityMedium,
			NHI:      nhi,
			Agents:   agents,
			Detail:   fmt.Sprintf("one credential used by %d agents", len(agents)),
		})
	}
	return out
}

func unusedRisks(edges []Edge, wiring *scan.Result, bound []binding) []Risk {
	used := make(map[string]bool)
	for _, e := range edges {
		used[e.NHI] = true
		if e.Alias != "" {
			used[e.Alias] = true
		}
	}
	for _, b := range bound {
		if used[fingerprintPrefix+b.fingerprint] {
			used[b.env] = true
		}
	}
	var out []Risk
	seen := make(map[string]bool)
	for _, w := range wiring.Wirings {
		nhi := wiringNHI(w)
		if nhi == "" || seen[nhi] || used[nhi] {
			continue
		}
		seen[nhi] = true
		out = append(out, Risk{
			Kind:     RiskUnusedNHI,
			Severity: SeverityLow,
			NHI:      nhi,
			Agents:   []string{w.Agent},
			Detail:   fmt.Sprintf("wired to %s but never observed in use", w.Agent),
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].NHI < out[j].NHI })
	return out
}

func wiredAgents(wiring *scan.Result, bound []binding) (map[string]map[string]bool, bool) {
	wired := make(map[string]map[string]bool)
	fingerprinted := false
	for _, w := range wiring.Wirings {
		if w.Fingerprint != "" {
			fingerprinted = true
		}
		nhi := wiringNHI(w)
		if nhi == "" {
			continue
		}
		if wired[nhi] == nil {
			wired[nhi] = make(map[string]bool)
		}
		wired[nhi][w.Agent] = true
	}
	for _, b := range bound {
		agents := wired[b.env]
		if len(agents) == 0 {
			continue
		}
		nhi := fingerprintPrefix + b.fingerprint
		if wired[nhi] == nil {
			wired[nhi] = make(map[string]bool, len(agents))
		}
		for agent := range agents {
			wired[nhi][agent] = true
		}
	}
	return wired, fingerprinted
}

func unwiredRisks(edges []Edge, wiring *scan.Result, bound []binding) []Risk {
	wired, fingerprinted := wiredAgents(wiring, bound)
	var out []Risk
	seen := make(map[string]bool)
	for _, e := range edges {
		if e.Use == UseDelegated {
			continue
		}
		if strings.HasPrefix(e.NHI, fingerprintPrefix) && !fingerprinted && len(wired[e.NHI]) == 0 {
			continue
		}
		key := e.NHI + "\x00" + e.Agent
		if seen[key] || wired[e.NHI][e.Agent] {
			continue
		}
		seen[key] = true
		out = append(out, Risk{
			Kind:     RiskUnwiredNHI,
			Severity: SeverityHigh,
			NHI:      e.NHI,
			Agents:   []string{e.Agent},
			Detail:   fmt.Sprintf("%s used a credential it is not wired to", e.Agent),
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].NHI != out[j].NHI {
			return out[i].NHI < out[j].NHI
		}
		return out[i].Agents[0] < out[j].Agents[0]
	})
	return out
}

func wiringNHI(w scan.Wiring) string {
	if w.Fingerprint != "" {
		return fingerprintPrefix + w.Fingerprint
	}
	if w.EnvVar != "" {
		return "env:" + w.EnvVar
	}
	return ""
}

func sortedKeys(m map[string][]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func unique(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, v := range in {
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}
