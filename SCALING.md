# Scaling

**In short:** all three commands stay far under the 512 MB memory limit at full scale.
Profiling found six bottlenecks; five are fixed, with before-and-after numbers below.

| command | load | peak memory |
|---|---|---|
| `scan` | 10.3 GiB of files (5,272 MB of cloned repos plus this machine) | 63 MiB |
| `proxy` | 1,000 concurrent `tools/call` requests to a real MCP server | 119 MiB |
| `trace` | 10,000,000 replayed events | 61 MiB |

**Where the load comes from.** All of it is real:

- `scan`: cloned public repos plus this machine's own files
- `proxy`: the official MCP reference server, running locally
- `trace`: two real lab captures (one Codex log and one ADK trace, the ones that existed
  when these runs were made), copied with new session ids up to 10M events

**Machine:** 18 logical CPUs, 15 GiB RAM, NVMe, Linux 7.1.3.

**How memory is measured.** "Peak RSS" is `VmHWM` from `/proc/self/status`, read at the
end of the run. It is the highest memory the process ever used, not a sample.

## scan

**Input:** 5,272 MB of cloned repos (linux, tensorflow, elasticsearch, kubernetes,
grafana, go, moby, prometheus, terraform, ansible; shallow clones), plus this machine's
Go module cache, `/usr/share` and `/usr/include`. 10.3 GiB in total.

The walker visited **651,878 files** and scanned **522,903** of them: **4.42 GiB of
text**. The rest is `.git` folders (1,122 MB, skipped on purpose; see DOSSIER known
limitations), binaries, images and other skipped file types. Speeds are given against the
4.42 GiB actually scanned.

The repos were on tmpfs (RAM) and the machine's files on NVMe, so these numbers measure
CPU speed more than disk speed.

| workers | time | files/s | MB/s scanned | speedup | peak RSS |
|--------:|-----:|--------:|-------------:|--------:|---------:|
| 1  |  1m 48.4s | 4,825 |  41.8 | 1.00x | 21 MiB |
| 2  |  1m 15.0s | 6,973 |  60.4 | 1.45x | 24 MiB |
| 4  |  1m 01.3s | 8,525 |  73.8 | 1.77x | 27 MiB |
| 8  |     53.5s | 9,772 |  84.6 | 2.03x | 29 MiB |
| 16 |     41.4s | 12,631 | 109.3 | 2.62x | 63 MiB |

All five runs walked the same 651,878 files and produced byte-identical output.

**Why 16 workers is only 2.62× faster.** The CPU profile of the 16-worker run:

```
detect.(*Registry).Match      60.84% cum
regexp.(*Regexp).find         37.96% cum
internal/stringslite.Index    15.53% cum
syscall.Syscall6               4.47% cum
```

Most of the time is regex matching, which is the real work. Reading files (`Syscall6`)
is under 5%. `stringslite.Index` is Go jumping straight to likely match positions, which
is what bottleneck 2 protects. With 16 workers plus the walker on 18 CPUs, there is not
much spare CPU left for the last doubling.

## proxy

**Setup.** Upstream is the official MCP reference server,
`@modelcontextprotocol/server-everything` 2.3.0, over Streamable HTTP on localhost.
`tools/loadtest` opens a real MCP session per worker (`initialize`, then
`notifications/initialized`, then sends the `Mcp-Session-Id` on every request) and times
calls to the `echo` tool. A call counts only if the response has a `result`.

Each run measures the same calls **directly** against the server and then **through the
proxy**. The difference is the cost the proxy adds. The server is restarted before every
run. Raw output: `results/scaling/proxy-loadtest.txt`.

| concurrency | requests | added p50 | added p99 | throughput via proxy | proxy peak RSS | events recorded |
|------------:|---------:|----------:|----------:|-------------------:|---------------:|----------------:|
| 1    |  2,000 | +0.395 / +0.536ms | −0.274 / +0.048ms |  881–904 req/s | 21–22 MiB |  2,020 / 2,020 |
| 8    |  5,000 | −0.338 / −0.065ms | −3.045 / −0.795ms | 2,383–2,587 req/s | 25–26 MiB |  5,020 / 5,020 |
| 64   | 10,000 | −1.863 / −1.433ms | +2.670 / +3.020ms | 2,615–2,642 req/s | 30–33 MiB | 10,020 / 10,020 |
| 1000 | 20,000 | +55.6 / +14.6 / −19.9ms (runs 1/2/3) | −22,141.8 / +1,003.8 / +2,923.3ms (runs 1/2/3) | 604–2,037 req/s | 115–119 MiB | 20,020 / 20,020 |

Two runs per level, three at 1,000. Every call was recorded exactly once at every level.
(The extra 20 events per run are the warm-up calls.)

**How to read it:**

- **1 request at a time:** the proxy adds about **0.4–0.5 ms at p50** and nothing
  measurable at p99. That covers one extra local network hop, reading and parsing a copy
  of the request, fingerprinting, and writing one event.
- **8 and 64 at a time:** the added cost is smaller than the run-to-run noise, and
  sometimes negative. The server tops out at about 2,500 req/s, so its own variation
  hides the proxy's cost.
