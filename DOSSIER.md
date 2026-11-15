# DOSSIER — non-human identities in agent systems

An NHI (non-human identity) is a credential an agent uses instead of a person: an API key,
a token, a cloud login. This dossier answers five questions: where those credentials are
stored, how they get to a tool call, which logs prove they were used, how to recognise
them, and what goes wrong.

Every claim has a source link or points to redacted lab evidence in `captures/` and
`results/`. No full secret is in this repository. A credential is shown as a 12-character
SHA-256 fingerprint plus its first 4 and last 4 characters.

## The lab

Two real agents and four real credentials, captured over three days (12, 14 and 15
November).

- **Codex CLI** on my machine, connected to three MCP servers:
  - GitHub, remote over HTTP, token in `GITHUB_PERSONAL_ACCESS_TOKEN`
  - Notion, a local process, token written directly in the config file
  - Slack, a local process, token passed through from the shell as `SLACK_BOT_TOKEN`
- **Google ADK** with Gemini on Vertex AI. A `root_agent` hands work to three
  sub-agents:
  - `coder_agent`: GitHub over HTTP, with its own token, `GITHUB_PAT_CODER`
  - `notion_agent` and `slack_agent`: the same Notion and Slack servers Codex uses,
    started through the nhi-probe proxy

The proxy saw four different fingerprints, one per credential. That proves the two
GitHub tokens are different tokens.

| what | when |
|---|---|
| Codex session log | 12 November |
| ADK Cloud Trace exports | 14 November, plus five runs on 15 November |
| proxy captures of both agents | 15 November |

On 15 November every ADK tool call was recorded twice: once by Cloud Trace and once by
the proxy.

---

## 1. Where credentials live

**In short:** every agent keeps its MCP config in a plain text file. That file usually
names an environment variable, but it can also hold the secret itself.

### The two lab agents

**Codex CLI.** Config is `~/.codex/config.toml`, a plaintext TOML file (mode `0600` on
the lab machine). Codex has three ways to give an MCP server a credential, and the lab
used all three (`captures/codex_config.toml`, taken 15 November):

```toml
[mcp_servers.github]                          # 1. the NAME of an env var
url = "https://api.githubcopilot.com/mcp/"
bearer_token_env_var = "GITHUB_PERSONAL_ACCESS_TOKEN"

[mcp_servers.notion.env]                      # 2. the secret itself, in the file
NOTION_TOKEN = "<redacted>"

[mcp_servers.slack]                           # 3. names copied from the shell
env_vars = ["SLACK_BOT_TOKEN", "SLACK_TEAM_ID"]
```

After that capture, I moved Notion to option 3. `results/scan.live.txt`, a scan of the
live config, now shows no secret in the file.

