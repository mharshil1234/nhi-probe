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

Config parsing stops at the *name* of the environment variable holding a credential. It
never reads the environment and never resolves a value, so running it cannot leak a
secret that was correctly stored.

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
delegation, a reconciled identity, and one risk.

```
NHI                                     AGENT        USE        CALLS  INFERRED  PATH
env:GITHUB_PERSONAL_ACCESS_TOKEN        codex        implicit   1      false     codex > mcp:github/get_me
env:GITHUB_PERSONAL_ACCESS_TOKEN        codex        implicit   1      false     codex > mcp:github/issue_write
fp:291c139d9921                         coder_agent  direct     1      false     coder_agent > mcp:github/issue_write
fp:291c139d9921 (env:GITHUB_PAT_CODER)  coder_agent  implicit   1      true      root_agent > coder_agent > mcp:github/issue_write
fp:291c139d9921 (env:GITHUB_PAT_CODER)  root_agent   delegated  1      true      root_agent > coder_agent > mcp:github/issue_write

RISK               SEVERITY  NHI              AGENTS      DETAIL
token_passthrough  high      fp:291c139d9921  root_agent  credential reached through 1 delegating agent(s) that are not wired to it
```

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

## Safety

Never prints a full secret: SHA-256 fingerprint plus first and last four characters only.
Never reads a credential's value from the environment unless explicitly asked with
`-include-env`, and even then records only a fingerprint. Never calls a provider's verify
endpoint — those are recorded in DOSSIER.md so an operator can check a finding
deliberately, because a scanner that auto-verifies is an oracle confirming stolen
credentials are live.
