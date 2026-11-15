package trace

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/mharshil1234/nhi-probe/internal/adapter"
	adkadapter "github.com/mharshil1234/nhi-probe/internal/adapter/adk"
	codexadapter "github.com/mharshil1234/nhi-probe/internal/adapter/codex"
	"github.com/mharshil1234/nhi-probe/internal/event"
	"github.com/mharshil1234/nhi-probe/internal/scan"
	adkscan "github.com/mharshil1234/nhi-probe/internal/scan/adk"
	codexscan "github.com/mharshil1234/nhi-probe/internal/scan/codex"
)

const (
	codexFixture = "../adapter/testdata/codex_session.jsonl"
	adkFixture   = "../adapter/testdata/adk_trace.json"
	codexConfig  = "../scan/testdata/codex_config.toml"
	adkSource    = "../scan/testdata/adk_coder_agent.py"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func labWiring(t *testing.T) *scan.Result {
	t.Helper()
	result := &scan.Result{}
	add := func(w scan.Wiring) error {
		result.Add(w)
		return nil
	}
	if err := codexscan.New().Parse(context.Background(), codexConfig, add); err != nil {
		t.Fatalf("parse codex config: %v", err)
	}
	if err := adkscan.New().Parse(context.Background(), adkSource, add); err != nil {
		t.Fatalf("parse adk source: %v", err)
	}
	result.Sort()
	return result
}

func labSources() []adapter.Source {
	return []adapter.Source{
		codexadapter.New(codexFixture),
		adkadapter.New(adkFixture),
	}
}

func runGraph(t *testing.T, workers int) Graph {
	t.Helper()
	graph, err := New(Config{Workers: workers}, labWiring(t), labSources()...).Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	return graph
}

func TestGraphFromRealLabData(t *testing.T) {
	graph := runGraph(t, DefaultWorkers)
	if graph.Partial {
		t.Error("graph is partial, want complete")
	}
	if graph.Sessions != 2 {
		t.Errorf("sessions = %d, want 2 (one Codex, one ADK)", graph.Sessions)
	}
	if len(graph.Edges) != 4 {
		t.Fatalf("edges = %d, want 4: two codex calls, one coder_agent call, one delegated to root_agent", len(graph.Edges))
	}
	if graph.Events != 6 {
		t.Errorf("events = %d, want 6", graph.Events)
	}
}

func TestCodexUseIsImplicit(t *testing.T) {
	seen := 0
	for _, e := range runGraph(t, DefaultWorkers).Edges {
		if e.Agent != "codex" {
			continue
		}
		seen++
		if e.Use != UseImplicit {
			t.Errorf("codex edge use = %q, want implicit because the session log never holds the token", e.Use)
		}
		if e.NHI != "env:GITHUB_PERSONAL_ACCESS_TOKEN" {
			t.Errorf("codex NHI = %q, want env:GITHUB_PERSONAL_ACCESS_TOKEN", e.NHI)
		}
	}
	if seen != 2 {
		t.Errorf("codex edges = %d, want 2 (get_me and issue_write)", seen)
	}
}

func TestDelegatedUseReachesSupervisor(t *testing.T) {
	var found bool
	for _, e := range runGraph(t, DefaultWorkers).Edges {
		if e.Agent == "root_agent" && e.Use == UseDelegated {
			found = true
			if e.NHI != "env:GITHUB_PAT_CODER" {
				t.Errorf("delegated NHI = %q, want env:GITHUB_PAT_CODER", e.NHI)
			}
			if !e.Inferred {
				t.Error("delegated edge should be marked inferred; ADK hides the transfer target")
			}
		}
	}
	if !found {
		t.Error("no delegated edge for root_agent, which holds no credential of its own")
	}
}

func TestDelegationPathIsFullChain(t *testing.T) {
	want := "root_agent > coder_agent > mcp:github/issue_write"
	var paths []string
	for _, e := range runGraph(t, DefaultWorkers).Edges {
		paths = append(paths, e.Path)
		if e.Path == want {
			return
		}
	}
	t.Errorf("no edge with path %q; got %v", want, paths)
}

func TestTargetIsQualifiedFromWiring(t *testing.T) {
	seen := 0
	for _, e := range runGraph(t, DefaultWorkers).Edges {
		if e.Agent != "coder_agent" {
			continue
		}
		seen++
		if !strings.Contains(e.Path, "mcp:github/issue_write") {
			t.Errorf("coder_agent path = %q, want the server resolved from scan wiring", e.Path)
		}
	}
	if seen != 1 {
		t.Errorf("coder_agent edges = %d, want 1", seen)
	}
}

func TestOutputIdenticalForAnyWorkerCount(t *testing.T) {
	reference := runGraph(t, 1)
	for _, workers := range []int{2, 4, 8, 16, 32} {
		got := runGraph(t, workers)
		if !reflect.DeepEqual(reference.Edges, got.Edges) {
			t.Errorf("edges differ at %d workers:\n 1: %+v\n%2d: %+v", workers, reference.Edges, workers, got.Edges)
		}
		if !reflect.DeepEqual(reference.Risks, got.Risks) {
			t.Errorf("risks differ at %d workers", workers)
		}
		if reference.Sessions != got.Sessions || reference.Events != got.Events {
			t.Errorf("counts differ at %d workers: %d/%d vs %d/%d", workers,
				reference.Sessions, reference.Events, got.Sessions, got.Events)
		}
	}
}

func TestRisksFromRealLabData(t *testing.T) {
	graph := runGraph(t, DefaultWorkers)
	kinds := make(map[RiskKind]bool)
	for _, r := range graph.Risks {
		kinds[r.Kind] = true
	}
	if !kinds[RiskTokenPassthrough] {
		t.Error("expected token_passthrough: root_agent reaches GITHUB_PAT_CODER without being wired to it")
	}
	for _, r := range graph.Risks {
		if r.Severity == "" || r.Detail == "" {
			t.Errorf("risk %+v missing severity or detail", r)
		}
	}
}

func TestCancelledRunReturnsValidPartialOutput(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	graph, err := New(Config{Workers: 4}, labWiring(t), labSources()...).Run(ctx)
	if err != nil {
		t.Fatalf("Run() error = %v, want nil with partial output", err)
	}
	if !graph.Partial {
		t.Error("graph.Partial = false, want true after cancellation")
	}
	if graph.Edges == nil && graph.Risks == nil && graph.Sessions != 0 {
		t.Error("partial graph is not internally consistent")
	}
}

type slowStopSource struct {
	started chan struct{}
	stopped chan struct{}
}

func (s slowStopSource) Name() string { return "slow-stop" }

func (s slowStopSource) Events(ctx context.Context, emit func(event.Event) error) error {
	defer close(s.stopped)
	close(s.started)
	for i := 0; ; i++ {
		e := event.Event{Session: fmt.Sprintf("s-%d", i%64), Agent: "codex", Kind: adapter.KindToolCall, Target: "mcp:github/get_me"}
		if err := emit(e); err != nil {
			time.Sleep(20 * time.Millisecond)
			return err
		}
	}
}

func TestCancelledRunWaitsForEverySource(t *testing.T) {
	src := slowStopSource{started: make(chan struct{}), stopped: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-src.started
		time.Sleep(2 * time.Millisecond)
		cancel()
	}()

	graph, err := New(Config{Workers: 2}, labWiring(t), src).Run(ctx)
	if err != nil {
		t.Fatalf("Run() error = %v, want nil with partial output", err)
	}
	if !graph.Partial {
		t.Error("graph.Partial = false, want true after cancellation")
	}
	select {
	case <-src.stopped:
	default:
		t.Fatal("Run() returned while a source goroutine was still running")
	}
}

func TestRunReportsSourceError(t *testing.T) {
	_, err := New(Config{Workers: 2}, labWiring(t), codexadapter.New("../adapter/testdata/missing.jsonl")).Run(context.Background())
	if err == nil {
		t.Fatal("Run() error = nil, want source error")
	}
}

func TestRunPropagatesSourceErrorKind(t *testing.T) {
	src := failingSource{err: errors.New("boom")}
	_, err := New(Config{Workers: 2}, labWiring(t), src).Run(context.Background())
	if !errors.Is(err, src.err) {
		t.Fatalf("Run() error = %v, want wrapped source error", err)
	}
}

func TestEmptyRunIsValid(t *testing.T) {
	graph, err := New(Config{Workers: 3}, nil).Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(graph.Edges) != 0 || graph.Sessions != 0 || graph.Partial {
		t.Errorf("empty run produced %+v", graph)
	}
}

func TestShardForIsStable(t *testing.T) {
	for _, workers := range []int{1, 4, 16} {
		first := shardFor("session-abc", workers)
		for i := 0; i < 100; i++ {
			if got := shardFor("session-abc", workers); got != first {
				t.Fatalf("shardFor unstable at %d workers: %d then %d", workers, first, got)
			}
		}
		if first < 0 || first >= workers {
			t.Errorf("shardFor out of range: %d for %d workers", first, workers)
		}
	}
}

func TestMergeIsCommutative(t *testing.T) {
	early := time.Date(2026, time.November, 12, 10, 0, 0, 0, time.UTC)
	late := early.Add(time.Hour)
	a := Edge{NHI: "env:A", Agent: "x", Calls: 2, FirstSeen: early, LastSeen: early}
	b := Edge{NHI: "env:A", Agent: "x", Calls: 3, FirstSeen: late, LastSeen: late}

	forward := merge(a, b)
	backward := merge(b, a)
	if forward.Calls != backward.Calls || forward.Calls != 5 {
		t.Errorf("calls = %d and %d, want 5 both ways", forward.Calls, backward.Calls)
	}
	if !forward.FirstSeen.Equal(early) || !backward.FirstSeen.Equal(early) {
		t.Errorf("first seen = %s and %s, want %s", forward.FirstSeen, backward.FirstSeen, early)
	}
	if !forward.LastSeen.Equal(late) || !backward.LastSeen.Equal(late) {
		t.Errorf("last seen = %s and %s, want %s", forward.LastSeen, backward.LastSeen, late)
	}
}

type failingSource struct {
	err error
}

func (failingSource) Name() string { return "failing" }

func (f failingSource) Events(context.Context, func(event.Event) error) error {
	return f.err
}

func TestIdentifyPicksTheCredentialForTheServerInThePath(t *testing.T) {
	wiring := labWiring(t)
	tests := []struct {
		name   string
		target string
		want   string
	}{
		{name: "github", target: "mcp:github/get_me", want: "env:GITHUB_PERSONAL_ACCESS_TOKEN"},
		{name: "notion", target: "mcp:notion/search", want: "env:NOTION_TOKEN"},
		{name: "slack", target: "mcp:slack/post_message", want: "env:SLACK_BOT_TOKEN"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, use := identify("codex", tt.target, "", wiring)
			if got != tt.want {
				t.Errorf("identify(codex, %q) = %q, want %q", tt.target, got, tt.want)
			}
			if use != UseImplicit {
				t.Errorf("use = %q, want implicit", use)
			}
		})
	}
}

