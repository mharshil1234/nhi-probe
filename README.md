# nhi-probe

Maps which agent used which credential, through which tool call or agent-to-agent hop.

Agent systems hold non-human identities — API keys, OAuth tokens, IAM roles — and spend
them through tool calls. The configuration tells you which agent is *wired* to a
credential; it does not tell you which agent *used* one, and when an agent delegates to
another agent the relationship disappears from every single source. `nhi-probe` joins
three sources to answer the question, and marks which parts of its answer are inferred.

```
AGENT        USE        CALLS  PATH
codex        implicit   1      codex > mcp:github/get_me
coder_agent  direct     1      coder_agent > mcp:github/issue_write
root_agent   delegated  1      root_agent > coder_agent > mcp:github/issue_write
```

## Build

Go 1.22 or later. No dependencies beyond a TOML parser and goleak.

```bash
go build ./cmd/nhi-probe
go test ./... -race
```

## The three commands

### scan — what is wired, and what is lying in plaintext

Parses real agent configs for credential wiring, and optionally walks directory trees for
plaintext secrets, deduplicating by fingerprint.

```bash
nhi-probe scan -codex-config captures/codex_config.toml \
               -adk-source captures/adk_coder_agent.py

nhi-probe scan -root ~/src,/usr/share -workers 16
```

Where a config takes the indirection — `bearer_token_env_var`, or an `env_vars`
passthrough list — parsing stops at the *name* of the variable. `scan` never reads the
process environment, so running it cannot leak a secret that was correctly stored.

Where a config holds the value instead, as a stdio server's inline `env` table does,
`scan` reports `value_fingerprinted` and emits a fingerprint plus a first-4/last-4 mask —
because at that point the secret is already sitting in a plaintext file, and saying so is
the finding.

### proxy — what is actually on the wire

A transparent MCP proxy over stdio and Streamable HTTP, emitting one event per
`tools/call`. Forwarding is byte-exact: the proxy parses a *copy* of each frame, so a
malformed or unknown message passes through untouched.

```bash
# Streamable HTTP
nhi-probe proxy -mode http -upstream https://api.githubcopilot.com/mcp/ \
                -listen 127.0.0.1:8808 -client coder_agent -server github \
                -events proxy_events.jsonl

# stdio
nhi-probe proxy -mode stdio -command "npx -y @modelcontextprotocol/server-filesystem ." \
                -client codex -server filesystem -events proxy_events.jsonl
```

This is the only source that sees the credential itself. It records a SHA-256 fingerprint
plus a first-4/last-4 mask, taken from the `Authorization` header, then the call
arguments, then the environment, in that precedence.

### trace — the consumption graph

Ingests proxy events plus a cloud source (Google Cloud Trace from ADK) and a local source
(Codex CLI session logs), normalizes them to one event shape, and emits one edge per
`(NHI, agent, path)` with call count, first seen and last seen.

```bash
nhi-probe trace -proxy-events captures/proxy_events.jsonl \
                -adk-trace captures/adk_trace.json \
                -codex-session captures/codex_session.jsonl \
                -codex-config captures/codex_config.toml \
                -adk-source captures/adk_coder_agent.py
```

Three kinds of use are distinguished:

- **direct** — the credential was observed on the wire for this agent's call
- **implicit** — the call was observed but the credential was not; the identity comes from
  joining the call to a config wiring on the agent name
- **delegated** — this agent did not make the call, but caused it by delegating to the
  agent that did

## Reproduce the committed results

`captures/` holds redacted real lab data; `results/` holds the output of these two
commands over it.

```bash
nhi-probe scan  -codex-config captures/codex_config.toml \
                -adk-source captures/adk_coder_agent.py
nhi-probe trace -codex-session captures/codex_session.jsonl \
                -adk-trace captures/adk_trace.json \
                -proxy-events captures/proxy_events.jsonl \
                -codex-config captures/codex_config.toml \
                -adk-source captures/adk_coder_agent.py
```

The trace output is the whole thesis in five rows: all three use kinds, an inferred
delegation, a reconciled identity, and three risks.

```
NHI                                     AGENT        USE        CALLS  INFERRED  FIRST SEEN  PATH
env:GITHUB_PERSONAL_ACCESS_TOKEN        codex        implicit   1      false     15:05:27    codex > mcp:github/get_me
env:GITHUB_PERSONAL_ACCESS_TOKEN        codex        implicit   1      false     15:05:34    codex > mcp:github/issue_write
fp:291c139d9921                         coder_agent  direct     1      false     18:50:09    coder_agent > mcp:github/issue_write
fp:291c139d9921 (env:GITHUB_PAT_CODER)  coder_agent  implicit   1      true      15:23:57    root_agent > coder_agent > mcp:github/issue_write
fp:291c139d9921 (env:GITHUB_PAT_CODER)  root_agent   delegated  1      true      15:23:57    root_agent > coder_agent > mcp:github/issue_write

RISK               SEVERITY  NHI                  AGENTS      DETAIL
token_passthrough  high      fp:291c139d9921      root_agent  credential reached through 1 delegating agent(s) that are not wired to it
unused_nhi         low       env:NOTION_TOKEN     codex       wired to codex but never observed in use
unused_nhi         low       env:SLACK_BOT_TOKEN  codex       wired to codex but never observed in use
```

`LAST SEEN` is in the table too, elided above for width; `-json` carries every field.

## Two decisions worth explaining

### Credential identity is reconciled, not assumed

The proxy reports a credential as `fp:291c139d9921` — a fingerprint of what was on the
wire. The config reports it as `env:GITHUB_PAT_CODER` — the name of a variable. These are
the same identity seen from two directions, but proving it requires evidence.