- **1,000 at a time:** the server itself breaks down. In the direct runs, 10 to 385
  requests per run hit the 30 s timeout and throughput swings between 585 and
  2,193 req/s. The p99 numbers are mostly those timeouts. One p99 is negative because
  the *direct* run hit more timeouts (385) than the proxied run (0). So at 1,000 the
  table reports what was measured, but the numbers describe the server, not the proxy.

What the 1,000-concurrency runs do prove: every call is still captured, and the proxy
peaks at 115–119 MiB (down from 429–475 MiB before bottleneck 5 was fixed).

## trace

10,000,000 events across 10,000 session ids, streamed through a FIFO straight into
`trace`. The ~2.3 GB of input is never written to disk, so it cannot inflate the memory
figure.

| workers | time | events/s | speedup | peak RSS |
|--------:|-----:|---------:|--------:|---------:|
| 1  | 29.0s | 344,808 | 1.00x | 49 MiB |
| 4  | 18.3s | 547,511 | 1.59x | 52 MiB |
| 8  | 18.8s | 530,909 | 1.54x | 54 MiB |
| 16 | 19.6s | 510,406 | 1.48x | 61 MiB |

Output is byte-identical at all four worker counts.

**Why it stops getting faster after 4 workers.** The CPU profile at 16 workers:

```
runtime.lock2            21.99% cum
runtime.procyieldAsm     12.44% flat
runtime.unlock2           8.34% cum
runtime.futex             7.68% flat
jsonwire.ConsumeSimpleString  6.84% flat
```

About half the CPU is goroutines waiting on a lock, not doing work. Every event passes
through **one** channel and **one** dispatcher goroutine that picks the shard. Adding shard
workers cannot help when everything queues at that single point.

**Not fixed, on purpose.** The fix is to let the decode workers pick the shard and send
directly, removing the dispatcher. That keeps every required property (bounded channels,
sharding by session, no global lock). I left it because the current numbers already clear
the bar easily (510k events/s at 61 MiB), and changing the ingest path late was riskier
than the speed was worth. It is the first thing I would do next.

## Profiles of the largest runs

All three largest runs were profiled with `-cpuprofile` and `-memprofile`. The CPU
profiles are quoted above. The proxy's heap and goroutine profiles are under bottleneck 5,
with the full reports in `results/scaling/proxy-before-profiles.txt`.

Live heap at the end of the scan and trace runs (`inuse_space`):

```
scan, 16 workers, 10.3 GiB                 trace, 16 workers, 10M events
  runtime.mallocgc        5.6 MB             runtime.mallocgc        4.1 MB
  pprof.profMap.lookup    3.1 MB             pprof.StartCPUProfile   1.2 MB
  pprof.StartCPUProfile   1.2 MB             pprof.profMap.lookup    0.5 MB
  regexp.bitState.reset   0.5 MB             proxylog.decode.func2   0.5 MB
```

The profiler itself is one of the biggest things in memory: 4.3 MB of the scan's heap and
1.7 MB of the trace's. Neither command holds on to data, because both stream line by line
and keep only counts. Most of the 61–63 MiB peak is the Go runtime and per-worker
buffers.

## Bottlenecks found and fixed

Each was found from a profile or a measurement, not guessed, and each fix was checked to
leave the output unchanged.

### 1. Regexes recompiled on every line (38.7× faster)

The first full run read 1.16 GB in 18 minutes. The CPU profile showed almost all time in
`regexp.MustCompile`: every line recompiled seven regexes. The Google service-account
detector also tried `json.Unmarshal` on every line.

**Fix:** compile each regex once at startup, and only try the JSON parse if the line
contains two expected strings. Same 433 MB folder, one worker:

| | before | after |
|---|------:|------:|
| time    | 5m 08.3s | 7.98s |
| files/s | 124      | 4,787 |
| peak RSS| 22 MiB   | 17 MiB |

A build of the previous commit and the fixed build produced byte-identical output on the
same input.

### 2. Matches starting in the middle of a word (precision, without losing speed)

On an earlier 7.5 GiB version of the corpus, 5 of 10 findings were false:

- Four in `golang.org/x/text/language/display/tables.go`, where `sk-[A-Za-z0-9]{20,}`
  matched inside joined-up language names: "Ottomaan**sk-T**urksPangasinan…",
  "tuni**sisk-a**rabiskafrihili…", "mauriti**sk-k**reolskmellomirsk…"
- One in a Grafana SQL dump, where `AIza` sat in the middle of a long base64 string

**First fix tried:** put `\b` at the start of every regex. It fixed the false matches but
made scanning **4× slower**. Go's regex engine normally jumps straight to a literal prefix
like `sk-`; a leading `\b` stops it doing that, so it tries every byte.

**Real fix:** keep the regexes as they were, and in Go code reject any match whose
previous byte is a letter, digit or underscore. At 16 workers on that 7.5 GiB corpus:

| | findings | false | time |
|---|--------:|------:|-----:|
| original        | 10 | 5 | 31.5s |
| leading `\b`    |  5 | 0 | 2m 06.9s |
| check in Go     |  5 | 0 | 25.0s |

