# DOSSIER — non-human identities in agent systems

Every claim is backed by a source link or by redacted evidence from the lab in `captures/`
and `results/`. No full secret appears in this repository: credentials are written as a
12-hex SHA-256 fingerprint plus a first-4/last-4 mask.

**The lab.** Two real agents, four lab credentials, one agent-to-agent hop. The proxy
captures from 15 November show four distinct fingerprints, one per credential, so the
two GitHub PATs are proven to be different tokens. The evidence spans three days:

- Codex session log: 12 November
- ADK Cloud Trace export: 14 November
- proxy captures of both agents: 15 November

- **Codex CLI** on this machine, wired to three MCP servers, one per Codex attachment
  mechanism:
  - GitHub, remote over Streamable HTTP, `GITHUB_PERSONAL_ACCESS_TOKEN`
  - Notion, stdio, with a literal `NOTION_TOKEN`
  - Slack, stdio, forwarding `SLACK_BOT_TOKEN`
- **Google ADK** with Gemini on Vertex AI: a `root_agent` that hands off to a
  `coder_agent`. The `coder_agent` calls the same GitHub MCP server with a separate PAT,
  `GITHUB_PAT_CODER`.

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

**Cursor.** `~/.cursor/mcp.json` (global) or `.cursor/mcp.json` (project, which wins on a
name collision). stdio servers take an `env` map; remote servers take `url` and `headers`.
`${env:NAME}` interpolation works in `command`, `args`, `env`, `url`, `headers` and OAuth
`auth` values ([Cursor MCP docs](https://cursor.com/docs/mcp)). Cursor documents nowhere
where its own session and MCP OAuth tokens are kept. Its forum and third-party research
place them in the SQLite store
`User/globalStorage/state.vscdb`, not in the OS keychain
([Cursor forum](https://forum.cursor.com/t/delete-oauth-tokens-when-an-mcp-is-uninstalled/120000),
[LayerX via VPN Central](https://vpncentral.com/?p=249476)). That claim is unverified
here.

**Gemini CLI.** `~/.gemini/settings.json` or `.gemini/settings.json`, under
`mcpServers`. stdio servers take `command`, `args`, `env`; HTTP servers take `httpUrl` or
`url` plus `headers`. The documented example puts the credential in a header value,
`"Authorization": "Bearer $GITHUB_MCP_PAT"`. `includeTools`/`excludeTools` and
`mcp.allowed` restrict tools and servers
([MCP server docs](https://github.com/google-gemini/gemini-cli/blob/main/docs/tools/mcp-server.md)).
MCP OAuth tokens go through a keychain token store that falls back to a file
(`KeychainTokenStorage` is exported from `packages/core`,
[index.ts](https://github.com/google-gemini/gemini-cli/blob/main/packages/core/index.ts)).
The file backend's lack of locking is an open bug
([#29054](https://github.com/google-gemini/gemini-cli/issues/29054)).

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
does. Then the finding is that the secret is already in a plaintext file.

Two of Codex's mechanisms take their value from the shell that launched it. This was
observed in the lab: opening Codex in a terminal without the exports, the GitHub and
Slack servers fail to connect while Notion works. **The same config produces different
credential wiring in different shells.** So a config review cannot say which token was
used (only a fingerprint can), nor how much it can do: a read-only fine-grained PAT and
a classic `repo` + `admin:org` token read identically by name.

---

## 2. How credentials reach a call

**MCP server env at launch (stdio).** The client spawns the server and passes the
credential in the child's environment. It never appears in the protocol, so a proxy on the
stdio stream sees `tools/call` frames with no credential in them. That is Notion and
Slack in the lab; it is also the `env` maps of Claude Code, Cursor and Gemini CLI.

**Headers on remote MCP (Streamable HTTP).** The credential is an `Authorization: Bearer`
header on every request: ADK builds it explicitly, and Codex derives it from
`bearer_token_env_var`. This is the only path on which the credential is observable in
transit, so it is the only one where stage 4 is reachable without touching the host.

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
the tool exists to give.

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
   this one starts. Such edges are marked `inferred` and sourced `adk-trace-inferred`. In
   the lab sample the transfer ends 13ms before `coder_agent` starts. That is n=1, and
   with concurrent siblings the rule would be ambiguous.
2. **The MCP endpoint and the credential.** `server.address` is `127.0.0.1:8000`, the
   local ADK web server, and the MCP spans carry no address and no credential label.

### The MCP proxy

`nhi-probe proxy` emits one event per `tools/call`. It is the only source that sees a
credential, recording the fingerprint of every one it finds in headers, arguments and
(opt-in) the environment. Evidence: `captures/proxy_adk.jsonl` and
`captures/proxy_codex_{github,notion,slack}.jsonl`. These record 13 `tools/call` events on
15 November: 2 from `coder_agent` against GitHub, and 11 from Codex across all three
servers, including two Slack `slack_post_message` writes.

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

In the lab, the fingerprints come from 15 November and the delegation chain from the
14 November trace. The `root_agent` row therefore carries `fp:a67b34875d4a` by
inference across days and is labelled `inferred`. It is correct only if the same PAT
was exported on both days.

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

Severity is judged on blast radius and detectability. Five of the ten are reproduced in
the lab.

**1. Token passthrough across a delegation hop: high. REPRODUCED.** An agent that holds no
credential causes another agent's credential to be spent. From `results/trace.txt`:

```
token_passthrough  high  fp:a67b34875d4a  root_agent  credential reached through 1 delegating agent(s) that are not wired to it
```

Auditing which process reads which variable shows only `coder_agent`, but the effective
privilege boundary is `root_agent`, the agent facing untrusted input. A prompt injected
into `root_agent` reaches GitHub through a credential it cannot read. The rule fires only
for delegating agents that are not themselves wired to the credential.

**2. Credential wired but never used: low. REPRODUCED.** From `results/trace.logs-only.txt`,
which is the lab seen through its logs alone, without the proxy:

```
unused_nhi  low  env:NOTION_TOKEN     codex  wired to codex but never observed in use
unused_nhi  low  env:SLACK_BOT_TOKEN  codex  wired to codex but never observed in use
```

It is the cheapest true positive in credential hygiene and is safe to remediate. The lab
also reproduced its main weakness. Adding the 15 November proxy captures shows both
credentials in use: Notion once, Slack eight times. The rule then rightly clears them in
`results/trace.txt`. Absence of use is only absence in the observed window.

**3. Credential in shell history: high. REPRODUCED.** Exporting a GitHub token on the
command line during lab setup wrote it to `~/.local/share/fish/fish_history`. That file
is plaintext, outside every agent's config, and no config scanner looks there. The token
was revoked and the history cleaned. The env-var indirection every agent recommends moves
the secret from the config to the shell, and the shell persists it.

**4. Literal secret in a plaintext config: high. REPRODUCED.** Codex's Notion server held
its token as a literal `env` value in `~/.codex/config.toml`: in `captures/` it appears as
`NOTION_TOKEN = "<redacted>"`. It has since been moved to `env_vars`
(`results/scan.live.txt`). All five agents in section 1 permit this in the same
field that could hold an indirection, and none requires the indirection. The secret
inherits the file's lifetime and distribution: dotfile repos, images, backups.

**5. Credential observed in use but absent from every config: high.** The inventory is
wrong: either a config path was missed or the credential was injected at runtime, which
`env_vars` passthrough makes easy. The rule (`unwired_nhi`) does not fire when scan holds
no fingerprinted wirings; without that guard it flagged every proxy event.

**6. One credential shared by three or more agents: medium.** This destroys attribution
rather than access: the audit log names one identity for all of them, and rotation breaks
them all at once. The lab's two separate PATs keep `shared_nhi` from firing.

**7. Over-broad tool allowlist on a credentialed server: medium.** `coder_agent`'s
`tool_filter` admits five GitHub tools, including `issue_write`. Omitting the filter
widens the agent to whatever the token permits, and no log distinguishes "could have
written" from "did write". ADK's `tool_filter` and Gemini's `includeTools`/`mcp.allowed`
are the controls; all default to open.

**8. Credential captured into an agent transcript: high.** Claude Code documents that a
credential a tool reads or prints is written to `projects/<project>/<session>.jsonl`, and
that these files are not encrypted at rest
([source](https://code.claude.com/docs/en/claude-directory)). A correctly stored secret
becomes a plaintext one, in a directory nobody audits, by the agent working as designed.

**9. Long-lived PAT where a short-lived token would serve: medium.** It multiplies every
risk above, because each is bounded by how long a leaked credential stays valid. OAuth is
the mitigation, at the cost of a stable identity across sessions (section 2).

**10. Agent running on a person's credential: high. REPRODUCED.** The ADK agents call
Vertex AI as the lab owner's personal Google account, through user ADC. The audit log
confirms it: 4 `GenerateContent` entries on 15 November name that account, and none name
the service account. It is high for three reasons:

- The agent inherits everything the person can do in every project, not one role.
- The refresh token sits in a plaintext JSON file and does not expire on its own.
- The audit trail attributes the agent's actions to a human, so the two cannot be told
  apart afterwards.

The fix is to run the agent as a dedicated service account with only
`roles/aiplatform.user`, through attached credentials or impersonation rather than a
downloaded key.

---

## Known limitations

- **Delegation is inferred, not recorded.** ADK does not export the target of
  `transfer_to_agent`; affected edges are marked `inferred`.
- **Stage 3 is never observed.** "The agent read the variable" is inferred from stage 2
  plus an observed call.
- **The proxy sees only what is routed through it**, never a stdio server's inherited
  environment.
- **Reconciled identities in `results/` reach across days**: fingerprints from 15
  November are bound to rows from the 12 and 14 November logs (section 3).
- **No Cloud Trace export of the 15 November ADK run is confirmed.** The delegation chain
  comes from the 14 November trace, so it cannot be joined to the 15 November proxy
  events on JSON-RPC id.
- **Cloud audit evidence is outside the graph.** The Vertex AI principal is confirmed from
  the audit log for 15 November, but `trace` does not ingest that log, so no edge in
  `results/` carries the GCP identity (section 3).
- **`.git` is not scanned**, so a secret deleted from the working tree but still in
  history is missed. History-walking scanners exist for exactly this. Of the 5,272 MB
  clone corpus, 1,122 MB was `.git`.
