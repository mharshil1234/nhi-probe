# nhi-probe

Maps which agent used which credential, through which tool call or agent-to-agent hop.

Agent systems hold non-human identities — API keys, OAuth tokens, IAM roles — and spend
them through tool calls. The configuration tells you which agent is *wired* to a
credential; it does not tell you which agent *used* one, and when an agent delegates to
another agent the relationship disappears from every single source. `nhi-probe` joins
three sources to answer the question, and marks which parts of its answer are inferred.

```
AGENT        USE        CALLS  PATH
codex        direct     2      codex > mcp:slack/slack_post_message
coder_agent  direct     2      coder_agent > mcp:github/list_issues
codex        implicit   1      codex > mcp:github/issue_write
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

This is the only source that sees the credential itself. It fingerprints every distinct
credential on the call: in the `Authorization`, `Proxy-Authorization` and `X-Api-Key`
headers, in any other header the detectors recognise, in the call arguments, and (with
`-include-env`) in the environment. The first one found, in that order, is the event's
`nhi`. All of them are in `nhis`, and each becomes its own direct edge in `trace`. An
event records SHA-256 fingerprints only, never a value. Over HTTP, an event takes its
session from `-session` or, failing that, from the client's `Mcp-Session-Id`.

### trace — the consumption graph

Ingests proxy events plus a cloud source (Google Cloud Trace from ADK) and a local source
(Codex CLI session logs), normalizes them to one event shape, and emits one edge per
`(NHI, agent, path)` with call count, first seen and last seen.

```bash
nhi-probe trace -proxy-events captures/proxy_codex_slack.jsonl,captures/proxy_adk.jsonl \
                -adk-trace captures/adk_trace.json \
                -codex-session captures/codex_session.jsonl \
                -codex-config captures/codex_config.toml \
                -adk-source captures/adk_coder_agent.py
```

Three kinds of use are distinguished:

- **direct** — the credential was observed on the wire for this agent's call
- **implicit** — the call was observed but the credential was not; the identity comes from
  joining the call to the config wiring for that agent *and* that MCP server
- **delegated** — this agent did not make the call, but caused it by delegating to the
  agent that did

## Reproduce the committed results

`captures/` holds redacted real lab data from three days:

| capture | source | recorded (UTC) |
|---|---|---|
| `codex_session.jsonl` | Codex CLI session log (local source) | 2026-11-12 15:05 |
| `adk_trace.json` | Google Cloud Trace export of the ADK run (cloud source) | 2026-11-14 15:22–15:24 |
| `proxy_adk.jsonl` | proxy in front of GitHub MCP, client `coder_agent` | 2026-11-15 07:10–07:21 |
| `proxy_codex_{github,notion,slack}.jsonl` | proxy in front of each Codex MCP server | 2026-11-15 07:57–08:06 |
| `codex_config.toml`, `adk_coder_agent.py` | agent config and source, for wiring | 2026-11-15 |

`results/` holds the output of these commands over them. `scan.live.txt` is the same
scan over the live `~/.codex/config.toml`.

```bash
nhi-probe scan  -codex-config captures/codex_config.toml \
                -adk-source captures/adk_coder_agent.py
nhi-probe trace -codex-session captures/codex_session.jsonl \
                -adk-trace captures/adk_trace.json \
                -proxy-events captures/proxy_adk.jsonl,captures/proxy_codex_github.jsonl,captures/proxy_codex_notion.jsonl,captures/proxy_codex_slack.jsonl \
                -codex-config captures/codex_config.toml \
                -adk-source captures/adk_coder_agent.py
```

`results/trace.logs-only.txt` is the same trace without `-proxy-events`.

The trace output shows all three use kinds, an inferred delegation chain, four
reconciled identities and a token-passthrough risk:

```
NHI                                                 AGENT        USE        CALLS  INFERRED  FIRST SEEN (UTC)     LAST SEEN (UTC)      PATH
fp:383105a92102                                     codex        direct     1      false     2026-11-15 07:57:46  2026-11-15 07:57:46  codex > mcp:notion/API-post-search
fp:7c32ae926d88                                     codex        direct     3      false     2026-11-15 08:03:43  2026-11-15 08:04:00  codex > mcp:slack/slack_get_channel_history
fp:7c32ae926d88                                     codex        direct     3      false     2026-11-15 07:58:10  2026-11-15 08:05:47  codex > mcp:slack/slack_list_channels
fp:7c32ae926d88                                     codex        direct     2      false     2026-11-15 08:05:26  2026-11-15 08:06:34  codex > mcp:slack/slack_post_message
fp:979b495122b7                                     codex        direct     1      false     2026-11-15 07:57:30  2026-11-15 07:57:30  codex > mcp:github/get_me
fp:979b495122b7 (env:GITHUB_PERSONAL_ACCESS_TOKEN)  codex        implicit   1      true      2026-11-12 15:05:27  2026-11-12 15:05:27  codex > mcp:github/get_me
fp:979b495122b7 (env:GITHUB_PERSONAL_ACCESS_TOKEN)  codex        implicit   1      true      2026-11-12 15:05:34  2026-11-12 15:05:34  codex > mcp:github/issue_write
fp:979b495122b7                                     codex        direct     1      false     2026-11-15 07:57:30  2026-11-15 07:57:30  codex > mcp:github/list_issues
fp:979b495122b7 (env:GITHUB_PERSONAL_ACCESS_TOKEN)  codex        implicit   1      true      2026-11-12 15:05:30  2026-11-12 15:05:30  codex > mcp:github/search_issues
fp:a67b34875d4a                                     coder_agent  direct     2      false     2026-11-15 07:10:20  2026-11-15 07:21:27  coder_agent > mcp:github/list_issues
fp:a67b34875d4a (env:GITHUB_PAT_CODER)              coder_agent  implicit   1      true      2026-11-14 15:23:57  2026-11-14 15:23:57  root_agent > coder_agent > mcp:github/issue_write
fp:a67b34875d4a (env:GITHUB_PAT_CODER)              root_agent   delegated  1      true      2026-11-14 15:23:57  2026-11-14 15:23:57  root_agent > coder_agent > mcp:github/issue_write