func TestIdentifyRefusesServersScanDoesNotKnow(t *testing.T) {
	got, _ := identify("codex", "mcp:linear/create_issue", "", labWiring(t))
	if got != "" {
		t.Errorf("identify(codex, mcp:linear/create_issue) = %q, want empty rather than another server's credential", got)
	}
}

func TestIdentifyPrefersTheObservedFingerprint(t *testing.T) {
	got, use := identify("codex", "mcp:github/get_me", "291c139d9921", labWiring(t))
	if got != "fp:291c139d9921" {
		t.Errorf("identify() = %q, want fp:291c139d9921", got)
	}
	if use != UseDirect {
		t.Errorf("use = %q, want direct", use)
	}
}

type staticSource struct {
	name   string
	events []event.Event
}

func (s staticSource) Name() string { return s.name }

func (s staticSource) Events(ctx context.Context, emit func(event.Event) error) error {
	for _, e := range s.events {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := emit(e); err != nil {
			return err
		}
	}
	return nil
}

func chainSource() staticSource {
	at := func(sec int) time.Time {
		return time.Date(2026, 1, 1, 0, 0, sec, 0, time.UTC)
	}
	const session = "chain-session"
	return staticSource{
		name: "static",
		events: []event.Event{
			{TS: at(1), Source: "static-inferred", Session: session, Span: "d1",
				Agent: "agent_a", Kind: adapter.KindDelegation, Target: "agent:agent_b"},
			{TS: at(2), Source: "static-inferred", Session: session, Span: "d2",
				Agent: "agent_b", Kind: adapter.KindDelegation, Target: "agent:agent_c"},
			{TS: at(3), Source: "static", Session: session, Span: "c1",
				Agent: "agent_c", Kind: adapter.KindToolCall, Target: "mcp:issue_write"},
		},
	}
}

