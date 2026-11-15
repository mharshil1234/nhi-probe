# DOSSIER — non-human identities in agent systems

Every claim is backed by a source link or by redacted evidence from the lab in `captures/`
and `results/`. No full secret appears in this repository: credentials are written as a
12-hex SHA-256 fingerprint plus a first-4/last-4 mask.

**The lab.** Two real agents, four lab credentials, and agent-to-agent hand-offs across
three sub-agents. The proxy captures show four distinct fingerprints, one per credential,
so the two GitHub PATs are proven to be different tokens. The evidence spans three days:

- Codex session log: 12 November
- ADK Cloud Trace exports: 14 November, and five runs on 15 November
- proxy captures of both agents: 15 November. For the five 15 November ADK runs, the
  proxy events and the trace spans record the same calls.

- **Codex CLI** on this machine, wired to three MCP servers, one per Codex attachment
  mechanism:
  - GitHub, remote over Streamable HTTP, `GITHUB_PERSONAL_ACCESS_TOKEN`
  - Notion, stdio, with a literal `NOTION_TOKEN`
  - Slack, stdio, forwarding `SLACK_BOT_TOKEN`
- **Google ADK** with Gemini on Vertex AI: a `root_agent` that hands off to three
  sub-agents:
  - `coder_agent`: GitHub over Streamable HTTP, with its own PAT, `GITHUB_PAT_CODER`
  - `notion_agent` and `slack_agent`: the same stdio servers Codex uses, launched through
    the nhi-probe stdio proxy, with `NOTION_TOKEN` and `SLACK_BOT_TOKEN` passed in the
    child's environment

---

## 1. Where credentials live

### The lab agents

**Codex CLI** reads `~/.codex/config.toml` (TOML, plaintext, mode `0600` on the lab
machine). It offers three ways to attach a credential to an MCP server, and the lab used
all three when `captures/codex_config.toml` was taken on 15 November:

```toml
[mcp_servers.github]                          # remote: the NAME of a variable
url = "https://api.githubcopilot.com/mcp/"
bearer_token_env_var = "GITHUB_PERSONAL_ACCESS_TOKEN"

[mcp_servers.notion.env]                      # stdio: a literal value in the file
NOTION_TOKEN = "<redacted>"

[mcp_servers.slack]                           # stdio: names forwarded from the shell
env_vars = ["SLACK_BOT_TOKEN", "SLACK_TEAM_ID"]
```

Since that capture, Notion has been moved from the literal to `env_vars`.
`results/scan.live.txt`, a scan of the live config, shows all three servers as
`env_name_resolved`, with no secret in the file.

