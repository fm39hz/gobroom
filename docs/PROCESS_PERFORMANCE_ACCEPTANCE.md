# Installed daemon process measurement

## Integration checkpoint — 2026-11-11

Installed source `b48decf` (binary SHA256
`9f4fa368b5be808519fda81f719d2fc73e2017e1cc330e3ca6e5aeed8b9d9e7d`)
passed five repetitions of the existing process harness, 3s/case at 100req/s,
four JSON/SSE direct/proxy cases per repetition. All 6,000 responses passed
semantic validation. No daemon instrumentation or dependency was added.

| Median across five runs | Nov 6 saved baseline | Nov 11 installed binary |
|---|---:|---:|
| Idle RSS, MiB | 35.32 | 33.73 |
| Sampled peak RSS, MiB | 38.46 | 38.33 |
| Immediate after-load RSS, MiB | 38.00 | 37.61 |
| Held-stream IPC status, ms | 0.527 | 0.653 |
| JSON proxy p95, ms | 3.303 | 2.778 |
| SSE proxy p95, ms | 3.298 | 2.905 |

The saved baseline binary SHA256 is
`bd3142fb87c5464904f62dadc9e94a20436f38968f5a212a8df3b93b0ffe6471`.
Raw receipts are local ignored `resource-baseline.log` and `nov11-resource.log`
under `.superpowers/sdd/2026-11-05-opencode-reference-provider/`.
The runs use the same harness/settings on different dates on a shared host.
These descriptive medians do not establish a speedup or statistical regression
bound. The workload uses a local fake upstream and ordinary transport; it does
not measure live OpenCode TLS, goroutines/allocations, saturation, long streams,
large configuration graphs or soak behavior.

## Runtime-counter checkpoint — 2026-11-11

Installed `ea05c86` (SHA256
`04148f91103fab17d75e2abdc6192a15dc99677b303f8083b8d6cd486f9871a5`)
passed five repetitions with the same 3s/case, 100req/s direct/proxy JSON/SSE
settings. All 6,000 responses were semantically valid; half are the direct
upstream baseline and half traverse the daemon. Receipt:
`.superpowers/sdd/2026-11-05-opencode-reference-provider/nov11-runtime-process.log`.

| Observation | Result |
|---|---:|
| Median idle / sampled peak / immediate after RSS, MiB | 31.96 / 36.97 / 35.84 |
| Median held-stream IPC, ms | 0.560 |
| Daemon goroutines, idle / held stream / immediate after | 32 / 38 / 34–35 |
| Median heap object bytes, idle / held / after, MiB | 2.77 / 2.88 / 4.11 |
| Median cumulative allocated-byte delta per measured interval, MiB | 81.31 |
| Median JSON / SSE proxy p95, ms | 2.424 / 2.796 |

Each repetition starts a new process. The allocation interval includes 600
proxied requests, a held-stream request and control/persistence activity; it is
not 81.31 MiB of retained memory. GOMAXPROCS was 8. No forced GC or quiescence
wait was used. The short after-load samples do not establish long-lived pool
retention, a goroutine leak bound or saturation. They exercise ordinary HTTP
transport with a fake upstream, not the active OpenCode TLS profile. Differences
from earlier runs on the shared host are descriptive, not a speedup claim.

## Harness and earlier baseline

The follow-up runtime-counter gate adds a typed `runtime` object to the existing
daemon status response, also available through Unix IPC and `gobroom status`.
It batches Go's standard `runtime/metrics.Read` only when status is requested:
goroutines, GOMAXPROCS, heap object bytes, cumulative allocated/freed bytes,
total Go-managed memory bytes and released heap bytes. It adds no background
collector, forced GC, profiling listener or dependency.

The process harness reads these daemon counters at idle, during its held stream
and immediately after the workload clients disconnect. `intervalAllocatedBytes` is
the cumulative allocation difference between the idle and after snapshots;
it includes inference, persistence and control activity. It is not allocations
per request, live heap, RSS or a generator-process measurement. These snapshots
do not count goroutines throughout the entire load or establish a leak bound.
Go-managed memory totals include reserved/released address space and are kept
separate from procfs RSS. A batch read is not a promise that all counters share
one instant; no cross-counter memory inequality is used as an acceptance gate.
Held-stream IPC timing now includes decoding and
validating the runtime projection. Historical reports lack these fields; the
new gate requires them rather than silently accepting an old binary.

