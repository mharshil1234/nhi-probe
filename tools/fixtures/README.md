# Fixture redaction

`sanitize.py` turns a raw agent capture into the test fixtures under
`internal/adapter/testdata`. It is the only path by which raw lab data enters
the repository.

## What it does

Generic identifier patterns are replaced unconditionally and deterministically,
so repeated runs produce identical fixtures and cross-record links survive:

| Input | Becomes |
|---|---|
| UUIDs | `00000000-0000-4000-8000-00000000000N` |
| Codex `call_id`, `id`, `turn_id` | `call_fixtureN`, `id_fixtureN`, `turn_fixtureN` |
| Cloud Trace `spanId` / `parentSpanId` | zero-padded sequence, same width |
| Opaque account ids (`user-…`) | `user-fixture000000000000000` |
| Home directories | `/home/labuser` |
| Hex digests of 32+ chars | forty zeros |
| GCP project ids | `fixture-project-000000000000` |

Record types, status fields, agent names, tool names, MCP method names,
`server.address` and all timestamps are preserved — the adapters key on them,
and the delegation inference needs the original span timings.

Oversized payloads (`text` values, `gen_ai.tool.definitions`) are truncated to
220 characters with an explicit elision marker.

## Lab-specific literals

Account names, repository names and numeric account ids are **not** in this
script. They are supplied at run time through `--map`, a JSON object of
`{"literal": "replacement"}` ordered longest-first. That file is not committed,
because committing it would republish the identifiers the fixtures exist to
remove.

## Verification

Before writing, the output is scanned for ten credential patterns (GitHub
classic / fine-grained / OAuth, OpenAI, AWS, Google OAuth and API keys, JWTs,
bearer headers, authorization assignments), for residual identifiers, and for
every literal in the map. Any hit aborts the run and nothing is written.

## Reproducing the committed fixtures

```sh
python3 tools/fixtures/sanitize.py --kind codex \
    --in  <raw>/rollout-<id>.jsonl \
    --out internal/adapter/testdata/codex_session.jsonl \
    --map <local-map>.json \
    --keep 0,12,14,24,27,36,39

python3 tools/fixtures/sanitize.py --kind adk \
    --in  <raw>/adk_trace.json \
    --out internal/adapter/testdata/adk_trace.json \
    --map <local-map>.json
```

`--keep` selects the retained Codex records: the `session_meta`, one non-MCP
`exec` call with its output as a negative case, and the `get_me` and
`issue_write` MCP calls with theirs.