RISK               SEVERITY  NHI              AGENTS      DETAIL
token_passthrough  high      fp:a67b34875d4a  root_agent  credential reached through 1 delegating agent(s) that are not wired to it
```

Four distinct fingerprints appear, one per lab credential. That includes the two GitHub
PATs, which the proxy proves are different tokens.

The logs-only run shows what the same lab looks like without the proxy
(`results/trace.logs-only.txt`). Every edge is implicit, and Notion and Slack are
flagged `unused_nhi`, because neither log covers a Notion or Slack call. The proxy
captures then show both in use on 15 November. That is the caveat on `unused_nhi`
demonstrated on real data: absence of use is only absence in the window you observed.

## Two decisions worth explaining

### Credential identity is reconciled, not assumed

The proxy reports a credential as a fingerprint of what was on the wire, such as
`fp:a67b34875d4a`. The config reports a variable name, such as `env:GITHUB_PAT_CODER`.
They may be one identity seen from two directions, but `scan` never reads the
variable's value, so nothing can prove it. `trace` can only infer it.

`trace` binds them only when exactly one observed fingerprint and exactly one config
wiring exist for an `(agent, server)` pair. Given two of either, it refuses and leaves
both identities standing, because a wrong binding is worse than an unresolved one. A bound
edge is marked `reconciled` and keeps the old reference as an alias, so the output never
hides which identity was observed and which was inferred.

In `results/` the bindings reach across days. The fingerprints were observed on
15 November. The ADK trace (14 November) and the Codex log (12 November) never show a
credential, so their rows take the fingerprint by binding and are marked `inferred`.
The binding is right only if the same token was exported on those days, which no source
in the lab can show.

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
- Ctrl-C is tested on the real binary: `cmd/nhi-probe` interrupts a streaming `trace` and
  a stdio `proxy` and asserts exit within 2 seconds, valid JSON marked partial, and
  flushed proxy events (they exit in about 5ms and 2ms)
- No goroutine leaks, verified by goleak in `internal/trace`, `internal/proxy`,
  `internal/scan` and `internal/adapter/proxylog`. A cancelled `trace` waits for every
  source goroutine, and file sources close their file on cancel so a read blocked on an
  idle FIFO cannot hold shutdown
- `go test ./... -race` passes
- **Output is byte-identical at any worker count**: verified for `scan` at 1/2/4/8/16
  workers on 10.3 GiB of files, and for `trace` at 1/4/8/16 workers on 10,000,000 events.
  `trace` output is also proven independent of event arrival order, using 50 shuffles of
  the real captures

Peak memory stays under the 512 MB bar in every run: 63 MiB scanning 10.3 GiB, 61 MiB
tracing 10M events, and 119 MiB proxying 1,000 concurrent `tools/call` requests to the
MCP reference server. That last figure was 475 MiB before the fix described in SCALING.md.

## Documents

- **DOSSIER.md** — where credentials live across five agents, how they reach a call, what
  each log proves and misses, signatures for eleven providers, and nine risks with two
  reproduced in the lab
- **SCALING.md** — scan throughput at 1/2/4/8/16 workers and trace throughput at 1/4/8/16,
  peak memory, proxy latency against the official MCP reference server, CPU, heap and
  goroutine profiles of the largest runs, and six bottlenecks found from profiles — five
  fixed with before-and-after numbers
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

**Performance work.** Five bottlenecks, each found from a profile or a measurement rather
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
- that tuned transport still left `MaxConnsPerHost` unlimited, so behind a slow real MCP
  server the proxy kept dialling: 7,271 goroutines stuck in `Transport.dial` and 475 MiB
  peak RSS. Capping connections took it to 119 MiB. The heap profile showed nothing;
  the goroutine profile found it

**Documents.** DOSSIER.md, SCALING.md, this README and the demo script were drafted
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
