# Installed-process performance implementation plan

> **For agentic workers:** Main coordinates shared checkout and all Go/format/test/build/install/commits. Workers edit disjoint test helpers only after main observes RED. Use executing-plans and one final fresh whole-feature review.

**Goal:** Reproducible installed-daemon RSS/tail-latency and control responsiveness evidence.
**Architecture:** Opt-in external-module Linux fixture; Vegeta loads fake JSON/SSE through installed daemon, procfs samples its PID. Existing public IPC provisions the graph.
**Tech Stack:** Go 1.27, Vegeta v12.13.0, procfs v0.21.1; no root runtime dependency.
**Spec:** `docs/superpowers/specs/2026-10-25-process-performance-design.md`

## Global Constraints

- Main-only Go and commits; explicit absolute installed binaries, temporary state only.
- Reuse Vegeta/procfs; no handwritten generator/percentiles/proc parser.
- Keep native-model-data architecture gap and whole-product obligations visible.

## Review Focus

1. Failed readiness/early exit and cancellation cannot leave subprocesses alive.
2. RSS must sample child PID, not combined test/generator/upstream memory.
3. Invalid JSON/SSE content or truncation must fail despite HTTP 200.
4. In-flight upstream stream must not block IPC status; bounded wait proves it.
5. Requested rate is not achieved rate; report actual count/rate and worker limits.

## Task 1: Process fixture and library-backed measurements

Files: external module `process_performance_test.go`, `process_memory_linux_test.go`,
`process_load_test.go`, go.mod/go.sum; Makefile.

- [ ] Main writes RED tests for load semantic rejection, PID sampling and opt-in process flow.
- [ ] Add latest verified measurement libraries only in external module.
- [ ] Workers implement `processMemory(pid int) (processMemorySample,error)` and
  `measureProcessLoad(url string, body []byte, stream bool, duration time.Duration, rate int) (processLoadReport,error)` in disjoint files; main owns test process lifecycle and public setup.
- [ ] Validate direct/proxy JSON/SSE, memory phases, held-stream IPC and graceful exit.
- [ ] Run whole suite/vet and focused race; commit tested checkpoint.

## Task 2: Installed measurement and product status

- [ ] Add `perf-process` requiring GOBROOM_TEST_DAEMON absolute path; durations/rate via env, no implicit live targets.
- [ ] Fresh whole-feature review, one bounded material-fix pass with regressions.
- [ ] make install-all; installed acceptance on temporary host; record reproducible measurements and limits.
- [ ] Correct stale acceptance gaps only when exact tests prove them; record native-model-data gap and next architecture work; commit docs.
