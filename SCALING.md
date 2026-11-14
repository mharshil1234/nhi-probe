# Scaling

All load comes from real sources: cloned public repositories and this machine's own
files for `scan`, a real local MCP server for `proxy`, and the two real lab captures
(one Codex CLI rollout, one ADK Cloud Trace) replayed with rewritten session ids for
`trace`. Hardware: 18 logical CPUs, 15 GiB RAM, NVMe, Linux 7.1.3.

Every number below was produced by the committed code. `peak RSS` is `VmHWM` read
from `/proc/self/status` at the end of the run, so it is the true high-water mark of
the process, not a sampled heap figure.

## scan

Corpus: **5,272 MB of cloned public repositories** — linux, tensorflow, elasticsearch,
kubernetes, grafana, go, moby, prometheus, terraform and ansible, cloned with
`--depth 1 --single-branch --no-tags` — plus this machine's Go module cache,
`/usr/share` and `/usr/include`.

Of the clone corpus, 1,122 MB is `.git`, which the walker skips, so about 4.1 GB of the
clones is scanned text. That skip is a deliberate limitation rather than an optimization,
and it is recorded as one in DOSSIER.md: a credential that was committed and later
deleted from the working tree still lives in git objects, which is why history-walking
scanners like gitleaks and trufflehog find secrets that nhi-probe does not.

The clones live on tmpfs and the machine directories on NVMe, so the run spans both.
These figures therefore measure CPU and memory-bandwidth throughput more than cold disk
I/O; a first pass against cold NVMe would be slower.

Walked **651,878 files** across the four roots and scanned **522,903** of them,
totalling **4.42 GiB of text**. The gap between 10.3 GiB of input and 4.42 GiB scanned is
`.git` (1,122 MB), binaries, and skipped extensions — a large share of `/usr/share` is
icons, images and locale data. Throughput below is quoted against scanned text, which is
the honest denominator for the detector work.

| workers | wall | files/s | MB/s of scanned text | speedup | peak RSS |
|--------:|-----:|--------:|---------------------:|--------:|---------:|
| 1  |  1m 48.4s | 4,825 |  41.8 | 1.00x | 21 MiB |
| 2  |  1m 15.0s | 6,973 |  60.4 | 1.45x | 24 MiB |
| 4  |  1m 01.3s | 8,525 |  73.8 | 1.77x | 27 MiB |
| 8  |     53.5s | 9,772 |  84.6 | 2.03x | 29 MiB |
| 16 |     41.4s | 12,631 | 109.3 | 2.62x | 63 MiB |

Output is byte-identical at 2, 4, 8 and 16 workers against the 1-worker run, and all five
passes walked exactly the same 651,878 files.

Scaling is 2.62x across a 16x worker increase. The CPU profile of the 16-worker run
(`-cpuprofile`) shows why that is the right answer rather than a disappointing one:

```
detect.(*Registry).Match      60.84% cum
regexp.(*Regexp).find         37.96% cum
internal/stringslite.Index    15.53% cum
syscall.Syscall6               4.47% cum
```

The run is bound in regex matching, not in I/O or coordination — `Syscall6` is 4.47%. The
15.53% in `stringslite.Index` is the literal-prefix scan doing its job, jumping between
candidate positions instead of running the NFA at every offset, which is exactly what
bottleneck 2 below was about preserving. What remains is irreducible detector work across
522,903 files, and at 16 workers the machine has 18 logical CPUs against 16 scan workers
plus the walker, so the last doubling has little headroom left.

## proxy

Upstream is `tools/mcpstub`, a local concurrent MCP server over Streamable HTTP that
answers `initialize`, `tools/list` and `tools/call`. The load generator
(`tools/loadtest`) measures the same payload directly against the upstream and then
through the proxy, so the reported figure is the *added* cost of the proxy hop.

At the required 1,000 concurrent `tools/call` requests (20,000 requests per target):

