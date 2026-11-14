# DOSSIER — non-human identities in agent systems

Every claim below is backed either by a source link or by redacted evidence from the lab
in `captures/`. The lab is two real agents against one real remote MCP server:

- **Codex CLI** on this machine, talking to the GitHub MCP server at
  `https://api.githubcopilot.com/mcp/` over Streamable HTTP.
- **Google ADK on Vertex AI**, a `root_agent` that delegates to a `coder_agent`, which
  talks to the same GitHub MCP server with a different credential.

Redaction rule throughout: no full secret appears in this repository. Credentials are
written as a SHA-256 fingerprint (first 12 hex characters) plus a first-4/last-4 mask.

---

## 1. Where credentials live

### The two agents in the lab

**Codex CLI** reads `~/.codex/config.toml`. The MCP server block names an *environment
variable*, not a token (`captures/codex_config.toml`):

```toml
[mcp_servers.github]
url = "https://api.githubcopilot.com/mcp/"
bearer_token_env_var = "GITHUB_PERSONAL_ACCESS_TOKEN"
```

Format TOML, storage plaintext on disk, mode `0600` by default. The significant fact is
the **indirection**: the config holds a *reference*, so reading the config tells you
which identity an agent is configured to use but never gives you the secret. The secret
lives in the shell environment of whoever launched the agent.

Codex offers three attachment mechanisms, and the lab exercises all three — the other two
appear on stdio servers, as `env_vars = ["SLACK_BOT_TOKEN", "SLACK_TEAM_ID"]` (a list of
variable *names* forwarded from the parent process) and as `env = { NOTION_TOKEN = "..." }`
(a literal value in the file). They do not behave alike, which is the subject of
*Ambient resolution* below.

**Google ADK** keeps the same indirection in Python source
(`captures/adk_coder_agent.py`):

```python
github_token = os.environ.get("GITHUB_PAT_CODER")
...
headers={"Authorization": f"Bearer {github_token}"}
```

Format Python source, storage plaintext in the repository. Here the env var name is a
string literal in code, so the wiring is discoverable by static parsing but the value
again is not present. ADK additionally runs under a **Vertex AI service account**
(`nhi-lab-agent`), whose identity is supplied by Application Default Credentials rather
than by any file in the project.

This gives the four-stage model that the rest of this document relies on:

| stage | what you know | where you learn it |
|---|---|---|
| 1. reference discovered | an agent is wired to *some* credential | config parsing |
| 2. env var name resolved | *which* variable holds it | config parsing |
| 3. value accessed | the process read the variable | process/runtime inspection |
| 4. fingerprint calculated | *which distinct secret* was sent | observing the call |

`nhi-probe scan` deliberately stops at stage 2. It never reads the environment and never
reads `~/nhi-lab-raw`. Stage 4 comes only from the proxy, which sees the credential on
the wire. This is why the tool reports both `env:NAME` and `fp:DIGEST` identities and
reconciles them rather than assuming they are the same thing.

### Three more well-known agents

**Claude Code.** MCP servers live in `~/.claude.json` for user and local scope and in a
committed `.mcp.json` at the project root for project scope; general settings are in
`~/.claude/settings.json`, `.claude/settings.json` and `.claude/settings.local.json`,
with an `env` block available. `.mcp.json` supports environment-variable expansion so a
team can share a config without sharing secrets. Login credentials are kept in
`~/.claude/.credentials.json`.

