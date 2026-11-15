package trace

import (
	"reflect"
	"testing"

	"github.com/mharshil1234/nhi-probe/internal/scan"
)

func TestUnwiredRiskSkipsUnmatchableFingerprints(t *testing.T) {
	wiring := &scan.Result{}
	wiring.Add(scan.Wiring{Agent: "coder_agent", Server: "github", EnvVar: "GITHUB_PAT_CODER"})

	edges := []Edge{{NHI: "fp:291c139d9921", Agent: "coder_agent", Use: UseDirect, Calls: 1}}
	if got := unwiredRisks(edges, wiring, nil); len(got) != 0 {
		t.Errorf("unwiredRisks() = %+v, want none: scan cannot fingerprint an env reference, so an fp identity can never match", got)
	}
}

func TestUnwiredRiskFiresWhenScanHasFingerprints(t *testing.T) {
	wiring := &scan.Result{}
	wiring.Add(scan.Wiring{Agent: "other_agent", Fingerprint: "aaaaaaaaaaaa"})

	edges := []Edge{{NHI: "fp:291c139d9921", Agent: "coder_agent", Use: UseDirect, Calls: 1}}
	got := unwiredRisks(edges, wiring, nil)
	if len(got) != 1 || got[0].Kind != RiskUnwiredNHI {
		t.Fatalf("unwiredRisks() = %+v, want one unwired_nhi risk", got)
	}
}

func TestUnusedRiskReportsWiringNeverSeen(t *testing.T) {
	wiring := &scan.Result{}
	wiring.Add(scan.Wiring{Agent: "idle_agent", EnvVar: "UNUSED_TOKEN"})

	got := unusedRisks(nil, wiring, nil)
	if len(got) != 1 || got[0].NHI != "env:UNUSED_TOKEN" || got[0].Severity != SeverityLow {
		t.Fatalf("unusedRisks() = %+v, want one low-severity unused_nhi", got)
	}
}

func TestSharedRiskNeedsThreeAgents(t *testing.T) {
	two := []Edge{
		{NHI: "env:T", Agent: "a"}, {NHI: "env:T", Agent: "b"},
	}
	if got := sharedRisks(two); len(got) != 0 {
		t.Errorf("sharedRisks() with 2 agents = %+v, want none", got)
	}
	three := append(two, Edge{NHI: "env:T", Agent: "c"})
	got := sharedRisks(three)
	if len(got) != 1 || got[0].Kind != RiskSharedNHI {
		t.Fatalf("sharedRisks() with 3 agents = %+v, want one shared_nhi", got)
	}
}

func TestUnusedRiskCountsReconciledAlias(t *testing.T) {
	wiring := &scan.Result{}
	wiring.Add(scan.Wiring{Agent: "coder_agent", Server: "github", EnvVar: "GITHUB_PAT_CODER"})

	edges := []Edge{{
		NHI: "fp:291c139d9921", Alias: "env:GITHUB_PAT_CODER", Reconciled: true,
		Agent: "coder_agent", Use: UseImplicit, Calls: 1,
	}}
	if got := unusedRisks(edges, wiring, nil); len(got) != 0 {
		t.Errorf("unusedRisks() = %+v, want none: the reference was used, then reconciled to a fingerprint", got)
	}
}

func TestUnwiredRisksHonoursReconciledBinding(t *testing.T) {
	wiring := &scan.Result{Wirings: []scan.Wiring{
		{Agent: "coder_agent", Server: "github", EnvVar: "GITHUB_PAT_CODER"},
		{Agent: "codex", Server: "notion", EnvVar: "NOTION_TOKEN", Fingerprint: "383105a92102"},
	}}
	edges := []Edge{
		{NHI: "fp:291c139d9921", Agent: "coder_agent", Path: "coder_agent > mcp:github/issue_write", Use: UseDirect},
	}
	bound := []binding{
		{env: "env:GITHUB_PAT_CODER", fingerprint: "291c139d9921", agent: "coder_agent", server: "github"},
	}

	if got := unwiredRisks(edges, wiring, bound); len(got) != 0 {
		t.Errorf("unwiredRisks() = %+v, want none: the binding proves coder_agent is wired to this fingerprint", got)
	}
	if got := unwiredRisks(edges, wiring, nil); len(got) != 1 {
		t.Errorf("unwiredRisks() without the binding = %+v, want one risk", got)
	}
}