| | p50 | p90 | p99 | mean | throughput |
|---|----:|----:|----:|-----:|-----------:|
| direct  |  0.396ms |  36.696ms |  81.524ms | 11.167ms | 85,343 req/s |
| proxied | 25.383ms |  61.480ms | 119.462ms | 30.350ms | 32,059 req/s |
| **added** | **+24.987ms** | **+24.783ms** | **+37.937ms** | +19.183ms | |

That p50 is almost entirely queueing, not proxy work. With 1,000 requests in flight at
32,059 req/s, Little's Law puts mean latency at 1000/32059 = 31.2ms, which is what the
mean measures; the direct case likewise sits at 1000/85343 = 11.7ms against a measured
11.2ms. The queue depth, not the per-request cost, dominates both columns.

The per-hop cost is therefore measured separately at low concurrency:

| concurrency | added p50 | added p99 | proxied throughput |
|------------:|----------:|----------:|-------------------:|
| 1   | +0.127ms | +0.258ms |  4,668 req/s |
| 8   | +0.344ms | +0.711ms | 16,676 req/s |
| 64  | +1.442ms | +1.259ms | 19,796 req/s |
| 1000 | +24.987ms | +37.937ms | 32,059 req/s |

**The proxy adds 127µs at p50 and 258µs at p99 per `tools/call`.** That covers an extra
TCP hop, a full read of the request body, a JSON-RPC parse on a copy, credential
fingerprinting, and one event appended to the log. All 20,020 calls were recorded with
zero errors at every concurrency level.

## trace

Replay source: the two real lab captures (one Codex CLI rollout, one ADK Cloud Trace)
expanded to 10,000,000 events across 10,000 rewritten session ids. The replay is streamed
through a FIFO straight into `trace`, so the ~2.3 GB of JSONL is never written to disk and
never inflates the measured memory.

| workers | wall | events/s | speedup | peak RSS |
|--------:|-----:|---------:|--------:|---------:|
| 1  | 29.0s | 344,808 | 1.00x | 49 MiB |
| 4  | 18.3s | 547,511 | 1.59x | 52 MiB |
| 8  | 18.8s | 530,909 | 1.54x | 54 MiB |
| 16 | 19.6s | 510,406 | 1.48x | 61 MiB |

Throughput peaks at 4 workers and then flattens, and the CPU profile of the 16-worker run
says precisely why:

```
runtime.lock2            21.99% cum
runtime.procyieldAsm     12.44% flat
runtime.unlock2           8.34% cum
runtime.futex             7.68% flat
jsonwire.ConsumeSimpleString  6.84% flat
```

About half the CPU is channel lock contention, not work. Every event passes through a
single bounded `ingest` channel and a single dispatcher goroutine that computes
`shardFor(session)` before handing the event to a shard, so all decode workers contend on
one channel and adding shard workers past 4 cannot help. The decode pool (`-decoders`) is
what scales, which is why it is a separate flag from `-workers`.

**This one is measured and understood but not fixed.** The fix is to move the shard
computation into the decode workers and let them send straight to the shard channels,
deleting the dispatcher and the single ingest channel. That keeps every property the
design requires — bounded channels with backpressure, configurable workers per stage,
sharding by session with no global lock — because the merge is commutative and shard
channels are safe under concurrent send. It was left undone deliberately: the current
numbers clear the bar with room (510k events/s at 61 MiB against a 512 MB limit), and a
late architectural change to the ingest path carried more risk than the throughput was
worth. It is the first thing to do next.

Output is byte-identical at 4, 8 and 16 workers against the 1-worker run, on all
10,000,000 events.

## Profiles of the largest runs

Both largest runs were profiled with `-cpuprofile` and `-memprofile`. The CPU profiles are
quoted in place above: the 10.3 GiB scan at 16 workers under `## scan`, the 10M-event
trace at 16 workers under `## trace`.

The heap profiles are the quieter result. Live heap at the end of each run, `inuse_space`:

