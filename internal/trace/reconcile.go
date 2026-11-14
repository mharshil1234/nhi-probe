package trace

import (
	"sort"
	"strings"

	"github.com/mharshil1234/nhi-probe/internal/scan"
)

const (
	envPrefix    = "env:"
	mcpPrefix    = "mcp:"
	unknownValue = ""
)

type binding struct {
	env         string
	fingerprint string
	agent       string
	server      string
}

func reconcile(edges []Edge, wiring *scan.Result) ([]Edge, []binding) {
	observed := observedFingerprints(edges)
	if len(observed) == 0 {
		return edges, nil
	}

	bindings := make(map[string]binding)
	for _, key := range sortedPairs(observed) {
		prints := observed[key]
		if len(prints) != 1 {
			continue
		}
		candidates := wiring.WiringsFor(key.agent, key.server)
		if len(candidates) != 1 {
			continue
		}
		candidate := candidates[0]
		if candidate.EnvVar == "" || candidate.Fingerprint != "" {
			continue
		}
		env := envPrefix + candidate.EnvVar
		if existing, ok := bindings[env]; ok && existing.fingerprint != prints[0] {
			delete(bindings, env)
			continue
		}
		bindings[env] = binding{
			env:         env,
			fingerprint: prints[0],
			agent:       key.agent,
			server:      key.server,
		}
	}
	if len(bindings) == 0 {
		return edges, nil
	}

	out := newTable()
	for _, e := range edges {
		if bound, ok := bindings[e.NHI]; ok {
			e.Alias = e.NHI
			e.NHI = fingerprintPrefix + bound.fingerprint
			e.Reconciled = true
			e.Inferred = true
		}
		out.add(e)
	}

	ordered := make([]binding, 0, len(bindings))
	for _, b := range bindings {
		ordered = append(ordered, b)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i].env < ordered[j].env })
	return out.sorted(), ordered
}

type agentServer struct {
	agent  string
	server string
}

func observedFingerprints(edges []Edge) map[agentServer][]string {
	out := make(map[agentServer][]string)
	seen := make(map[string]bool)
	for _, e := range edges {
		if !strings.HasPrefix(e.NHI, fingerprintPrefix) {
			continue
		}
		server := serverFromPath(e.Path)
		if server == unknownValue {
			continue
		}
		key := agentServer{agent: e.Agent, server: server}
		print := strings.TrimPrefix(e.NHI, fingerprintPrefix)
		dedupe := key.agent + "\x00" + key.server + "\x00" + print
		if seen[dedupe] {
			continue
		}
		seen[dedupe] = true
		out[key] = append(out[key], print)
	}
	for key := range out {
		sort.Strings(out[key])
	}
	return out
}

func serverFromPath(path string) string {
	segments := strings.Split(path, pathSeparator)
	target := segments[len(segments)-1]
	if !strings.HasPrefix(target, mcpPrefix) {
		return unknownValue
	}
	server, _, found := strings.Cut(strings.TrimPrefix(target, mcpPrefix), "/")
	if !found {
		return unknownValue
	}
	return server
}

func sortedPairs(m map[agentServer][]string) []agentServer {
	out := make([]agentServer, 0, len(m))
	for key := range m {
		out = append(out, key)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].agent != out[j].agent {
			return out[i].agent < out[j].agent
		}
		return out[i].server < out[j].server
	})
	return out
}