func runChainGraph(t *testing.T, workers int) Graph {
	t.Helper()
	wiring := wiringWith(scan.Wiring{Agent: "agent_c", Server: "github", EnvVar: "CHAIN_TOKEN"})
	graph, err := New(Config{Workers: workers}, wiring, chainSource()).Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	return graph
}

func TestFullChainSurvivesEveryDelegationHop(t *testing.T) {
	const want = "agent_a > agent_b > agent_c > mcp:github/issue_write"

	edges := runChainGraph(t, DefaultWorkers).Edges
	if len(edges) != 3 {
		t.Fatalf("edges = %d, want 3: the caller plus one per delegating agent", len(edges))
	}

	uses := make(map[string]Use, len(edges))
	for _, e := range edges {
		if e.Path != want {
			t.Errorf("%s path = %q, want the whole chain %q", e.Agent, e.Path, want)
		}
		if e.NHI != "env:CHAIN_TOKEN" {
			t.Errorf("%s NHI = %q, want env:CHAIN_TOKEN", e.Agent, e.NHI)
		}
		uses[e.Agent] = e.Use
	}

	for agent, want := range map[string]Use{
		"agent_c": UseImplicit,
		"agent_b": UseDelegated,
		"agent_a": UseDelegated,
	} {
		if got, ok := uses[agent]; !ok {
			t.Errorf("no edge for %s", agent)
		} else if got != want {
			t.Errorf("%s use = %q, want %q", agent, got, want)
		}
	}
}