func TestPassthroughRiskOnlyNamesAgentsNotWiredToTheCredential(t *testing.T) {
	wiring := &scan.Result{}
	wiring.Add(scan.Wiring{Agent: "coder_agent", Server: "github", EnvVar: "GITHUB_PAT_CODER"})
	wiring.Add(scan.Wiring{Agent: "lead_agent", Server: "github", EnvVar: "GITHUB_PAT_CODER"})

	tests := []struct {
		name   string
		edges  []Edge
		agents []string
	}{
		{
			name: "unwired supervisor is flagged",
			edges: []Edge{
				{NHI: "env:GITHUB_PAT_CODER", Agent: "coder_agent", Use: UseImplicit, Calls: 1},
				{NHI: "env:GITHUB_PAT_CODER", Agent: "root_agent", Use: UseDelegated, Calls: 1},
			},
			agents: []string{"root_agent"},
		},
		{
			name: "wired supervisor is not",
			edges: []Edge{
				{NHI: "env:GITHUB_PAT_CODER", Agent: "coder_agent", Use: UseImplicit, Calls: 1},
				{NHI: "env:GITHUB_PAT_CODER", Agent: "lead_agent", Use: UseDelegated, Calls: 1},
			},
		},
		{
			name: "mixed chain names only the unwired hop",
			edges: []Edge{
				{NHI: "env:GITHUB_PAT_CODER", Agent: "lead_agent", Use: UseDelegated, Calls: 1},
				{NHI: "env:GITHUB_PAT_CODER", Agent: "root_agent", Use: UseDelegated, Calls: 1},
			},
			agents: []string{"root_agent"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := passthroughRisks(tt.edges, wiring, nil)
			if tt.agents == nil {
				if len(got) != 0 {
					t.Fatalf("passthroughRisks() = %+v, want none", got)
				}
				return
			}
			if len(got) != 1 || !reflect.DeepEqual(got[0].Agents, tt.agents) {
				t.Fatalf("passthroughRisks() = %+v, want one risk naming %v", got, tt.agents)
			}
		})
	}
}

func TestUnusedRiskHonoursReconciledBindingForDirectUse(t *testing.T) {
	wiring := &scan.Result{}
	wiring.Add(scan.Wiring{Agent: "codex", Server: "slack", EnvVar: "SLACK_BOT_TOKEN"})
	edges := []Edge{{NHI: "fp:7c32ae926d88", Agent: "codex", Use: UseDirect, Calls: 8}}
	bound := []binding{{env: "env:SLACK_BOT_TOKEN", fingerprint: "7c32ae926d88", agent: "codex", server: "slack"}}

	if got := unusedRisks(edges, wiring, bound); len(got) != 0 {
		t.Errorf("unusedRisks() = %+v, want none: the reference is bound to a fingerprint used directly", got)
	}
	if got := unusedRisks(edges, wiring, nil); len(got) != 1 {
		t.Errorf("unusedRisks() without the binding = %+v, want one risk", got)
	}
}

func TestUnwiredRiskChecksReconciledFingerprints(t *testing.T) {
	wiring := &scan.Result{}
	wiring.Add(scan.Wiring{Agent: "codex", Server: "github", EnvVar: "GITHUB_PERSONAL_ACCESS_TOKEN"})
	wiring.Add(scan.Wiring{Agent: "coder_agent", Server: "github", EnvVar: "GITHUB_PAT_CODER"})
	bound := []binding{{env: "env:GITHUB_PERSONAL_ACCESS_TOKEN", fingerprint: "979b495122b7", agent: "codex", server: "github"}}
	edges := []Edge{
		{NHI: "fp:979b495122b7", Agent: "codex", Use: UseDirect, Calls: 1},
		{NHI: "fp:979b495122b7", Agent: "coder_agent", Use: UseDirect, Calls: 2},
		{NHI: "fp:a67b34875d4a", Agent: "coder_agent", Use: UseDirect, Calls: 3},
	}

	got := unwiredRisks(edges, wiring, bound)
	if len(got) != 1 {
		t.Fatalf("unwiredRisks() = %+v, want exactly one risk", got)
	}
	if got[0].NHI != "fp:979b495122b7" || !reflect.DeepEqual(got[0].Agents, []string{"coder_agent"}) {
		t.Errorf("risk = %+v, want coder_agent flagged for codex's reconciled credential", got[0])
	}
}

func TestSharedRiskCountsOnlyAgentsThatPresentTheCredential(t *testing.T) {
	tests := []struct {
		name  string
		edges []Edge
		want  int
	}{
		{
			name: "two presenters and two delegators",
			edges: []Edge{
				{NHI: "fp:383105a92102", Agent: "codex", Use: UseDirect},
				{NHI: "fp:383105a92102", Agent: "notion_agent", Use: UseDirect},
				{NHI: "fp:383105a92102", Agent: "coder_agent", Use: UseDelegated},
				{NHI: "fp:383105a92102", Agent: "root_agent", Use: UseDelegated},
			},
			want: 0,
		},
		{
			name: "three presenters",
			edges: []Edge{
				{NHI: "fp:383105a92102", Agent: "codex", Use: UseDirect},
				{NHI: "fp:383105a92102", Agent: "notion_agent", Use: UseImplicit},
				{NHI: "fp:383105a92102", Agent: "other_agent", Use: UseDirect},
			},
			want: 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sharedRisks(tt.edges); len(got) != tt.want {
				t.Errorf("sharedRisks() = %+v, want %d risk(s)", got, tt.want)
			}
		})
	}
}