Storage is plaintext, and the documentation is explicit that application data is not
encrypted at rest: "Transcripts and history are not encrypted at rest. OS file
permissions are the only protection. If a tool reads a `.env` file or a command prints a
credential, that value is written to `projects/<project>/<session>.jsonl`." That is a
credential-exposure path which has nothing to do with MCP configuration at all, and it
is risk 7 below.
Sources: [MCP](https://docs.claude.com/en/docs/claude-code/mcp),
[settings and precedence](https://code.claude.com/docs/en/settings),
[the .claude directory](https://code.claude.com/docs/en/claude-directory).

**Cursor.** `mcp.json`, either `.cursor/mcp.json` in the project or `~/.cursor/mcp.json`
globally; the project file wins on a name collision. Local stdio servers take an `env`
map, remote servers take `url` and `headers`. Cursor interpolates `${env:NAME}`,
`${userHome}` and `${workspaceFolder}` in the `command`, `args`, `env`, `url` and
`headers` fields, and OAuth `auth` values accept the same interpolation, so a client ID
and secret need not be hardcoded. Storage is plaintext JSON; a literal key written into
`env` sits in the file unencrypted.
Source: [Cursor MCP docs](https://cursor.com/docs/mcp).

**Gemini CLI.** `~/.gemini/settings.json` globally or `.gemini/settings.json` per
project, under an `mcpServers` object. stdio servers take `command`, `args`, `env` and
`cwd`; HTTP servers take `url` (SSE) or `httpUrl` (Streamable HTTP) plus a `headers` map
— the documented example puts the credential directly in the header value
(`"Authorization": "Bearer $GITHUB_MCP_PAT"`). Environment variables must be named
explicitly in `env` to reach the server process. `includeTools`/`excludeTools` give a
per-server tool allowlist, and `mcp.allowed` restricts which servers connect at all.
Storage is plaintext JSON.
Source: [Gemini CLI MCP server docs](https://github.com/google-gemini/gemini-cli/blob/main/docs/tools/mcp-server.md),
[configuration reference](https://github.com/google-gemini/gemini-cli/blob/main/docs/reference/configuration.md).

### Summary

| agent | config path | format | storage | credential form |
|---|---|---|---|---|
| Codex CLI | `~/.codex/config.toml` | TOML | plaintext | env var *name* (`bearer_token_env_var`, `env_vars`); or literal in `env` |
| Google ADK | agent Python source | source | plaintext | `os.environ` lookup + Bearer header; SA via ADC |
| Claude Code | `~/.claude.json`, `.mcp.json`, `~/.claude/settings.json` | JSON | plaintext, `${VAR}` expansion | `env` map, `headers`, `.credentials.json` |
| Cursor | `~/.cursor/mcp.json`, `.cursor/mcp.json` | JSON | plaintext, `${env:NAME}` | `env` map, `headers`, OAuth `auth` |
| Gemini CLI | `~/.gemini/settings.json`, `.gemini/settings.json` | JSON | plaintext | `env` map, `headers` |

The pattern across all five: **the config is a wiring diagram, not a vault.** Four of the
five support indirection to an environment variable, and all five permit a literal secret
in the same field. That is what makes a scanner useful — it can tell you which agents took
the indirection and which did not.

### Ambient resolution: a config is not sufficient to reproduce a wiring

Of Codex's three mechanisms, two resolve against the environment of whoever launched the
agent, and one does not:

| mechanism | transport | where the value lives | stage reachable from the config |
|---|---|---|---|
| `bearer_token_env_var = "NAME"` | remote | launching shell's environment | 2 |
| `env_vars = ["NAME", ...]` | stdio | launching shell's environment, forwarded to the child | 2 |
| `env = { NAME = "value" }` | stdio | the config file itself | 4 |

This was observed, not reasoned: opening Codex in a terminal without the exports, the
`github` and `slack` servers fail to connect while `notion` works — because Notion's token
is a literal in the file and the other two are not. **The same config file produces
different credential wiring in different shells, and the config alone cannot tell you
which.** Three consequences for attribution:

1. **A config review cannot establish identity.** Two operators sharing one config can
   present two different tokens to the same server. Only a fingerprint distinguishes them,
   and only the proxy produces one (section 3).
2. **A config review cannot establish blast radius.** A block naming
   `GITHUB_PERSONAL_ACCESS_TOKEN` reads identically whether the exported value is a
   read-only fine-grained PAT or a classic token carrying `repo` and `admin:org`. Scope
   travels with the value, which the config does not hold.
3. **It is a direct cause of risk 4** (credential observed in use but absent from every
   config): an `env_vars` list forwards whatever the shell exported, so an operator can
   reach a server through a variable no config names.

The inverse trade sits in the same table. A literal `env` value is reproducible across
shells and makes the wiring self-contained, at the cost of putting a live secret in a
plaintext file — which is risk 5, and not hypothetical here: `NOTION_TOKEN` is a literal
in `~/.codex/config.toml`, and `scan` reports it as `value_fingerprinted` with fingerprint
`383105a92102`. Reproducibility and secret-at-rest pull in opposite directions, and the
agent configs surveyed above give an operator no mechanism that satisfies both.

---

## 2. How credentials reach a call

Five distinct paths, three of which the lab exercises directly.

**MCP server environment at launch (stdio).** The client spawns the server as a child
process and passes an `env` map into it. The credential never appears in the protocol —
it is in the child's environment block. Consequence: a proxy sitting on the stdio stream
sees `tools/call` frames with no credential in them, so the credential cannot be
fingerprinted from traffic alone. Supported by Claude Code, Cursor and Gemini CLI `env`
maps.

**Headers on a remote MCP server (Streamable HTTP).** The credential is an
`Authorization: Bearer` header on every HTTP request. This is what the lab uses, and it
is the only path where the credential is observable in transit. ADK builds the header
explicitly (`f"Bearer {github_token}"`); Codex derives it from `bearer_token_env_var`.
This is the one path where stage 4 — knowing *which distinct secret* was used — is
achievable without touching the host.

**OAuth tokens from the MCP auth flow.** The flow mints a token the client stores and
attaches; Cursor's `auth` block holds the client ID and secret used to obtain it. The
access token is short-lived, which is a security improvement, but it rotates — so a
fingerprint of one identifies a *session*, not an identity.

**IAM roles on cloud action groups.** ADK on Vertex AI runs as the service account
`nhi-lab-agent`. The agent code attaches nothing; Google's libraries resolve Application
Default Credentials and sign the call. There is no secret to scan for and no header to
fingerprint, so the only attribution path is the provider's own audit log.

**Tokens delegated across agent hops.** The lab reproduces this: `root_agent` calls
`transfer_to_agent`, and `coder_agent` runs with `GITHUB_PAT_CODER` against the GitHub MCP
server. `root_agent` never holds that credential yet caused its use, and a reviewer
checking which process reads which environment variable would never see the relationship.
This is the case the tool exists for; the path
`root_agent > coder_agent > mcp:github/issue_write` in `results/trace.txt` is the answer.

---

## 3. What leaves a trace, and what it misses

No single source answers "which agent used which credential, through which tool call or
hop". Each of the three knows a different third of it.

### Codex CLI session log

`~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl`. MCP calls appear as a
`response_item` / `custom_tool_call` named `exec`, whose `payload.input` carries
JavaScript like `tools.mcp__github__issue_write(...)`. Call and result join on `call_id`;
session identity is `session_meta.payload.session_id`; records carry `timestamp` and
`ordinal`. Evidence: `captures/codex_session.jsonl`.

**Proves:** that this agent invoked that tool on that server, at that time, in that
session.

**Misses:** the token. The log never contains it. Verified by scanning the capture: zero
findings. So Codex's use of its credential can only ever be classified **implicit** —
inferred by joining the call to the config wiring on the agent name. It also has **no
parent field**, so nothing in the log expresses delegation.

### Google Cloud Trace (ADK)

Cloud Trace **v1** format — spans carry `name` and `labels`, not `displayName` and
`attributes`, which matters because the v2 field names silently yield nothing. The tree
is `POST /run_sse` → `invoke_workflow` → `invoke_agent root_agent` (with
`generate_content` and `execute_tool transfer_to_agent` children) and
`invoke_agent coder_agent` as a **sibling**, under which sit MCP `initialize`,
`tools/list`, `execute_tool issue_write` and `MCP tools/call issue_write`. Tool kind is
classified from `gen_ai.tool.type` (`McpTool` vs `TransferToAgentTool`). Session identity
resolves through `gcp.vertex.agent.invocation_id` → `gen_ai.conversation.id` → `traceId`.
Evidence: `captures/adk_trace.json`.

**Proves:** the agent topology, which agent called which tool, and precise timing.

**Misses:** two things that cost real work.

1. **`transfer_to_agent` does not name its target.** The span records that a transfer
   happened, not who it went to. Delegation therefore has to be *inferred*: for each
   later `invoke_agent`, find the earlier `invoke_agent` that has a `transfer_to_agent`
   child ending before this one starts. Edges built this way are marked `inferred` in the
   output and sourced as `adk-trace-inferred`, because a timing heuristic is not the same
   thing as a recorded fact. With concurrent sibling agents it would be ambiguous.
2. **`server.address` is not the MCP endpoint.** It is `127.0.0.1:8000`, the local ADK web
   server. The MCP send spans carry no server address at all. So the implicit-use join
   cannot be done on server address and must be done on agent name.

### The MCP proxy

`nhi-probe proxy` sits in the path and emits one event per `tools/call`. It is the only
source that sees the credential, taking it from the `Authorization` header, then the
arguments, then the environment, in that precedence. Evidence:
`captures/proxy_events.jsonl`.

**Proves:** stage 4 — *which distinct secret* was used, as `fp:291c139d9921`.

**Misses:** everything not routed through it. It is opt-in by construction, it cannot see
a stdio server's inherited environment, and it has no knowledge of agent topology — the
event names an agent only because the operator told it which client it is fronting.

### Why triangulation is required

The proxy knows *which credential*; the session log and trace know *which agent* and
*which tool*; delegation is in neither. Joining all three is what produces the five rows
in `results/trace.txt`, and it is why the tool **reconciles** identities: the proxy
reports `fp:291c139d9921` where the config reports `env:GITHUB_PAT_CODER`, the same
identity from two directions. Reconciliation binds them only when exactly one fingerprint
and exactly one wiring exist for an (agent, server) pair; given two of either it refuses
and leaves both standing, because a wrong binding is worse than an unresolved one.

---

## 4. Signatures

Prefix, regex and a read-only verify endpoint for each provider. All eleven are
implemented in `internal/detect`; the regexes below are the live ones.

| provider | prefix | regex | read-only verify endpoint |
|---|---|---|---|
| GitHub PAT | `ghp_`,`gho_`,`ghu_`,`ghs_`,`ghr_`,`github_pat_` | `(?:gh[pousr]_[A-Za-z0-9]{30,}\b\|github_pat_[A-Za-z0-9_]{20,})` | `GET https://api.github.com/user` |
| OpenAI | `sk-`, `sk-proj-` | `sk-(?:proj-[A-Za-z0-9_-]{20,}\|[A-Za-z0-9]{32,}\b)` | `GET https://api.openai.com/v1/models` |
| Anthropic | `sk-ant-` | `sk-ant-[A-Za-z0-9_-]{20,}` | `GET https://api.anthropic.com/v1/models` |
| AWS access key | `AKIA` | `AKIA[A-Z0-9]{16}\b` | `sts:GetCallerIdentity` at `https://sts.amazonaws.com/` |
| Google API key | `AIza` | `AIza[0-9A-Za-z_-]{35}` | `GET https://generativelanguage.googleapis.com/v1/models` |
| Slack | `xoxb-`,`xoxa-`,`xoxp-`,`xoxr-`,`xoxs-` | `xox[baprs]-[A-Za-z0-9-]{10,}` | `POST https://slack.com/api/auth.test` |
| Notion | `secret_` | `secret_[A-Za-z0-9]{32,}\b` | `GET https://api.notion.com/v1/users/me` |
| Google service account | — (JSON shape) | `type == "service_account"` and non-empty `private_key_id` | — (key is signed locally, not presented) |
| Azure OpenAI | — (context) | env name matches `AZURE_OPENAI`/`AZURE_AI`/`FOUNDRY`, or host matches `*.openai.azure.com` | control plane `https://management.azure.com/` |
| Entra client secret | — (context) | env name contains `CLIENT_SECRET` and one of `AZURE`/`ENTRA`/`AAD`/`MSAL` | `https://login.microsoftonline.com/` |
| Azure storage key | — (context) | env name contains `STORAGE`+`KEY`, or host is `*.blob/file/queue/table.core.windows.net`; value base64, ≥32 chars | control plane `https://management.azure.com/` |

Four qualifications:

- **`auth.test` is a POST but read-only** — it validates a token and returns identity
  without mutating anything. Slack provides no GET equivalent.
- **The three Azure entries have no usable prefix.** Azure OpenAI and storage keys are
  undifferentiated base64 and cannot be matched by shape without swamping the result in
  false positives, so they are matched from *context* — environment variable name or host,
  which is why `detect.Context` carries `EnvVar` and `Host`. A bare Azure key with no
  surrounding context is missed.
- **The Azure verify endpoints are weaker than the rest.** `management.azure.com` is the
  control plane and does not validate a data-plane key; doing that properly means calling
  the resource's own per-deployment endpoint, which is not expressible as one constant.
  A known gap, not a claim.
- **Nothing here ever calls these endpoints.** They are recorded so an operator can verify
  a finding deliberately; automatic verification would make the scanner an oracle that
  confirms stolen credentials are live.

### Precision, measured

The regexes were run over 10.3 GiB of real input — 5,272 MB of cloned public repositories
plus this machine's Go module cache, `/usr/share` and `/usr/include`. That exercise found
a **50% false-positive rate** in the original patterns, from two classes that both came
from failing to anchor the left edge of a match: `sk-[A-Za-z0-9]{20,}` matching inside
concatenated language names in `golang.org/x/text/language/display/tables.go`
("Ottomaan**sk-T**urksPangasinan…"), and `AIza` appearing mid-way through a long base64
blob in a Grafana SQL dump. The fix enforces a word boundary before every match, and
`TestMatchRejectsWordInteriorMatches` pins the exact strings so the regression cannot
return. After it, the same corpus yields 5 findings, all genuine: deliberate fixtures in
`gosec`'s `g101_samples.go` and AWS's own documented placeholder key.
Before/after throughput is in SCALING.md.

---

## 5. Risks

Severity is judged on blast radius and detectability, not on how easy the misconfiguration
is to make. Two are reproduced in the lab and appear in `results/`.

### 1. Token passthrough across a delegation hop — **high** — REPRODUCED

An agent that holds no credential causes another agent's credential to be used. In the lab
`root_agent` delegates to `coder_agent`, which calls GitHub with `GITHUB_PAT_CODER`.
Reproduced output (`results/trace.txt`):

```
token_passthrough  high  fp:291c139d9921  root_agent
  credential reached through 1 delegating agent(s) that are not wired to it
```

High because it defeats the usual review method: auditing which process reads which
environment variable shows `coder_agent` only, while the effective privilege boundary is
`root_agent` — which is also the agent exposed to untrusted input. Prompt injection into
`root_agent` reaches GitHub through a credential it cannot even read.

### 2. Credential wired but never used — **low** — REPRODUCED

A credential provisioned to an agent that never exercises it. Reproduced by running
`trace` over the Codex session alone, where ADK's wiring is present but unexercised:

```
unused_nhi  low  env:GITHUB_PAT_CODER  coder_agent
  wired to coder_agent but never observed in use
```

Low severity but high value: it is the cheapest true positive in credential hygiene, it
is non-destructive to remediate, and absence of use over a long window is good evidence
the grant was never needed. The caveat is honest — absence of observed use is not proof
of absence of use, only of absence within the observed window.

### 3. One credential shared by many agents — **medium**

The coded rule fires at three or more agents on one identity. Medium because it destroys
attribution rather than access: when the credential is abused, the provider's audit log
names one identity and cannot tell you which agent did it, so the blast radius of
rotation is every agent at once. The lab deliberately uses *two* separate PATs, which is
why this rule does not fire there.

### 4. Credential observed in use but absent from every config — **high**

A fingerprint seen on the wire that no scanned config explains. High because it means the
inventory is wrong: something is presenting a credential the configuration does not
account for, which is either an undiscovered config path or a credential injected at
runtime. This rule required a guard — a `fp:` identity can never match a config wiring
when the scan found no fingerprinted wirings at all, so without that guard it fired on
every proxy event. That was one of two false positives that only appeared when all three
sources ran together.

### 5. Literal secret in a plaintext or committed config — **high**

Every one of the five agents in section 1 permits a literal credential in the same field
that could hold an indirection. Four support `${VAR}` expansion; none require it. High
because the secret then inherits the lifetime and distribution of the file: committed to
git, copied into container images, synced to backups. This is what `scan` is for, and the
10.3 GiB run shows the shape of the problem in the wild.

### 6. Over-broad tool allowlist on a credentialed server — **medium**

The lab's `coder_agent` sets `tool_filter` to five GitHub tools, including `issue_write`.
The credential's own scope is what the PAT grants; the tool filter is what the agent can
reach. Medium because omitting the filter silently widens an agent from reading issues to
whatever else the token permits, and nothing in any log marks the difference between "the
agent could have written" and "the agent did write". Gemini CLI's `includeTools` and
`mcp.allowed`, and ADK's `tool_filter`, are the controls; all default to open.

### 7. Credential captured into an agent transcript — **high**

Documented behaviour, not speculation: Claude Code's own documentation states that if a
tool reads a `.env` file or a command prints a credential, that value is written to
`projects/<project>/<session>.jsonl`, and that these files are not encrypted at rest.
High because it converts a correctly-stored secret into a plaintext one in a directory
nobody audits, with a retention period measured in weeks, and because the agent itself
caused the exposure while behaving as designed.
Source: [the .claude directory](https://code.claude.com/docs/en/claude-directory).

### 8. Long-lived PAT where a short-lived token would serve — **medium**

The lab uses GitHub PATs, which do not expire by default. Medium rather than high because
exposure requires another failure first, but it is a severity multiplier on all seven
risks above: every one of them is bounded by how long the leaked credential stays valid.
The OAuth path in section 2 is the mitigation, with the trade-off noted there — a rotating
token cannot be used as a stable identity across sessions.

### 9. Secret surviving in git history after working-tree deletion — **medium**

Deleting a credential from a tracked file does not remove it from git objects. Medium
because it is both common and invisible to working-tree review. Declared here as a
**limitation of this tool**: `nhi-probe scan` skips `.git` directories, so it will not find
these. History-walking scanners (gitleaks, trufflehog) exist for exactly this and should
be run alongside. Of the 5,272 MB clone corpus, 1,122 MB was `.git` that this tool
deliberately did not read.

---

## Known limitations

Each one bounds a claim made above.

- **Delegation is inferred, not recorded** — ADK does not export the target of
  `transfer_to_agent`, and the timing heuristic would be ambiguous with concurrent
  siblings. Affected edges are marked `inferred`.
- **Implicit use joins on agent name**, because `server.address` is the local web server,
  not the MCP endpoint. Two servers behind one agent would be indistinguishable.
- **Stage 3 is never observed** — the tool never reads process environments, so "the agent
  read the variable" is always inferred from stage 2 plus an observed call.
- **The proxy sees only what is routed through it**, never a stdio server's inherited
  environment.
- **Ambient resolution is not reconstructible** — for `bearer_token_env_var` and
  `env_vars`, the value comes from the launching shell, so `scan` can name the variable
  but never which value was exported. Two runs of one config may use two identities, and
  nothing in the config records the difference.
- **`.git` is not scanned** (risk 9); **absence of observed use is not absence of use**
  (risk 2); **Azure verify endpoints are control-plane** (section 4).