```
scan, 16 workers, 10.3 GiB walked          trace, 16 workers, 10M events
  runtime.mallocgc        5.6 MB             runtime.mallocgc        4.1 MB
  pprof.profMap.lookup    3.1 MB             pprof.StartCPUProfile   1.2 MB
  pprof.StartCPUProfile   1.2 MB             pprof.profMap.lookup    0.5 MB
  regexp.bitState.reset   0.5 MB             proxylog.decode.func2   0.5 MB
```

In both cases the **profiler itself is among the largest live allocations** — `pprof`
accounts for 4.3 MB of the scan's live heap and 1.7 MB of the trace's. Neither the
detector path nor the session accumulator holds anything substantial at rest, which is the
intended consequence of streaming line by line and aggregating on arrival. The 63 MiB and
61 MiB peak RSS figures are dominated by the Go runtime's arenas and per-worker buffers,
not by retained data.

## Bottlenecks found and fixed

Three bottlenecks were found from profiles and measurements rather than from guesses.
Each fix was verified to leave output unchanged.

### 1. Detector patterns recompiled on every line (38.7x)

The first full-corpus run was crawling: 1.16 GB read in 18 minutes. A CPU profile put
almost all time in `regexp.MustCompile`. `regexFindings` in `internal/detect/detect.go`
took the pattern as a *string* and compiled it per call, so every line of the corpus
recompiled seven regular expressions from scratch; the Google service-account detector
also attempted a full `json.Unmarshal` of every line.

Fix: hoist each pattern to a package-level `*regexp.Regexp`, and gate the JSON attempt
behind two `strings.Contains` checks. Same 433 MB root, one worker:

| | before | after |
|---|------:|------:|
| wall    | 5m 08.3s | 7.98s |
| files/s | 124      | 4,787 |
| peak RSS| 22 MiB   | 17 MiB |

**38.7x faster.** To prove the fix changed nothing but speed, a pre-fix binary was built
from the previous commit and both were run over the same two repositories: the emitted
JSON was byte-identical.

### 2. Credential matches inside longer words (precision, and a 4x trap)

An earlier 7.5 GiB version of this corpus returned 10 findings, and 5 of them were false
positives — a 50% error rate that no amount of fixture testing would have revealed:

- Four in `golang.org/x/text/language/display/tables.go`, where the OpenAI pattern
  `sk-[A-Za-z0-9]{20,}` matched *inside* concatenated language names:
  "Ottomaan**sk-T**urksPangasinan…", "tuni**sisk-a**rabiskafrihili…",
  "mauriti**sk-k**reolskmellomirsk…"
- One in a Grafana SQL dump, where `AIza` sat in the middle of a long base64 blob
  (`…AKbomWAD` + `AIza…` + `XbbfrR…`)

No pattern anchored its left edge, so a match could begin mid-token.

The obvious fix — prefixing every pattern with `\b` — fixed precision and **collapsed
throughput by 4x**, from 31.5s to 2m 06.9s at 16 workers on that corpus. A leading `\b` defeats Go's
literal-prefix scan, forcing the NFA to attempt a match at every byte offset instead of
jumping between candidate prefixes.

Fix: keep the literal prefixes in the patterns and enforce the left boundary in Go, by
matching with `FindAllStringIndex` and rejecting any span whose preceding byte is a word
byte. Result at 16 workers:

Measured at 16 workers on the 7.5 GiB corpus of the time:

| | findings | false positives | wall |
|---|--------:|----------------:|-----:|
| before          | 10 | 5 | 31.5s |
| leading `\b`    |  5 | 0 | 2m 06.9s |
| boundary in Go  |  5 | 0 | 25.0s |

Better precision *and* faster than the original. `TestMatchRejectsWordInteriorMatches`
pins the exact strings that caused each false positive, so the regression cannot return.

### 3. Proxy upstream connection churn (2.1x)