More accurate *and* faster than the original. `TestMatchRejectsWordInteriorMatches` uses
the exact strings above.

### 3. Proxy opening a new connection for nearly every call (2.1×)

Measured against `tools/mcpstub`, a small MCP responder in this repo, before the switch
to the reference server. These numbers are relative to that stub.

At 1,000 concurrent calls the proxy reached only 27% of direct throughput. It was using
Go's default HTTP client, which keeps just **2 idle connections per host**, so almost every
request opened a new TCP connection. Each event was also a separate unbuffered write.

**Fix:** a dedicated HTTP transport that keeps up to `-upstream-conns` (default 1024)
idle connections, and a 1 MiB write buffer for events.

| | added p50 | added p99 | throughput via proxy | % of direct |
|---|---------:|----------:|-------------------:|--------------:|
| before | +54.829ms | +99.144ms | 15,002 req/s | 27.0% |
| after  | +24.987ms | +37.937ms | 32,059 req/s | 37.6% |

All 20,020 calls recorded, zero errors.

### 4. Trace kept every event in memory (43× less memory)

The first 10M-event run used four times the limit:

| workers | peak RSS |
|--------:|---------:|
| 1  | 2,115 MiB |
| 4  | 1,991 MiB |
| 8  | 2,009 MiB |
| 16 | 2,046 MiB |

Each session stored every tool-call event until the end, because a call's delegation
chain can only be worked out once all hand-offs are known, and a hand-off can arrive
*after* the call.

But the merge is order-independent: counts add up, first-seen takes the earliest,
last-seen takes the latest. And a call's result depends only on (agent, tool,
credential) plus the final hand-off map. So all calls with the same three values can be
collapsed into one counter as they arrive.

**Fix:** store one counter per (agent, tool, credential) instead of every event. Memory
now depends on how many distinct relationships exist, not on how many events arrive.

| workers | before | after | events/s before | events/s after |
|--------:|-------:|------:|----------------:|---------------:|
| 1  | 2,115 MiB | 49 MiB | 307,900 | 344,808 |
| 4  | 1,991 MiB | 52 MiB | 412,344 | 547,511 |
| 8  | 2,009 MiB | 54 MiB | 419,643 | 530,909 |
| 16 | 2,046 MiB | 61 MiB | 402,860 | 510,406 |

43× less memory and 1.3× faster, with byte-identical output.

### 5. Proxy piling up connection attempts behind a slow server (3.8× less memory)

At 1,000 concurrent calls to the reference server, the proxy peaked at **429–475 MiB**,
close to the limit. The heap profile showed only 77 MB, so it was not the heap. The
goroutine profile showed **28,796 goroutines**, most of them stuck opening connections:

```
7271 net/http.(*Transport).dial
1044 net/http.(*persistConn).writeLoop
1044 net/http.(*persistConn).Read
 980 net/http.(*connReader).Read
```

Fix 3 limited *idle* connections but not *total* connections (`MaxConnsPerHost` was 0,
meaning no limit). When all pooled connections were busy, every new request started
another connection attempt, and each one held a goroutine and a socket. Goroutine stacks
are not heap, which is why the heap profile missed it.

**Fix:** set `MaxConnsPerHost` to `-upstream-conns` as well, so extra requests wait for a
free connection instead of opening new ones. The profile also showed a new 32 KiB buffer
per request (708 MB in total), so that buffer is now reused from a pool.

Three runs of each build, alternated, with the server restarted every time:

| | proxy peak RSS | throughput via proxy | events recorded |
|---|---------------:|-------------------:|----------------:|
| before | 429 / 439 / 475 MiB | 524 / 1,035 / 1,100 req/s | 20,020 of 20,020 each run |
| after  | 115 / 119 / 119 MiB | 604 / 1,093 / 2,037 req/s | 20,020 of 20,020 each run |

**3.8× less memory.** Throughput is shown but not claimed as a gain, because the server
was overloaded and its own direct throughput ranged from 585 to 2,193 req/s.
`TestUpstreamClientBoundsConnectionsPerHost` checks the limit.

## Why memory stays low

- **scan** reads files line by line and keeps only unique findings. Hard caps: 4 MB per
  file and 1 MB per line.
- **trace** keeps one counter per (agent, tool, credential) per session, not every event
  (bottleneck 4).
- **proxy** streams request and response bodies and never stores a conversation. Memory
  depends on how many calls are in flight, and the connection limit (bottleneck 5) caps
  that.

**Why output is the same at any worker count.** Every merge step is order-independent,
so it does not matter which shard finishes first, and no global lock is needed. Output is
sorted on a fixed key, so Go's random map order never reaches the output.

## Known gaps

- **No clean added-latency number at 1,000 concurrency.** The reference server overloads
  first. A faster real MCP server, such as the official Go SDK example server, would give
  one. I did not run it.
- **The trace ingest bottleneck is not fixed** (see `## trace`).
- **Raw `.pprof` files are not committed**, because they contain absolute paths from my
  machine. The profiles above are `go tool pprof -top` output.
