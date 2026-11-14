#!/usr/bin/env python3
"""Redact a raw agent capture into a test fixture.

Generic identifier patterns are scrubbed unconditionally. Lab-specific literals
(account names, repository names, numeric account ids) are supplied through
--map so that this tool carries no personal data of its own.

    sanitize.py --kind codex --in RAW.jsonl --out testdata/codex_session.jsonl \\
                --map local_map.json --keep 0,12,14,24,27,36,39

The map file is a JSON object of {"literal": "replacement"}. It is deliberately
not committed; see README.md.
"""

import argparse
import json
import os
import re
import sys

UUID = r"\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b"
MAXTEXT = 220

SECRET_PATTERNS = {
    "github classic": r"ghp_[A-Za-z0-9]{20,}",
    "github fine-grained": r"github_pat_[A-Za-z0-9_]{20,}",
    "github oauth": r"gho_[A-Za-z0-9]{20,}",
    "openai": r"sk-[A-Za-z0-9]{20,}",
    "aws access key": r"AKIA[0-9A-Z]{16}",
    "google oauth": r"ya29\.[A-Za-z0-9_-]{20,}",
    "google api key": r"AIza[0-9A-Za-z_-]{35}",
    "jwt": r"eyJ[A-Za-z0-9_-]{20,}",
    "bearer header": r"[Bb]earer\s+[A-Za-z0-9._-]{20,}",
    "authorization": r"(?i)authorization\W{1,4}\S{20,}",
}

RESIDUAL_PATTERNS = {
    "unscrubbed home path": r"/home/(?!labuser)",
    "opaque account id": r"user-(?!fixture)[A-Za-z0-9]{20,}",
    "unreplaced uuid": r"\b(?!00000000-0000-4000-8000)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b",
    "long hex digest": r"\b(?!0{32,})[0-9a-f]{32,}\b",
}

NEVER_SCRUB = {
    "type", "status", "name", "originator", "source", "thread_source",
    "model_provider", "history_mode", "cli_version",
}
ID_FIELDS = {"call_id": "call_fixture", "id": "id_fixture",
             "turn_id": "turn_fixture", "window_id": "win_fixture"}


class Scrubber:
    def __init__(self, literals):
        self.literals = literals
        self.ids = {}
        self.counts = {}

    def stable(self, real, kind):
        if real not in self.ids:
            self.counts[kind] = self.counts.get(kind, 0) + 1
            n = self.counts[kind]
            if kind == "uuid":
                self.ids[real] = f"00000000-0000-4000-8000-{n:012d}"
            elif kind == "einv":
                self.ids[real] = f"e-00000000-0000-4000-8000-{n:012d}"
            elif kind == "span":
                self.ids[real] = str(n).rjust(len(str(real)), "0")
            else:
                self.ids[real] = f"{kind}{n:016d}"
        return self.ids[real]

    def text(self, s):
        s = re.sub(r"user-[A-Za-z0-9]{20,}", "user-fixture000000000000000", s)
        s = re.sub(UUID, lambda m: self.stable(m.group(0), "uuid"), s)
        s = re.sub(r"/home/[A-Za-z0-9_.-]+", "/home/labuser", s)
        for literal, replacement in self.literals.items():
            s = re.sub(re.escape(literal), replacement, s, flags=re.IGNORECASE)
        return re.sub(r"\b[0-9a-f]{32,}\b", "0" * 40, s)

    def walk(self, node, key=""):
        if isinstance(node, dict):
            return {k: self.walk(v, k) for k, v in node.items()}
        if isinstance(node, list):
            return [self.walk(v, key) for v in node]
        if not isinstance(node, str):
            return node
        if key in NEVER_SCRUB:
            return node
        if key in ID_FIELDS:
            return self.stable(node, ID_FIELDS[key])
        out = self.text(node)
        if key == "text" and len(out) > MAXTEXT:
            out = out[:MAXTEXT] + " ...[output elided for fixture]"
        return out


def sanitize_codex(raw, scrubber, keep):
    records = [json.loads(line) for line in open(raw, encoding="utf-8", errors="replace")]
    out = []
    for index in keep:
        record = dict(records[index])
        payload = dict(record["payload"])
        payload.pop("base_instructions", None)
        record["payload"] = scrubber.walk(payload)
        record.pop("metadata", None)
        out.append(record)
    return "\n".join(json.dumps(r, separators=(",", ":")) for r in out) + "\n"


def sanitize_adk(raw, scrubber, _keep):
    document = json.load(open(raw, encoding="utf-8"))
    spans = []
    for span in document["spans"]:
        copy = dict(span)
        copy["spanId"] = scrubber.stable(span["spanId"], "span")
        if span.get("parentSpanId"):
            copy["parentSpanId"] = scrubber.stable(span["parentSpanId"], "span")
        labels = {}
        for key, value in (span.get("labels") or {}).items():
            if key == "gen_ai.tool.definitions" and isinstance(value, str) and len(value) > MAXTEXT:
                value = value[:MAXTEXT] + " ...[tool definitions elided for fixture]"
            elif key == "gcp.project_id":
                value = "fixture-project-000000000000"
            elif key == "gcp.vertex.agent.invocation_id":
                value = scrubber.stable(value, "einv")
            elif key in ("gcp.vertex.agent.event_id", "gen_ai.conversation.id"):
                value = scrubber.stable(value, "uuid")
            elif key == "gen_ai.tool.call.id":
                value = scrubber.stable(value, "call_")
            elif isinstance(value, str):
                value = scrubber.text(value)
            labels[key] = value
        copy["labels"] = labels
        spans.append(copy)
    return json.dumps({"projectId": "fixture-project-000000000000",
                       "traceId": "0" * 32, "spans": spans}, indent=1) + "\n"


def verify(text, literals):
    failures = {}
    for label, pattern in {**SECRET_PATTERNS, **RESIDUAL_PATTERNS}.items():
        hits = len(re.findall(pattern, text))
        if hits:
            failures[label] = hits
    for literal in literals:
        hits = len(re.findall(re.escape(literal), text, flags=re.IGNORECASE))
        if hits:
            failures[f"literal from map ({len(literal)} chars)"] = hits
    return failures


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--kind", choices=("codex", "adk"), required=True)
    parser.add_argument("--in", dest="raw", required=True)
    parser.add_argument("--out", required=True)
    parser.add_argument("--map")
    parser.add_argument("--keep", default="")
    args = parser.parse_args()

    literals = json.load(open(args.map, encoding="utf-8")) if args.map else {}
    keep = [int(x) for x in args.keep.split(",") if x.strip()]
    scrubber = Scrubber(literals)

    build = sanitize_codex if args.kind == "codex" else sanitize_adk
    text = build(args.raw, scrubber, keep)

    failures = verify(text, literals)
    if failures:
        print(f"REFUSING TO WRITE - residual sensitive data: {failures}", file=sys.stderr)
        return 1

    os.makedirs(os.path.dirname(args.out) or ".", exist_ok=True)
    with open(args.out, "w", encoding="utf-8") as handle:
        handle.write(text)
    print(f"wrote {args.out} ({len(text)} bytes, {len(scrubber.ids)} identifiers replaced)")
    print("verification: no secret patterns, no residual identifiers, no mapped literals")
    return 0


if __name__ == "__main__":
    sys.exit(main())