func TestPassthroughRiskNamesEveryIntermediateAgent(t *testing.T) {
	for _, r := range runChainGraph(t, DefaultWorkers).Risks {
		if r.Kind != RiskTokenPassthrough {
			continue
		}
		if r.Severity != SeverityHigh {
			t.Errorf("passthrough severity = %q, want high", r.Severity)
		}
		if !reflect.DeepEqual(r.Agents, []string{"agent_a", "agent_b"}) {
			t.Errorf("passthrough agents = %v, want both intermediates [agent_a agent_b]", r.Agents)
		}
		return
	}
	t.Error("no token_passthrough risk; two agents relayed a credential they do not hold")
}

func TestChainGraphIsIndependentOfWorkerCount(t *testing.T) {
	baseline := runChainGraph(t, 1)
	for _, workers := range []int{2, 4, 8, 16} {
		if got := runChainGraph(t, workers); !reflect.DeepEqual(got, baseline) {
			t.Errorf("graph at %d workers differs from 1 worker", workers)
		}
	}
}

func TestEveryCredentialOnACallBecomesADirectEdge(t *testing.T) {
	ts := time.Date(2026, time.November, 14, 12, 0, 0, 0, time.UTC)
	src := staticSource{name: "proxy", events: []event.Event{{
		TS: ts, Source: "proxy", Session: "p-1", Span: "1", Agent: "codex",
		Kind: adapter.KindToolCall, Target: "mcp:github/issue_write",
		NHI: "aaaaaaaaaaaa", NHIs: []string{"aaaaaaaaaaaa", "bbbbbbbbbbbb"},
	}}}
	graph, err := New(Config{Workers: 2}, nil, src).Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	var got []string
	for _, e := range graph.Edges {
		if e.Use != UseDirect || e.Calls != 1 {
			t.Errorf("edge %+v, want one direct call", e)
		}
		got = append(got, e.NHI)
	}
	want := []string{"fp:aaaaaaaaaaaa", "fp:bbbbbbbbbbbb"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("edge NHIs = %v, want %v", got, want)
	}
}

func labEvents(t *testing.T) []event.Event {
	t.Helper()
	var out []event.Event
	for _, src := range labSources() {
		if err := src.Events(context.Background(), func(e event.Event) error {
			out = append(out, e)
			return nil
		}); err != nil {
			t.Fatalf("read %s: %v", src.Name(), err)
		}
	}
	return out
}

func TestOutputIdenticalForAnyArrivalOrder(t *testing.T) {
	events := labEvents(t)
	reference, err := New(Config{Workers: 1}, labWiring(t), staticSource{name: "lab", events: events}).Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if len(reference.Edges) == 0 {
		t.Fatal("reference graph has no edges")
	}

	orders := map[string][]event.Event{"reversed": reversed(events)}
	random := rand.New(rand.NewSource(1))
	for i := 0; i < 50; i++ {
		shuffled := append([]event.Event(nil), events...)
		random.Shuffle(len(shuffled), func(a, b int) { shuffled[a], shuffled[b] = shuffled[b], shuffled[a] })
		orders[fmt.Sprintf("shuffle-%02d", i)] = shuffled
	}

	for name, order := range orders {
		for _, workers := range []int{1, 4} {
			got, err := New(Config{Workers: workers, Buffer: 1}, labWiring(t), staticSource{name: "lab", events: order}).Run(context.Background())
			if err != nil {
				t.Fatalf("%s at %d workers: Run() error = %v", name, workers, err)
			}
			if !reflect.DeepEqual(reference.Edges, got.Edges) || !reflect.DeepEqual(reference.Risks, got.Risks) {
				t.Fatalf("%s at %d workers: graph differs from in-order run\nwant %+v\n got %+v", name, workers, reference.Edges, got.Edges)
			}
		}
	}
}

func TestDelegationArrivingAfterTheCallStillBuildsTheChain(t *testing.T) {
	events := labEvents(t)
	var calls, rest []event.Event
	for _, e := range events {
		if e.Kind == adapter.KindToolCall {
			calls = append(calls, e)
			continue
		}
		rest = append(rest, e)
	}
	late := append(calls, rest...)

	graph, err := New(Config{Workers: 2}, labWiring(t), staticSource{name: "lab", events: late}).Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	for _, e := range graph.Edges {
		if e.Agent == "root_agent" && e.Use == UseDelegated && e.Path == "root_agent > coder_agent > mcp:github/issue_write" {
			return
		}
	}
	t.Fatalf("no delegated root_agent chain when delegation arrived after the call: %+v", graph.Edges)
}

func reversed(in []event.Event) []event.Event {
	out := make([]event.Event, len(in))
	for i, e := range in {
		out[len(in)-1-i] = e
	}
	return out
}