Codex's *own* login is a second NHI. By default it is cached in plaintext at
`~/.codex/auth.json`. The `cli_auth_credentials_store` setting selects `file` (the
default), `keyring`, `auto` or `ephemeral`. MCP OAuth tokens have a separate setting,
`mcp_oauth_credentials_store`, which defaults to `auto` (OS keyring, falling back to a
file). The lab config sets neither, and `~/.codex/auth.json` exists at mode `0600`.
Sources: [Codex MCP](https://developers.openai.com/codex/mcp),
[Codex authentication](https://developers.openai.com/codex/auth).

**Google ADK** keeps the same indirection in Python source
(`captures/adk_coder_agent.py`):

```python
github_token = os.environ.get("GITHUB_PAT_CODER")
... StreamableHTTPConnectionParams(url=..., headers={"Authorization": f"Bearer {github_token}"})
```

The variable name is a string literal in plaintext source, so static parsing finds the
wiring but not the value. ADK's Python `StreamableHTTPConnectionParams` takes a `headers`
dict, and `tool_filter` limits the tools the model sees
([ADK MCP tools](https://adk.dev/tools-custom/mcp-tools/)). The model calls go to Vertex
AI under **Application Default Credentials**. ADC was set with
`gcloud auth application-default login`, so the credential is an `authorized_user`: the
lab owner's personal Google account, cached in plaintext at
`~/.config/gcloud/application_default_credentials.json`. **Cloud Audit Logs confirm that
this account, not a service account, made the calls** (section 3). The project's only
service account, `multi-agent-runtime`, is not what the agent runs as.

### Three more well-known agents

**Claude Code.** MCP servers are in `~/.claude.json` (user and local scope) and in a
committed `.mcp.json` (project scope), which supports `${VAR}` expansion. Settings,
including an `env` block, are in `~/.claude/settings.json` and `.claude/settings*.json`.
The login credential is in the **macOS Keychain** on macOS, and in plaintext at
`~/.claude/.credentials.json` (mode `0600`) on Linux. The docs also state that
transcripts are not encrypted at rest: a credential a tool prints is written to
`projects/<project>/<session>.jsonl` (risk 8).
Sources: [MCP](https://docs.claude.com/en/docs/claude-code/mcp),
[authentication](https://code.claude.com/docs/en/authentication),
[the .claude directory](https://code.claude.com/docs/en/claude-directory).

**Cursor.** `~/.cursor/mcp.json` or `.cursor/mcp.json` (project wins). stdio servers take
`env`, remote servers `url` and `headers`, all with `${env:NAME}` interpolation
([Cursor MCP docs](https://cursor.com/docs/mcp)). Where Cursor keeps its own and MCP OAuth
tokens is undocumented; its forum and third-party research place them in SQLite
`User/globalStorage/state.vscdb`, not the keychain
([forum](https://forum.cursor.com/t/delete-oauth-tokens-when-an-mcp-is-uninstalled/120000),
[LayerX via VPN Central](https://vpncentral.com/?p=249476)). Unverified here.

**Gemini CLI.** `~/.gemini/settings.json` or `.gemini/settings.json`, under `mcpServers`:
stdio servers take `env`, HTTP servers `httpUrl` or `url` plus `headers`, and the
documented example puts the credential in a header, `"Bearer $GITHUB_MCP_PAT"`.
`includeTools`/`excludeTools` and `mcp.allowed` restrict tools and servers
([MCP server docs](https://github.com/google-gemini/gemini-cli/blob/main/docs/tools/mcp-server.md)).
MCP OAuth tokens use a keychain store with a file fallback
([index.ts](https://github.com/google-gemini/gemini-cli/blob/main/packages/core/index.ts)),
whose lack of locking is an open bug ([#29054](https://github.com/google-gemini/gemini-cli/issues/29054)).

### Summary

| agent | MCP config | credential forms | own credential at rest |
|---|---|---|---|
| Codex CLI | `~/.codex/config.toml` (TOML) | env var *name*, forwarded names, or literal `env` | `auth.json` plaintext by default; keyring optional |
| Google ADK | agent Python source | `os.environ` lookup into a header | ADC user credential, plaintext JSON |
| Claude Code | `~/.claude.json`, `.mcp.json` (JSON) | `env`, `headers`, `${VAR}` | macOS Keychain; Linux `.credentials.json` |
| Cursor | `~/.cursor/mcp.json`, `.cursor/mcp.json` | `env`, `headers`, `${env:NAME}`, OAuth `auth` | SQLite `state.vscdb` (third-party report) |
| Gemini CLI | `~/.gemini/settings.json` | `env`, `headers` | keychain with encrypted-file fallback |

**Every MCP config here is a wiring diagram, not a vault.** All five keep it in plaintext.
Four of the five can point at an environment variable, and all five accept a literal
secret in the same field. Keychains protect the agent's *own* login on some platforms,
never the MCP credentials an operator writes.

### The four-stage model, and why a config is not enough

| stage | what you know | where you learn it |
|---|---|---|
| 1. reference discovered | an agent is wired to *some* credential | config parsing |
| 2. env var name resolved | *which variable* holds it | config parsing |
| 3. value accessed | the process read the variable | runtime inspection |
| 4. fingerprint calculated | *which distinct secret* was sent | observing the call |

`nhi-probe scan` stops at stage 2 for indirections and never reads the environment. It
reaches stage 4 only when a config holds the value itself, as Notion's literal `env`
did. Then the finding is that the secret is already in a plaintext file. The committed
capture replaces that value with `<redacted>`, so `results/scan.txt` shows the name only.

Two of Codex's mechanisms take their value from the shell that launched it. This was
observed in the lab: opening Codex in a terminal without the exports, the GitHub and
Slack servers fail to connect while Notion works. **The same config produces different
credential wiring in different shells.** So a config review cannot say which token was
used (only a fingerprint can), nor how much it can do: a read-only fine-grained PAT and
a classic `repo` + `admin:org` token read identically by name.

---

## 2. How credentials reach a call

**MCP server env at launch (stdio).** The client spawns the server with the credential in
the child's environment, so it never appears in the protocol. That is Notion and Slack in
the lab, and the `env` maps of Claude Code, Cursor and Gemini CLI. A proxy reading only the
stream would see no credential. In the lab the proxy *is* the launched process, so
`-include-env` fingerprints the environment it was handed.

**Headers on remote MCP (Streamable HTTP).** The credential is an `Authorization: Bearer`
header on every request, built explicitly by ADK and derived by Codex from
`bearer_token_env_var`. It is the only path where the credential is visible in transit.

**OAuth from the MCP auth flow.** The client stores a minted, short-lived token (the
keychain stores above). A fingerprint then identifies one token's lifetime, not a stable
identity.

**Cloud identity on the agent runtime.** The Vertex AI model calls carry no
application-held secret: the Google client libraries obtain a token from ADC. There is
nothing to scan and no header the agent writes, so the attribution path is the
provider's audit log. In the lab that log names a person, not a workload (risk 10).

**Tokens delegated across agent hops.** `root_agent` calls `transfer_to_agent`, and
`coder_agent` then calls GitHub with `GITHUB_PAT_CODER`. `root_agent` never holds that
credential, but it caused the call. The path
`root_agent > coder_agent > mcp:github/issue_write` in `results/trace.txt` is the answer
the tool exists to give. Hand-offs also chain sideways: ADK keeps the last agent that
received a transfer active for the session, so on 15 November the Slack calls were
reached through `root_agent > coder_agent > notion_agent > slack_agent`.

---

## 3. What leaves a trace, and what it misses

### Codex CLI session log

`~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl`. An MCP call is a `response_item` /
`custom_tool_call` named `exec`, whose `payload.input` carries JavaScript like
`tools.mcp__github__issue_write(...)`. Call and result join on `call_id`, the session is
`session_meta.payload.session_id`, and records carry `timestamp` and `ordinal`
(`captures/codex_session.jsonl`).

**Proves:** this agent invoked this tool on this server, at this time, in this session.
**Misses:** the token. Scanning the real rollout with every detector finds nothing, so
Codex's use is always **implicit**: joined to the config wiring for that agent *and* that
server. There is also no parent field, so nothing in it expresses delegation.

### Google Cloud Trace (ADK)

The export is Cloud Trace **v1**: spans carry `name` and `labels`, not `displayName` and
`attributes`. The v2 field names silently yield nothing. The span tree:

- `POST /run_sse` → `invoke_workflow`
  - `invoke_agent root_agent`, with children `generate_content` and
    `execute_tool transfer_to_agent`
  - `invoke_agent coder_agent`, a **sibling** of `root_agent` rather than its child,
    holding MCP `initialize`, `tools/list` and
    `execute_tool issue_write` → `MCP send tools/call issue_write`

Tool kind comes from `gen_ai.tool.type` (`McpTool` vs `TransferToAgentTool`). The session
comes from `gcp.vertex.agent.invocation_id`, then `gen_ai.conversation.id`, then
`traceId`. The first appears on only 3 of the 14 spans (`captures/adk_trace.json`).

**Proves:** agent topology, which agent called which tool, and precise timing. **Misses:**

1. **The target of `transfer_to_agent`.** The span records that a transfer happened, not
   to whom. Delegation is therefore *inferred*. For each later `invoke_agent`, the tool
   takes the earlier `invoke_agent` that has a `transfer_to_agent` child ending before
   this one starts. Such edges are marked `inferred` and sourced `adk-trace-inferred`.
   Across the four hand-offs in the lab traces, the transfer ends 5–13 ms before the next
   agent starts. That is n=4, and with concurrent siblings the rule would be ambiguous.
   The chains it builds are session-level: they say how control reached an agent in this
   conversation, not which agent typed which message.
2. **The MCP endpoint and the credential.** `server.address` and `server.port` give
   `127.0.0.1:8000`, the
   local ADK web server, and the MCP spans carry no address and no credential label.

### The MCP proxy

`nhi-probe proxy` emits one event per `tools/call`. It is the only source that sees a
credential, recording the fingerprint of every one it finds in headers, arguments and
(opt-in) the environment. Evidence: `captures/proxy_adk*.jsonl` and
`captures/proxy_codex_*.jsonl`. These hold 25 `tools/call` events on 15 November: 14 from
the three ADK sub-agents and 11 from Codex, across all three servers, including three
Slack `slack_post_message` writes.

**Proves:** stage 4, i.e. *which distinct secret*. It is the only source in the lab that
distinguishes the two GitHub PATs (`fp:979b495122b7` for Codex, `fp:a67b34875d4a` for
`coder_agent`). **Misses:** everything not routed
through it, any stdio server's inherited environment, and agent topology. The agent name
on an event is the one the operator gave it.

### Google Cloud Audit Logs (Vertex AI)

The Data Access audit log for `aiplatform.googleapis.com` holds 4 entries on 15 November.
Each records principal, method and time: the method is
`google.cloud.aiplatform.v1beta1.PredictionService.GenerateContent`, and the principal is
the lab owner's personal account. The raw export is kept outside the repository because
it names that account.

**Proves:** which identity spent the cloud credential, and when. It is the only source
in the lab that names the GCP principal. **Misses:** which agent. The entry names no ADK
agent, so `root_agent` and `coder_agent` model calls are indistinguishable. It also says
nothing about MCP or GitHub. Data Access logging must be enabled first; the earlier
query returned nothing. These entries are not yet ingested by `trace`, and no 14 November
entries were retrieved, so they confirm the principal for the 15 November run only.

### Why the sources must be joined

The proxy knows *which credential*; the session log and the trace know *which agent* and
*which tool*; delegation is in neither. The proxy reports `fp:a67b34875d4a` and the
config reports `env:GITHUB_PAT_CODER`. `trace` **reconciles** the two only when exactly
one fingerprint and exactly one wiring exist for an (agent, server) pair. Given two of
either, it refuses, because a wrong binding is worse than none.

In the lab, the binding holds for Codex's GitHub PAT, Notion and Slack. It **refuses** for
`env:GITHUB_PAT_CODER`, because `coder_agent` presented two fingerprints to GitHub: its
own PAT until 09:35, then Codex's from 09:53 (risk 5). The 12 and 14 November rows take
their fingerprints from 15 November by inference and are labelled `inferred`. The
15 November ADK rows need no such inference: each call there is seen by both the trace
and the proxy.

---

## 4. Signatures

Every row is implemented in `internal/detect`, and the regexes are the live ones. Every
match also requires a non-word byte (or start of line) on its left, enforced in Go
rather than with a leading `\b` (see SCALING.md, bottleneck 2).

| provider | prefix | regex | read-only verify endpoint |
|---|---|---|---|
| GitHub ([formats](https://github.blog/engineering/platform-security/behind-githubs-new-authentication-token-formats/)) | `ghp_` `gho_` `ghu_` `ghs_` `ghr_` `github_pat_` | `gh[pousr]_[A-Za-z0-9]{30,}\b\|github_pat_[A-Za-z0-9_]{20,}` | [`GET api.github.com/user`](https://docs.github.com/en/rest/users/users#get-the-authenticated-user) |
| OpenAI | `sk-`, `sk-proj-` | `sk-(?:proj-[A-Za-z0-9_-]{20,}\|[A-Za-z0-9]{32,}\b)` | [`GET /v1/models`](https://platform.openai.com/docs/api-reference/models/list) |
| Anthropic | `sk-ant-` | `sk-ant-[A-Za-z0-9_-]{20,}` | [`GET /v1/models`](https://docs.anthropic.com/en/api/models-list) |
| AWS access key | `AKIA` | `AKIA[A-Z0-9]{16}\b` | [`sts:GetCallerIdentity`](https://docs.aws.amazon.com/STS/latest/APIReference/API_GetCallerIdentity.html) |
| Google API key | `AIza` | `AIza[0-9A-Za-z_-]{35}` | [`GET generativelanguage…/v1/models`](https://ai.google.dev/api/models) |
| Slack ([types](https://api.slack.com/concepts/token-types)) | `xoxb-` `xoxa-` `xoxp-` `xoxr-` `xoxs-` | `xox[baprs]-[A-Za-z0-9-]{10,}` | [`POST auth.test`](https://api.slack.com/methods/auth.test) |
| Notion ([ntn_ since 2024-09-25](https://developers.notion.com/changelog)) | `ntn_`, legacy `secret_` | `ntn_[A-Za-z0-9]{30,}\|secret_[A-Za-z0-9]{32,}\b` | [`GET /v1/users/me`](https://developers.notion.com/reference/get-self) |
| Google service account | — (JSON) | `type == "service_account"` with a `private_key_id` | — (signed locally, never presented) |
| Azure OpenAI | — (context) | env name has `AZURE_OPENAI`/`AZURE_AI`/`FOUNDRY`, or host `*.openai.azure.com` | control plane only |
| Entra client secret | — (context) | env name has `CLIENT_SECRET` and one of `AZURE`/`ENTRA`/`AAD`/`MSAL` | `login.microsoftonline.com` token endpoint |
| Azure storage key | — (context) | env name has `STORAGE`+`KEY`, or host `*.{blob,file,queue,table}.core.windows.net` | control plane only |

Caveats on the table:

- `auth.test` is a POST, but it is read-only; Slack has no GET equivalent.
- The three Azure rows have no usable prefix. They are matched from the context the
  scanner holds (`detect.Context.EnvVar` and `Host`), so a bare Azure key with no context
  is missed. The control-plane endpoint does not validate a data-plane key; a real check
  needs the resource's own endpoint.
- **Nothing calls these endpoints.** Automatic verification would make the scanner an
  oracle for stolen keys.

**Precision, measured.** Over 10.3 GiB of real input, the first patterns had a **50%
false-positive rate**, all from matches beginning mid-word. With the left-boundary check,
the same corpus yields 5 findings, all genuine. SCALING.md (bottleneck 2) has the strings
and numbers, and `TestMatchRejectsWordInteriorMatches` pins them.

---

## 5. Risks

Severity is judged on blast radius and detectability. Six of the ten are reproduced in
the lab.

**1. Token passthrough across a delegation hop: high. REPRODUCED.** An agent that holds no
credential causes another agent's credential to be spent. From `results/trace.txt`:

```
token_passthrough  high  env:GITHUB_PAT_CODER  root_agent                           credential reached through 1 delegating agent(s) that are not wired to it
token_passthrough  high  fp:383105a92102       coder_agent,root_agent               credential reached through 2 delegating agent(s) that are not wired to it
token_passthrough  high  fp:7c32ae926d88       coder_agent,notion_agent,root_agent  credential reached through 3 delegating agent(s) that are not wired to it
```

A process audit shows only the wired agent, but the effective privilege boundary is
`root_agent`, which faces untrusted input: a prompt injected there reaches GitHub, Notion
and Slack through credentials it cannot read. Wired delegators are not flagged.

**2. Credential wired but never used: low. REPRODUCED.** From
`results/trace.codex-nov12-only.txt`, Codex's 12 November session log on its own:

```
unused_nhi  low  env:NOTION_TOKEN     codex  wired to codex but never observed in use
unused_nhi  low  env:SLACK_BOT_TOKEN  codex  wired to codex but never observed in use
```

It is the cheapest true positive in credential hygiene and is safe to remediate. The lab
also reproduced its main weakness: the 15 November captures show both credentials in use,
by Codex and by ADK, and the rule rightly clears them in `results/trace.txt`. Absence of
use is only absence in the observed window.

**3. Credential in shell history: high. REPRODUCED.** Exporting a GitHub token on the
command line during lab setup wrote it to `~/.local/share/fish/fish_history`. That file
is plaintext and outside every config a scanner reads. The token was revoked and the
history cleaned. The env-var indirection every agent recommends moves the secret into the
shell, and the shell persists it.

**4. Literal secret in a plaintext config: high. REPRODUCED.** Codex's Notion server held
its token as a literal `env` value in `~/.codex/config.toml`: in `captures/` it appears as
`NOTION_TOKEN = "<redacted>"`. It has since been moved to `env_vars`
(`results/scan.live.txt`). All five agents in section 1 allow it, and none requires the
indirection. The secret then travels with the file: dotfile repos, images, backups.

**5. Credential used by an agent not wired to it: high. REPRODUCED.** From
`results/trace.txt`:

```
unwired_nhi  high  fp:979b495122b7  coder_agent  coder_agent used a credential it is not wired to
```

From 09:53 on 15 November, ADK's `coder_agent` presented Codex's PAT instead of its own.
Its config still names `GITHUB_PAT_CODER`, so only the fingerprint on the wire shows the
swap. The rule checks a fingerprint only after it has been bound to a wired variable; it
cannot judge an unbound fingerprint against env-only wirings.

**6. One credential shared by three or more agents: medium.** This destroys attribution
rather than access: the audit log names one identity for all of them, and rotation breaks
them all at once. Only agents that present the credential count; delegators are covered by
risk 1. In the lab, Notion, Slack and Codex's PAT are each presented by two agents, so
`shared_nhi` does not fire.

**7. Over-broad tool allowlist on a credentialed server: medium.** `coder_agent`'s
`tool_filter` admits five GitHub tools, including `issue_write`. Omitting the filter
widens the agent to whatever the token permits, and no log distinguishes "could have
written" from "did write". ADK's `tool_filter` and Gemini's `includeTools`/`mcp.allowed`
are the controls; all default to open.

**8. Credential captured into an agent transcript: high.** Claude Code documents that a
credential a tool reads or prints is written to `projects/<project>/<session>.jsonl`, and
that these files are not encrypted at rest
([source](https://code.claude.com/docs/en/claude-directory)): the agent, working as
designed, turns a correctly stored secret into a plaintext one nobody audits.

**9. Long-lived PAT where a short-lived token would serve: medium.** Every risk above is
bounded by how long a leaked credential stays valid. OAuth mitigates it, at the cost of a
stable identity (section 2).

**10. Agent running on a person's credential: high. REPRODUCED.** The ADK agents call
Vertex AI as the lab owner's personal Google account, through user ADC. The audit log
confirms it: 4 `GenerateContent` entries on 15 November name that account, and none name
the service account. It is high because the agent inherits everything the person can
do, the refresh token sits in a plaintext JSON file without expiry, and the audit trail
cannot tell the agent from the human. The fix is a dedicated service account with only
`roles/aiplatform.user`, through attached credentials or impersonation, never a
downloaded key.

---

## Known limitations

- **Delegation is inferred, not recorded.** ADK does not export the target of
  `transfer_to_agent`; affected edges are marked `inferred`.
- **Stage 3 is never observed.** "The agent read the variable" is inferred from stage 2
  plus an observed call.
- **The proxy sees only what is routed through it**, never a stdio server's inherited
  environment.
- **Reconciled identities reach across days** for the 12 and 14 November rows (section 3).
- **Trace spans and proxy events are joined by agent and tool, not by call.** Both carry
  the JSON-RPC id, but `trace` does not yet match on it.
- **Cloud audit evidence is outside the graph.** The Vertex AI principal is confirmed from
  the audit log for 15 November, but `trace` does not ingest that log, so no edge in
  `results/` carries the GCP identity (section 3).
- **`.git` is not scanned**, so a secret deleted from the working tree but still in
  history is missed. History-walking scanners exist for exactly this. Of the 5,272 MB
  clone corpus, 1,122 MB was `.git`.