This implements the [design](superpowers/specs/2026-10-25-process-performance-design.md)
and [plan](superpowers/plans/2026-10-25-process-performance.md). Unlike `make perf`,
the installed daemon is a separate OS process: its RSS/CPU exclude the generator
and fake upstream. All three still share the machine and scheduler, so this is
not an isolated-host latency measurement.

Measurement reuses [Vegeta](https://github.com/tsenart/vegeta/releases/tag/v12.13.0)
v12.13.0 for load/quantiles and
[Prometheus procfs](https://github.com/prometheus/procfs/releases/tag/v0.21.1)
v0.21.1 for process statistics. Both are confined to the separate test module;
the daemon has no new dependency, instrumentation loop, TUI or load-generator
code. Exact installed binary SHA256 and workload metadata are in each report.

Verified at source checkpoint `7aae827` on 2026-10-25: full root/module tests and
vet passed; focused race/count3 including installed-process smoke passed in
12.965s. After install-all, the 30s/case, 100 req/s, GOMAXPROCS=4 run passed in
121.128s. All 12,000 responses passed semantic validation. Actual installed
service health remained control=serving=521, zero persistence faults and valid
bundle v9; scoped config/credential fingerprint was unchanged.

The [reduced sample](performance/2026-10-25-process-baseline.json) pins the
binary hash and exact measurements. Idle RSS was 27.70 MiB, sampled maximum
30.70 MiB and immediate post-load RSS 30.07 MiB. The one-second idle CPU delta
rounded to zero at procfs clock resolution; this does not mean zero CPU usage.
IPC status during held streaming took 0.606 ms.

| Case | Valid requests | Completed/s | p50 ms | p95 ms | p99 ms |
|---|---:|---:|---:|---:|---:|
| JSON direct | 3,000 | 100.00 | 0.362 | 0.489 | 0.552 |
| JSON proxy | 3,000 | 99.99 | 1.176 | 1.578 | 1.919 |
| SSE direct | 3,000 | 100.00 | 0.381 | 0.513 | 0.571 |
| SSE proxy | 3,000 | 99.99 | 1.377 | 1.850 | 2.225 |

These are small fixed-response local workloads on a shared host, not claims
about arbitrary prompts/streams. Quantile differences are not per-request proxy
overhead, and a single run is not a statistical speedup comparison.

Run on Linux after `make install-all`:

```sh
GOMAXPROCS=4 GOBROOM_PERF_DURATION=30s GOBROOM_PERF_RATE=100 \
  make perf-process GOBROOM_TEST_DAEMON=/absolute/path/to/gobroomd
```

The duration applies to each of JSON direct/proxy and SSE direct/proxy. Defaults
are 10s/case and 100 requests/s. Bounds are 100ms–10min/case and 1–10,000 req/s;
these are safety limits, not advertised supported capacity. HTTP timeout is 5s,
workers start at 4 and may grow to 64. Requested rate is not achieved rate:
reports include actual completed counts, wall elapsed/completion rate and
Vegeta's timestamp-span rate/latency estimates. Latencies exclude waiting for a
worker; worker saturation can suppress offered load. Do not call those tails a
coordinated-omission-free saturation result.

Temporary SQLite, manifests, spool, artifacts, config/cache/runtime directories,
Unix socket and loopback port-zero listeners are explicit. Only fake credentials
and fake Chat upstreams are used. The normal installed systemd service is not
used by the fixture. Default daemon logs remain enabled in a temporary file.
Startup observes the existing readiness log and independently calls public IPC;
the log parser is test-only, not a new management API.

Every loaded response must have the expected assistant text and `stop`; SSE
also requires complete event boundaries and exactly one terminal DONE. HTTP 200
alone cannot pass. A held upstream stream must remain live across IPC status
and complete semantically after release. Final snapshots must agree and
persistence failure/drop counters must be zero. Normal completion requires
graceful shutdown. Cancellation stops Vegeta and active HTTP requests; startup
failure and SIGTERM-ignoring child tests cover separate graceful/kill/reap bounds.

RSS is sampled every 100ms during load: a sampled maximum can miss short peaks.
The report's loaded maximum RSS and last cumulative CPU sample need not be from
the same instant; this is explicitly labelled. Idle CPU delta covers a short
one-second window. Post-load RSS is immediate, not a leak/GC recovery test.
RSS includes resident shared/file-backed pages; it is not private heap/PSS.
These tests do not establish TTFT, long-lived growth, saturation or production
provider/harness latency. A baseline does not close the whole-product resource
target or the separate native model execution-data architecture gap.