Codex's own login is a second credential. By default it is a plaintext file,
`~/.codex/auth.json`. The `cli_auth_credentials_store` setting can move it to the OS
keyring. MCP OAuth tokens have their own setting, `mcp_oauth_credentials_store`, which
defaults to the keyring with a file fallback. The lab set neither, and `auth.json` exists
at mode `0600`. Sources: [Codex MCP](https://developers.openai.com/codex/mcp),
[Codex authentication](https://developers.openai.com/codex/auth).

**Google ADK.** The config is the agent's Python source (`captures/adk_coder_agent.py`):

```python
github_token = os.environ.get("GITHUB_PAT_CODER")
... StreamableHTTPConnectionParams(url=..., headers={"Authorization": f"Bearer {github_token}"})
```

Reading the source shows *which variable* is used, not its value. `tool_filter` limits
which tools the model can see ([ADK MCP tools](https://adk.dev/tools-custom/mcp-tools/)).

The calls to Gemini use a different credential: Google's **Application Default
Credentials** (ADC). I set ADC up with `gcloud auth application-default login`, so it is
my personal Google account, stored as plaintext JSON in
`~/.config/gcloud/application_default_credentials.json`. The audit log in section 3
confirms the calls came from that account, not from a service account. The project's
only service account, `multi-agent-runtime`, is not used.

### Three more well-known agents

**Claude Code.** MCP servers are listed in `~/.claude.json` and in a project's
`.mcp.json`, which can use `${VAR}`. Its own login is in the macOS Keychain on macOS, and
in plaintext at `~/.claude/.credentials.json` (mode `0600`) on Linux. Session transcripts
are not encrypted, so a secret a tool prints is saved in
`projects/<project>/<session>.jsonl` (risk 8). Sources:
[MCP](https://docs.claude.com/en/docs/claude-code/mcp),
[authentication](https://code.claude.com/docs/en/authentication),
[the .claude directory](https://code.claude.com/docs/en/claude-directory).

**Cursor.** `~/.cursor/mcp.json` or the project's `.cursor/mcp.json`. Local servers take
`env`, remote servers take `url` and `headers`, and both can use `${env:NAME}`
([Cursor MCP docs](https://cursor.com/docs/mcp)). Cursor does not document where it keeps
OAuth tokens. Its forum and one outside report say a SQLite file, `state.vscdb`, not the
keychain ([forum](https://forum.cursor.com/t/delete-oauth-tokens-when-an-mcp-is-uninstalled/120000),
[LayerX via VPN Central](https://vpncentral.com/?p=249476)). I have not verified this.

**Gemini CLI.** `~/.gemini/settings.json` or the project's `.gemini/settings.json`, under
`mcpServers`. Local servers take `env`, HTTP servers take `httpUrl` or `url` plus
`headers`. The documented example puts the token in a header: `"Bearer $GITHUB_MCP_PAT"`.
`includeTools` and `excludeTools` limit tools
([MCP server docs](https://github.com/google-gemini/gemini-cli/blob/main/docs/tools/mcp-server.md)).
MCP OAuth tokens go in the keychain, with a file fallback
([index.ts](https://github.com/google-gemini/gemini-cli/blob/main/packages/core/index.ts)).

### Summary

| agent | MCP config | how a credential is given | agent's own login stored as |
|---|---|---|---|
| Codex CLI | `~/.codex/config.toml` | env var name, names from the shell, or the value | plaintext `auth.json` by default; keyring optional |
| Google ADK | agent Python source | `os.environ` read into a header | ADC user credential, plaintext JSON |
| Claude Code | `~/.claude.json`, `.mcp.json` | `env`, `headers`, `${VAR}` | macOS Keychain; plaintext on Linux |
| Cursor | `~/.cursor/mcp.json` | `env`, `headers`, `${env:NAME}` | SQLite `state.vscdb` (outside report) |
| Gemini CLI | `~/.gemini/settings.json` | `env`, `headers` | keychain, file fallback |

**The pattern:** all five keep the MCP config in plaintext, and all five accept a secret
written straight into it. Keychains protect some agents' *own* login, never the MCP
credentials you write.

### Four levels of knowing

| level | what you know | how you learn it |
|---|---|---|
| 1 | the agent is wired to *some* credential | read the config |
| 2 | *which env var* holds it | read the config |
| 3 | the process actually read the variable | watch the process at runtime |
| 4 | *which exact secret* was sent | fingerprint it on the call |

`nhi-probe scan` stops at level 2 and never reads the environment. It reaches level 4
only when the config holds the secret itself, as Notion's did. In that case the finding is
that the secret is sitting in a plaintext file. (The committed capture has `<redacted>`
in place of the value, so `results/scan.txt` shows only the name.)

Why level 2 is not enough: in the lab, opening Codex in a terminal without the exports
made GitHub and Slack fail while Notion worked. **The same config gives different
credentials in different shells.** A config also cannot tell a read-only token from an
admin token: both are just a variable name.

---

## 2. How credentials reach a call

**In short:** five routes. Only one of them, a header on a remote server, puts the
credential where a network proxy can see it.

1. **Env at launch (local stdio servers).** The agent starts the server with the token in
   its environment. The token never appears in the MCP messages. Notion and Slack work
   this way, as do the `env` blocks of Claude Code, Cursor and Gemini CLI. In the lab the
   proxy *is* the started process, so `-include-env` lets it fingerprint that environment.
2. **Headers on remote MCP (Streamable HTTP).** The token is an `Authorization: Bearer`
   header on every request. ADK builds it in code; Codex builds it from
   `bearer_token_env_var`. This is the only route where the token is visible in transit.
3. **OAuth from the MCP auth flow.** The agent logs in and stores a short-lived token
   (in the keychains above). A fingerprint then identifies one token's lifetime, not a
   permanent identity.
4. **Cloud roles (IAM).** The agent holds no secret; the platform gives it an identity.
   On AWS Bedrock, an agent's action group is a Lambda function. A resource-based policy
   lets the agent invoke it ([Bedrock action groups](https://docs.aws.amazon.com/bedrock/latest/userguide/agents-lambda.html)),
   and the function then acts with its own IAM execution role
   ([Lambda execution role](https://docs.aws.amazon.com/lambda/latest/dg/lambda-intro-execution-role.html)).
   The credential is the role, so no secret appears anywhere in the agent.
   In the lab, Vertex AI calls get their identity from ADC. There is nothing to scan, so
   the only proof is the provider's audit log, and in the lab it names a person, not a
   workload (risk 10).
5. **Delegation across agents.** `root_agent` hands off to `coder_agent`, and
   `coder_agent` calls GitHub with `GITHUB_PAT_CODER`. `root_agent` never had the token,
   but it caused the call. `results/trace.txt` shows this as the path
   `root_agent > coder_agent > mcp:github/issue_write`. Hand-offs also chain sideways: ADK
   keeps the last agent that got a hand-off active, so on 15 November the Slack calls
   went `root_agent > coder_agent > notion_agent > slack_agent`.

---

## 3. What leaves a trace

**In short:** no single source has the whole story. The logs know *which agent and which
tool*; only the proxy knows *which credential*; nothing records *who delegated to whom*.

| source | proves | misses |
|---|---|---|
| Codex session log | which tool, which server, when, which session | the credential; any parent or delegation |
| Cloud Trace (ADK) | which agent called which tool, exact timing | who a hand-off went to; the MCP address; the credential |
| nhi-probe proxy | which exact credential was sent | anything not routed through it; which agent (it is told) |
| Cloud Audit Log | which Google identity made the model calls | which ADK agent; anything about MCP |

**Codex session log.** File: `~/.codex/sessions/YYYY/MM/DD/rollout-*.jsonl`. An MCP call
is a `custom_tool_call` named `exec` whose input contains code like
`tools.mcp__github__issue_write(...)`. A call and its result share a `call_id`
(`captures/codex_session.jsonl`). I ran every detector over the real log and found no
token. So Codex's credential use is always **implicit**: we know the call happened, and
take the credential from the config for that agent and that server.

**Cloud Trace (ADK).** The export uses the v1 format (`name` and `labels`). The span tree:

- `POST /run_sse` → `invoke_workflow`
  - `invoke_agent root_agent` → `generate_content`, `execute_tool transfer_to_agent`
  - `invoke_agent coder_agent` (a *sibling* of root_agent, not its child) → MCP
    `initialize`, `tools/list`, `execute_tool issue_write` → `MCP send tools/call`

The big gap: **the `transfer_to_agent` span does not say who the hand-off went to.** So
nhi-probe infers it from timing. For each `invoke_agent`, it finds the earlier agent
whose `transfer_to_agent` ended just before this one started. In the four hand-offs in
the lab, that gap was 5–13 ms. Every edge built this way is marked `inferred`. With
agents running in parallel, the rule could guess wrong. The MCP spans also carry no
credential, and their only address is the local ADK web server, `127.0.0.1:8000`.

**The proxy.** `nhi-probe proxy` writes one event per `tools/call`, with the fingerprint
of every credential it finds in headers, arguments and (if asked) the environment. The
lab captures (`captures/proxy_adk*.jsonl`, `captures/proxy_codex_*.jsonl`) hold 25 calls
on 15 November: 14 from ADK and 11 from Codex, across all three servers, including three
Slack messages posted. It is the only source that tells the two GitHub tokens apart:
`fp:979b495122b7` is Codex's and `fp:a67b34875d4a` is `coder_agent`'s.

**Cloud Audit Log.** The Vertex AI Data Access log had 4 `GenerateContent` entries on
15 November, all from my personal account. I had to turn Data Access logging on first; an
earlier query found nothing. The raw export is not in the repo because it names that
account, and `trace` does not read it yet.

### Joining the sources

The proxy says `fp:a67b34875d4a`; the config says `env:GITHUB_PAT_CODER`. They might be
the same token, but nothing proves it, because `scan` never reads the value. So `trace`
links them only when it is unambiguous: **exactly one fingerprint and exactly one config
entry for that agent and that server.** If there are two of either, it refuses to link,
because a wrong link is worse than none.

In the lab, the link holds for Codex's GitHub token, Notion and Slack. It is refused for
`GITHUB_PAT_CODER`, because `coder_agent` sent two different GitHub tokens: its own until
09:35, then Codex's from 09:53 (risk 5). The 12 and 14 November rows have no fingerprint
of their own, so they borrow the 15 November one and are marked `inferred`.

---

## 4. Signatures

All rows are implemented in `internal/detect`, and the regexes below are the ones the
code uses. Every match must also start at the beginning of a word. That check is done in
Go code rather than with `\b` in the regex, which made matching 4× slower (SCALING.md,
bottleneck 2).

| provider | prefix | regex | read-only check |
|---|---|---|---|
| GitHub ([formats](https://github.blog/engineering/platform-security/behind-githubs-new-authentication-token-formats/)) | `ghp_` `gho_` `ghu_` `ghs_` `ghr_` `github_pat_` | `gh[pousr]_[A-Za-z0-9]{30,}\b\|github_pat_[A-Za-z0-9_]{20,}` | [`GET api.github.com/user`](https://docs.github.com/en/rest/users/users#get-the-authenticated-user) |
| OpenAI | `sk-`, `sk-proj-` | `sk-(?:proj-[A-Za-z0-9_-]{20,}\|[A-Za-z0-9]{32,}\b)` | [`GET /v1/models`](https://platform.openai.com/docs/api-reference/models/list) |
| Anthropic | `sk-ant-` | `sk-ant-[A-Za-z0-9_-]{20,}` | [`GET /v1/models`](https://docs.anthropic.com/en/api/models-list) |
| AWS access key | `AKIA` | `AKIA[A-Z0-9]{16}\b` | [`sts:GetCallerIdentity`](https://docs.aws.amazon.com/STS/latest/APIReference/API_GetCallerIdentity.html) |
| Google API key | `AIza` | `AIza[0-9A-Za-z_-]{35}` | [`GET generativelanguage…/v1/models`](https://ai.google.dev/api/models) |
| Slack ([types](https://api.slack.com/concepts/token-types)) | `xoxb-` `xoxa-` `xoxp-` `xoxr-` `xoxs-` | `xox[baprs]-[A-Za-z0-9-]{10,}` | [`POST auth.test`](https://api.slack.com/methods/auth.test) |
| Notion ([ntn_ since 2024-09-25](https://developers.notion.com/changelog)) | `ntn_`, older `secret_` | `ntn_[A-Za-z0-9]{30,}\|secret_[A-Za-z0-9]{32,}\b` | [`GET /v1/users/me`](https://developers.notion.com/reference/get-self) |
| Google service account | — (JSON file) | `type == "service_account"` with a `private_key_id` | — (used to sign locally, never sent) |
| Azure OpenAI | — (by context) | env name has `AZURE_OPENAI`/`AZURE_AI`/`FOUNDRY`, or host `*.openai.azure.com` | control plane only |
| Entra client secret | — (by context) | env name has `CLIENT_SECRET` and one of `AZURE`/`ENTRA`/`AAD`/`MSAL` | `login.microsoftonline.com` token endpoint |
| Azure storage key | — (by context) | env name has `STORAGE`+`KEY`, or host `*.{blob,file,queue,table}.core.windows.net` | control plane only |

Notes:

- Slack's `auth.test` is a POST but only reads; Slack has no GET version.
- Azure keys have no prefix, so they are recognised from the env var name or host around
  them. A bare Azure key with no context is missed.
- **nhi-probe never calls these endpoints.** A scanner that checks keys automatically
  becomes a tool for testing stolen keys.

**Precision, measured.** The first version of the patterns had a **50% false-positive
rate** on 10.3 GiB of real files: half the matches started in the middle of a word. With
the word-start check, the same files give 5 findings, all real.
`TestMatchRejectsWordInteriorMatches` keeps it that way.

---

## 5. Risks

Severity is based on how much damage the credential can do and how hard misuse is to
spot. Six of the ten are reproduced in the lab.

**1. Token passthrough across agents: high. REPRODUCED.** An agent with no credential
makes another agent spend one. From `results/trace.txt`:

```
token_passthrough  high  env:GITHUB_PAT_CODER  root_agent                           credential reached through 1 delegating agent(s) that are not wired to it
token_passthrough  high  fp:383105a92102       coder_agent,root_agent               credential reached through 2 delegating agent(s) that are not wired to it
token_passthrough  high  fp:7c32ae926d88       coder_agent,notion_agent,root_agent  credential reached through 3 delegating agent(s) that are not wired to it
```

`root_agent` talks to the user, so it is the one most exposed to a malicious prompt. A
prompt injected there can reach GitHub, Notion and Slack using tokens `root_agent` never
holds.

**2. Credential wired but never used: low. REPRODUCED.** From
`results/trace.codex-nov12-only.txt`, Codex's 12 November log on its own:

```
unused_nhi  low  env:NOTION_TOKEN     codex  wired to codex but never observed in use
unused_nhi  low  env:SLACK_BOT_TOKEN  codex  wired to codex but never observed in use
```

Removing an unused credential is cheap and safe. But the lab also shows the weakness: the
15 November captures show both in use, and the full run in `results/trace.txt` no longer
flags them. "Not used" only means "not used while we were watching".

**3. Credential in shell history: high. REPRODUCED.** During setup I exported a GitHub
token on the command line, and fish saved it in `~/.local/share/fish/fish_history`. That
file is plaintext and no config scanner reads it. The token was revoked and the history
cleaned. Moving a secret out of the config into an env var just moves it into the shell.

**4. Secret written in a plaintext config: high. REPRODUCED.** Codex's Notion token was
written directly in `~/.codex/config.toml` (in `captures/` it is
`NOTION_TOKEN = "<redacted>"`). It has since moved to `env_vars`
(`results/scan.live.txt`). All five agents in section 1 allow this. The secret then goes
wherever the file goes: dotfile repos, images, backups.

**5. Credential used by an agent not wired to it: high. REPRODUCED.** From
`results/trace.txt`:

```
unwired_nhi  high  fp:979b495122b7  coder_agent  coder_agent used a credential it is not wired to
```

From 09:53 on 15 November, `coder_agent` sent Codex's GitHub token instead of its own.
Its config still says `GITHUB_PAT_CODER`, so only the fingerprint on the wire shows the
swap.

**6. One credential shared by three or more agents: medium.** Every agent shows up as the
same identity in the audit log, and rotating the token breaks all of them at once. Only
agents that actually send the credential count; agents that just delegate are risk 1. In
the lab, each shared credential is sent by two agents, so `shared_nhi` does not fire.

**7. Too many tools allowed on a credentialed server: medium.** `coder_agent`'s
`tool_filter` allows five GitHub tools, including `issue_write`. Without the filter, the
agent can do anything the token allows. ADK's `tool_filter` and Gemini's `includeTools`
are the controls, and both are open by default.

**8. Credential saved into an agent transcript: high.** Claude Code documents that a
secret a tool reads or prints is saved in `projects/<project>/<session>.jsonl`, and that
these files are not encrypted
([source](https://code.claude.com/docs/en/claude-directory)). A secret stored correctly
becomes a plaintext copy nobody checks.

**9. Long-lived token where a short-lived one would do: medium.** Every risk above gets
worse the longer a leaked token stays valid. OAuth tokens expire, but then a fingerprint
no longer identifies a stable identity (section 2).

**10. Agent running on a person's account: high. REPRODUCED.** The ADK agents call
Vertex AI as my personal Google account, through ADC. The audit log shows 4
`GenerateContent` calls on 15 November from that account and none from a service
account. The agent can do everything I can, the refresh token sits in a plaintext file
with no expiry, and the log cannot tell the agent from me. The fix is a service account
with only `roles/aiplatform.user`, attached or impersonated, never a downloaded key.

---

## Known limitations

- **Delegation is guessed from timing.** ADK does not record the target of a hand-off.
  Those edges are marked `inferred`.
- **Level 3 is never observed.** "The agent read the variable" is assumed from the config
  plus an observed call.
- **The proxy sees only traffic sent through it.**
- **Old rows borrow a later fingerprint.** The 12 and 14 November rows use the
  15 November one (section 3).
- **Trace spans and proxy events are matched by agent and tool, not by call id.** Both
  carry the JSON-RPC id, but `trace` does not use it yet.
- **The audit log is not in the graph.** `trace` does not read it, so no edge in
  `results/` carries the Google identity.
- **`.git` is not scanned**, so a secret deleted from the files but still in git history
  is missed. Of the 5,272 MB of cloned repos, 1,122 MB was `.git`.
