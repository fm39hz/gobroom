# Installed-process performance evidence

Agent-selected next product acceptance step under delegated design/execution.
The product's low-resource goal is not established by combined-process Go
benchmarks. Measure the installed daemon in its own process, with temporary
SQLite/IPC/manifests/spool/artifact/config directories and only fake upstreams.
No real service credentials or daemon configuration may be read or changed.

Use Vegeta v12.13.0 for constant-rate HTTP load and latency distributions and
Prometheus procfs v0.21.1 for PID-specific RSS/CPU. Latest releases were checked
against their official release pages on 2026-10-25. Both are measurement-only
dependencies in the separate external-provider module, never daemon dependencies.
Do not implement a load generator, percentile estimator or /proc parser.

Alternatives: extend in-process benchmarks (cannot isolate RSS), shell together
external tools (more installation/state dependencies), or use the Go libraries
in an opt-in installed-binary fixture. Choose the last: reuse public IPC and
existing fake Chat payloads, keep measurement outside core runtime.

The fixture starts the absolute explicitly supplied installed daemon at a
port-zero loopback address, observes its existing readiness log and independently
checks IPC status. Readiness, HTTP, shutdown and kill/reap have bounded waits.
An invalid executable or failed startup must fail, never skip or affect the
real service. No TUI is started. Linux-only process sampling is explicit.

Report idle RSS/CPU, sampled loaded RSS/CPU and post-load RSS; JSON and SSE
direct/proxy metrics (count, status/errors, achieved rate, p50/p95/p99/max,
elapsed time). Bodies must be semantically validated, not just HTTP 200. Include
IPC control latency while upstream SSE is deliberately held open; no timing
threshold masquerades as deterministic performance acceptance. Store workload,
build identity, durations, rate, CPU setting and logging policy with samples.
Long runs are opt-in; defaults are 10s/case, 100 requests/s and bounded workers.
Report actual achieved rate and bounded-worker latency limitations explicitly.

No universal speed/RSS claim or hard hardware-independent pass threshold is
introduced. Pass requires valid complete responses, healthy synchronized
snapshots and no persistence failures, then graceful process shutdown. This
produces a repeatable baseline, not full production saturation/soak/TTFT proof.

Independent architecture audit finding: discovery's ModelDescriptor.Metadata
is persisted as node/model raw_json, but Store.Routes and kernel.Route do not
carry provider-native execution data. Native per-account model data must not
be put into AuthContext/capability fields. This is a separate unresolved design
and end-to-end requirement, not closed by configured Qoder codec options or by
performance measurement. Keep it visible in the whole-product status.