The first 1,000-concurrency run showed the proxy delivering 27% of baseline throughput
and adding 54.8ms at p50. `proxy.NewHTTP` was called with a `nil` client and fell back
to `http.DefaultClient`, whose transport keeps **`MaxIdleConnsPerHost: 2`**. Under 1,000
concurrent calls that means nearly every request establishes and tears down a fresh TCP
connection to the upstream. The event sink compounded it with one unbuffered `write`
syscall per call, serialized behind a mutex.

Fix: give the proxy a cloned transport with `MaxIdleConns` and `MaxIdleConnsPerHost` set
to `-upstream-conns` (default 1024), and wrap the event sink in a 1 MiB `bufio.Writer`
flushed on shutdown.

| | p50 added | p99 added | proxied throughput | % of baseline |
|---|---------:|----------:|-------------------:|--------------:|
| before | +54.829ms | +99.144ms | 15,002 req/s | 27.0% |
| after  | +24.987ms | +37.937ms | 32,059 req/s | 37.6% |

**2.1x throughput**, p50 added latency halved. Event capture stayed exact: 20,020 of
20,020 calls recorded, zero errors.

### 4. Trace retained every event (43x memory)

The first 10M-event run broke the 512 MB bar by four times:

| workers | peak RSS |
|--------:|---------:|
| 1  | 2,115 MiB |
| 4  | 1,991 MiB |
| 8  | 2,009 MiB |
| 16 | 2,046 MiB |

Memory scaled with the number of events, which is exactly what the bar forbids.
`session.calls` was a `[]event.Event` that retained every tool-call event until the end
of the run: 10M events of eight strings and a `time.Time` is about 1.3 GB of live heap.

The reason for buffering was real. A call's delegation chain can only be computed once
delegation is known, and delegation can arrive *after* the call — ADK's
`transfer_to_agent` span never names its target, so the edge is inferred from span
timing. A call therefore cannot be resolved the moment it arrives.

But retaining raw events was the wrong way to defer that work. `merge` in `graph.go` is
commutative: counts sum, `FirstSeen` takes a minimum, `LastSeen` a maximum, flags OR
together. And every edge a call contributes depends only on `(agent, target, nhi)` plus
the final delegation map. So all calls sharing that tuple collapse into one entry that
merges to the identical result.

Fix: `session.calls` became `map[callKey]*callCount` holding `{calls, firstSeen,
lastSeen}`. Memory is now a function of distinct agent/tool/credential tuples — bounded
by the topology of the system under observation, not by the length of the stream. The
per-call `sort.SliceStable` in `resolve` went away with it, being pointless under a
commutative merge.

| workers | before | after | events/s before | events/s after |
|--------:|-------:|------:|----------------:|---------------:|
| 1  | 2,115 MiB | 49 MiB | 307,900 | 344,808 |
| 4  | 1,991 MiB | 52 MiB | 412,344 | 547,511 |
| 8  | 2,009 MiB | 54 MiB | 419,643 | 530,909 |
| 16 | 2,046 MiB | 61 MiB | 402,860 | 510,406 |

**43x less memory and 1.3x faster.** The JSON output is byte-identical to the pre-fix run
at all four worker counts.

## Memory

Peak RSS never approached the 512 MB bar. `scan` holds 21–63 MiB while walking 10.3 GiB
because files stream line by line and only distinct findings are kept. The limits that
make this hold regardless of input are a 4 MB cap per file, a 1 MB cap per line, and
deduplication by fingerprint rather than by occurrence.

`trace` holds 49–61 MiB on 10M events for the reason described in bottleneck 4: per
session it keeps one counter per distinct `(agent, target, credential)` tuple, so the
footprint tracks how many distinct agent-to-tool relationships exist, not how many calls
flow through them. Ten million events over ten thousand sessions fit in 61 MiB.

`proxy` streams request and response bodies and never buffers a conversation, so its
footprint is set by concurrency rather than traffic volume.

Determinism and memory are related here: because every aggregation step is commutative,
the merge order is free, which is what lets shards run without a global lock and still
produce byte-identical output at any worker count. `EdgeKey` is exactly the comparison key
used by `sorted()`, so map iteration order cannot leak into the output.
