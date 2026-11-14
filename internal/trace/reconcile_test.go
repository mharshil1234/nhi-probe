package trace

import (
	"testing"
	"time"

	"github.com/mharshil1234/nhi-probe/internal/scan"
)

func wiringWith(w ...scan.Wiring) *scan.Result {
	r := &scan.Result{}
	for _, item := range w {
		r.Add(item)
	}
	return r
}

func TestReconcileBindsEnvReferenceToObservedFingerprint(t *testing.T) {
	now := time.Now().UTC()
	edges := []Edge{
		{NHI: "env:GITHUB_PAT_CODER", Agent: "coder_agent", Use: UseImplicit,
			Path: "root_agent > coder_agent > mcp:github/issue_write", Calls: 1, FirstSeen: now, LastSeen: now},
		{NHI: "fp:291c139d9921", Agent: "coder_agent", Use: UseDirect,
			Path: "coder_agent > mcp:github/issue_write", Calls: 1, FirstSeen: now, LastSeen: now},
	}
	wiring := wiringWith(scan.Wiring{Agent: "coder_agent", Server: "github", EnvVar: "GITHUB_PAT_CODER"})

	got, bound := reconcile(edges, wiring)
	if len(bound) != 1 {
		t.Fatalf("bindings = %+v, want 1", bound)
	}
	if bound[0].fingerprint != "291c139d9921" || bound[0].env != "env:GITHUB_PAT_CODER" {
		t.Errorf("binding = %+v, want env:GITHUB_PAT_CODER to 291c139d9921", bound[0])
	}
	for _, e := range got {
		if e.NHI != "fp:291c139d9921" {
			t.Errorf("edge NHI = %q, want the fingerprint as canonical identity", e.NHI)
		}
		if e.Alias == "env:GITHUB_PAT_CODER" && !e.Reconciled {
			t.Error("reconciled edge is not marked Reconciled")
		}
	}
}

func TestReconcileMarksBoundEdgesInferred(t *testing.T) {
	now := time.Now().UTC()
	edges := []Edge{
		{NHI: "env:GITHUB_PAT_CODER", Agent: "coder_agent", Use: UseImplicit,
			Path: "coder_agent > mcp:github/issue_write", Calls: 1, FirstSeen: now, LastSeen: now},
		{NHI: "fp:aaaa", Agent: "coder_agent", Use: UseDirect,
			Path: "coder_agent > mcp:github/issue_write", Calls: 1, FirstSeen: now, LastSeen: now},
	}
	wiring := wiringWith(scan.Wiring{Agent: "coder_agent", Server: "github", EnvVar: "GITHUB_PAT_CODER"})
	got, _ := reconcile(edges, wiring)
	for _, e := range got {
		if e.Reconciled && !e.Inferred {
			t.Error("a reconciled edge must also be Inferred; the link is deduced, not observed")
		}
	}
}

func TestReconcileRefusesWhenTwoFingerprintsSeen(t *testing.T) {
	now := time.Now().UTC()
	edges := []Edge{
		{NHI: "env:GITHUB_PAT_CODER", Agent: "coder_agent", Use: UseImplicit,
			Path: "coder_agent > mcp:github/issue_write", Calls: 1, FirstSeen: now, LastSeen: now},
		{NHI: "fp:aaaa", Agent: "coder_agent", Use: UseDirect,
			Path: "coder_agent > mcp:github/issue_write", Calls: 1, FirstSeen: now, LastSeen: now},
		{NHI: "fp:bbbb", Agent: "coder_agent", Use: UseDirect,
			Path: "coder_agent > mcp:github/get_me", Calls: 1, FirstSeen: now, LastSeen: now},
	}
	wiring := wiringWith(scan.Wiring{Agent: "coder_agent", Server: "github", EnvVar: "GITHUB_PAT_CODER"})
	_, bound := reconcile(edges, wiring)
	if len(bound) != 0 {
		t.Errorf("bindings = %+v, want none when the agent presented two fingerprints to one server", bound)
	}
}

func TestReconcileRefusesWhenAgentHasTwoWirings(t *testing.T) {
	now := time.Now().UTC()
	edges := []Edge{
		{NHI: "fp:aaaa", Agent: "coder_agent", Use: UseDirect,
			Path: "coder_agent > mcp:github/issue_write", Calls: 1, FirstSeen: now, LastSeen: now},
	}
	wiring := wiringWith(
		scan.Wiring{Agent: "coder_agent", Server: "github", EnvVar: "GITHUB_PAT_CODER"},
		scan.Wiring{Agent: "coder_agent", Server: "github", EnvVar: "GITHUB_PAT_BACKUP"},
	)
	_, bound := reconcile(edges, wiring)
	if len(bound) != 0 {
		t.Errorf("bindings = %+v, want none when two wirings could explain one fingerprint", bound)
	}
}

func TestReconcileLeavesUnobservedReferencesAlone(t *testing.T) {
	now := time.Now().UTC()
	edges := []Edge{
		{NHI: "env:GITHUB_PERSONAL_ACCESS_TOKEN", Agent: "codex", Use: UseImplicit,
			Path: "codex > mcp:github/get_me", Calls: 1, FirstSeen: now, LastSeen: now},
	}
	wiring := wiringWith(scan.Wiring{Agent: "codex", Server: "github", EnvVar: "GITHUB_PERSONAL_ACCESS_TOKEN"})
	got, bound := reconcile(edges, wiring)
	if len(bound) != 0 {
		t.Errorf("bindings = %+v, want none without an observed fingerprint", bound)
	}
	if got[0].NHI != "env:GITHUB_PERSONAL_ACCESS_TOKEN" || got[0].Reconciled {
		t.Errorf("edge = %+v, want the env reference preserved untouched", got[0])
	}
}

func TestServerFromPath(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "delegated chain", path: "root_agent > coder_agent > mcp:github/issue_write", want: "github"},
		{name: "single hop", path: "codex > mcp:github/get_me", want: "github"},
		{name: "unqualified target", path: "coder_agent > mcp:issue_write", want: ""},
		{name: "agent target", path: "root_agent > agent:coder_agent", want: ""},
		{name: "empty", path: "", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := serverFromPath(tt.path); got != tt.want {
				t.Errorf("serverFromPath(%q) = %q, want %q", tt.path, got, tt.want)
			}
		})
	}
}