`trace` binds them only when exactly one observed fingerprint and exactly one config
wiring exist for an `(agent, server)` pair. Given two of either, it refuses and leaves
both identities standing, because a wrong binding is worse than an unresolved one. A bound
edge is marked `reconciled` and keeps the old reference as an alias, so the output never
hides which identity was observed and which was inferred.

### Delegation from ADK is inferred, and says so

ADK's `transfer_to_agent` span records that a transfer happened but **not who it went
to**. So delegation is reconstructed: for each later `invoke_agent`, find the earlier
`invoke_agent` with a `transfer_to_agent` child that ended before this one started. Those
edges carry `inferred: true` and the source `adk-trace-inferred`, because a timing
heuristic is not a recorded fact — with concurrent sibling agents it would be ambiguous.

## Concurrency

- Bounded channels at every stage with select-based backpressure
- Workers configurable per stage: `-workers` for shard workers, `-decoders` for the decode
  pool, `-workers` for the scan walk
- Sharded by session with FNV-1a, no global lock
- Out-of-order events handled by aggregating on arrival and resolving at merge; every
  aggregation is commutative, which is what makes merge order free
- `context.Context` throughout; Ctrl-C stops within 2 seconds and writes valid partial
  output, marked `partial: true`
- No goroutine leaks, verified by goleak in `internal/trace`, `internal/proxy`,
  `internal/scan` and `internal/adapter/proxylog`
- `go test ./... -race` passes
- **Output is byte-identical at any worker count**, verified at 1/2/4/8/16 on 10.3 GiB of
  files and on 10,000,000 events

Peak memory stays far under the 512 MB bar: 63 MiB scanning 10.3 GiB, 61 MiB tracing 10M
events. See SCALING.md.

## Documents

- **DOSSIER.md** — where credentials live across five agents, how they reach a call, what
  each log proves and misses, signatures for eleven providers, and nine risks with two
  reproduced in the lab
- **SCALING.md** — throughput at 1/2/4/8/16 workers, peak memory, proxy latency, CPU and
  heap profiles of the largest runs, and five bottlenecks found from profiles — four fixed
  with before-and-after numbers
- **captures/** — redacted real lab data
- **results/** — scan and trace output over those captures

## Repository layout

```
cmd/nhi-probe        CLI: scan, proxy, trace
internal/event       the one normalized event shape
internal/redact      fingerprinting and masking
internal/detect      provider signatures
internal/scan        config parsers and the filesystem walker
internal/proxy       stdio and Streamable HTTP MCP proxy
internal/adapter     source adapters: codex, adk, proxylog
internal/trace       pipeline, consumption graph, reconciliation, risks
tools/               replay, loadtest and a concurrent MCP stub for scale runs
```

## Adding a platform

A new source implements two methods:

```go
type Source interface {
	Name() string
	Events(ctx context.Context, emit func(event.Event) error) error
}
```

Map that platform's records onto `event.Event` — timestamp, session, span, parent span,
agent, kind, target, and the credential fingerprint if the source can see one — and pass
it to `trace.New`. Everything downstream (sharding, aggregation, reconciliation, risks)
is source-agnostic.

## AI tools

Claude Code (Claude Opus) was used throughout, as the assignment permits. What it was
used for, specifically:

**Implementation.** Most of the Go in this repository was written in a pair-programming
loop — I set the behaviour and constraints, reviewed every diff, and ran the tests. That
covers the three commands, the source adapters, the trace pipeline and the test suites.

**Performance work.** Four bottlenecks, each found from a profile or a measurement rather
than guessed, and each verified by re-running with proven-unchanged output:

- the detectors compiled their regexes per line, and the Google service-account detector
  unmarshalled JSON per line — hoisting the patterns and adding a two-`strings.Contains`
  prescreen took the same corpus from 5m08s to 7.98s
- the patterns matched inside longer words, a 50% false-positive rate on real data. The
  obvious fix, a leading `\b`, corrected precision but cost **4× throughput** by defeating
  Go's literal-prefix scan; moving the boundary check into Go with `FindAllStringIndex`
  kept both
- each session retained every event it had seen, so 10M events needed 2,115 MiB against a
  512 MB bar. Aggregating into `map[callKey]*callCount` on arrival brought it to 49 MiB
  and made it faster
- the proxy fell back to `http.DefaultClient`, whose `MaxIdleConnsPerHost` is 2, and wrote
  one syscall per event — a tuned transport plus a 1 MiB buffered sink was 2.1×

**Documents.** DOSSIER.md, SCALING.md, this README and `docs/DEMO_RUNBOOK.md` were drafted
with Claude Code from my lab notes and from measurements I ran myself.

**Not delegated.** The lab — the Vertex AI project, the ADK agents, the Codex install, and
every credential — is mine. Every number in SCALING.md came from runs on this machine, not
from an estimate. The design calls are mine and I can defend them: sharding on session so
no lock is needed, aggregating rather than retaining, labelling inferred delegation
instead of asserting it, and stopping `scan` at the environment variable's name.

**One thing worth disclosing.** The buffered event sink above introduced a regression —
events only reached disk at shutdown, so `tail -f` on the capture showed nothing. No test
caught it; I found it rehearsing the demo, and fixed it with a 250ms ticker flush. The
test suite still does not cover "a human watching a file in real time", which is the kind
of gap a green build hides.

## Safety

Never prints a full secret: SHA-256 fingerprint plus first and last four characters only.
Never reads a credential's value from the environment unless explicitly asked with
`-include-env`, and even then records only a fingerprint. Never calls a provider's verify
endpoint — those are recorded in DOSSIER.md so an operator can check a finding
deliberately, because a scanner that auto-verifies is an oracle confirming stolen
credentials are live.
