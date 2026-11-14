package scan

import (
	"reflect"
	"testing"
)

func TestSortIsStableAcrossInsertionOrder(t *testing.T) {
	forward := &Result{}
	forward.Add(Wiring{Agent: "codex", Server: "github", EnvVar: "A"})
	forward.Add(Wiring{Agent: "coder_agent", Server: "github", EnvVar: "B"})
	forward.Sort()

	reverse := &Result{}
	reverse.Add(Wiring{Agent: "coder_agent", Server: "github", EnvVar: "B"})
	reverse.Add(Wiring{Agent: "codex", Server: "github", EnvVar: "A"})
	reverse.Sort()

	if !reflect.DeepEqual(forward.Wirings, reverse.Wirings) {
		t.Errorf("Sort() depends on insertion order:\n%+v\n%+v", forward.Wirings, reverse.Wirings)
	}
}

func TestFingerprintsDeduplicateAndSort(t *testing.T) {
	r := &Result{}
	r.Add(Wiring{Agent: "a", Fingerprint: "ffff"})
	r.Add(Wiring{Agent: "b", Fingerprint: "aaaa"})
	r.Add(Wiring{Agent: "c", Fingerprint: "ffff"})
	r.Add(Wiring{Agent: "d"})

	want := []string{"aaaa", "ffff"}
	if got := r.Fingerprints(); !reflect.DeepEqual(got, want) {
		t.Errorf("Fingerprints() = %v, want %v", got, want)
	}
}

func TestServerForMatchesToolFilter(t *testing.T) {
	r := &Result{}
	r.Add(Wiring{Agent: "coder_agent", Server: "github", Tools: []string{"get_me", "issue_write"}})
	r.Add(Wiring{Agent: "codex", Server: "github"})

	tests := []struct {
		name      string
		agent     string
		tool      string
		want      string
		wantFound bool
	}{
		{name: "tool in filter", agent: "coder_agent", tool: "issue_write", want: "github", wantFound: true},
		{name: "tool outside filter", agent: "coder_agent", tool: "delete_repo", wantFound: false},
		{name: "no filter matches any tool", agent: "codex", tool: "anything", want: "github", wantFound: true},
		{name: "unknown agent", agent: "ghost", tool: "get_me", wantFound: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, found := r.ServerFor(tt.agent, tt.tool)
			if found != tt.wantFound || got != tt.want {
				t.Errorf("ServerFor(%q, %q) = (%q, %v), want (%q, %v)", tt.agent, tt.tool, got, found, tt.want, tt.wantFound)
			}
		})
	}
}

func TestServerForRefusesWhenSeveralServersCouldMatch(t *testing.T) {
	result := &Result{}
	result.Add(Wiring{Agent: "codex", Server: "github"})
	result.Add(Wiring{Agent: "codex", Server: "notion"})
	result.Sort()
	if server, ok := result.ServerFor("codex", "search"); ok {
		t.Errorf("ServerFor() = %q, true; want empty, false because the tool names no server", server)
	}
}

func TestServerForUsesTheOnlyUnfilteredServer(t *testing.T) {
	result := &Result{}
	result.Add(Wiring{Agent: "codex", Server: "github"})
	if server, ok := result.ServerFor("codex", "get_me"); !ok || server != "github" {
		t.Errorf("ServerFor() = %q, %v; want github, true", server, ok)
	}
}

func TestServerForPrefersAnExactToolMatch(t *testing.T) {
	result := &Result{}
	result.Add(Wiring{Agent: "codex", Server: "github"})
	result.Add(Wiring{Agent: "codex", Server: "notion", Tools: []string{"search"}})
	result.Sort()
	if server, ok := result.ServerFor("codex", "search"); !ok || server != "notion" {
		t.Errorf("ServerFor() = %q, %v; want notion, true", server, ok)
	}
}
