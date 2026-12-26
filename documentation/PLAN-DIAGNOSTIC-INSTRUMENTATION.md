# Implementation Plan — Diagnostic Instrumentation

Status: planned 2026-12-25 · Source: [DESIGN-DIAGNOSTIC-INSTRUMENTATION.md](DESIGN-DIAGNOSTIC-INSTRUMENTATION.md)
Progress is tracked in [STATUS-DIAGNOSTIC-INSTRUMENTATION.md](STATUS-DIAGNOSTIC-INSTRUMENTATION.md) —
that document is the single source of truth for what is done.

How to use this document: each task lists what, where, and its acceptance
criterion. Tasks are ordered within a phase; phases follow the design's
dependency graph (Phase 1 and Phase 2 are independent of each other and may
proceed in parallel; Phase 3 requires Phase 2's output format; Phase 4
requires Phase 3; Phase 5 requires nothing but is scheduled last because
its results sections want Phase 3's p99 column). Check a task off in the
status document *in the same PR* as the work, with evidence.

Standing conventions (apply to every task, restated once here):

- Both modules (root + `v2/`) stay green: `go vet`, `go test -race`,
  both golangci-lint tiers, gosec, and `nix flake check -L`.
- Overhead or cross-variant claims are measured, never asserted: interleaved
  A/B, paired medians (benchstat, `count=10`), machine otherwise idle.
- Scratch benchmark work in `/tmp` with `GOFLAGS=-buildvcs=false`; clean up.
- No new CI timing gates (design §2, Non-Goals; the smoothness-flake
  precedent). Testsets added in Phase 5 are `make` targets only.
- Docs record measured claims only; every number written into
  STRATEGY-TEST-ANALYSIS.md or the design's §8 table is re-measured, not
  restated.

---

## Deviations from the design (decided now, recorded before implementation)

**A1 — `EnableMetrics` late-call semantics (design §5.2).** The design
specifies "panics if called after first write". Detecting first use requires
a store on every successful write — any per-success cost violates the
design's "success path is untouched" invariant and the §8 row-1 budget.
Amended semantics, preserving the loud-misuse intent:

1. Double-enable **panics** (detected for free by the failed
   `CompareAndSwap` on the nil `RingMetrics` pointer).
2. Enable-after-traffic is **documented as undercount-only** (failure-path
   loads skip nil; earlier events are missed, never double-counted); the
   harness contract (call immediately after construction) is asserted by a
   unit test.
3. Design §5.2 is updated to this wording as part of D1.2.

**Q2 resolved at plan time — drain histogram representation** (design §13,
Open Question 2): exact counts, `[1001]uint64` (8 KB in a long-lived
consumer struct; P50/P99/max exact, no interpolation, no bucket-boundary
tests needed for the drain histogram). Recorded in the status decisions log
with D2.3.

**Auto-profile bound** (design §7.4 "bounded cost", made explicit): at most
**10 degraded-cell re-runs per suite** (package-level constant in
`strategy_runner.go`); excess cells are listed in the report as
`not-reprofiled`. Recorded with D4.3.

---

## Phase 1 — Ring metrics (design P1) · tasks D1.1–D1.9

| ID | Task | Files | Acceptance |
|----|------|-------|------------|
| D1.1 | `RingMetrics`, `ShardMetrics` (padded lines, separate from `shard`), `MetricsSnapshot`, `Snapshot()` per design §5.1–5.3 | `metrics.go` (new), both modules | compiles; counter set matches design §5.1 table exactly |
| D1.2 | API + hooks: `EnableMetrics()` (A1 semantics) / `Metrics()`; failure-path nil-checked atomics in `shard.write` (all three `continue` paths + full rejection); plain read-side counters in `TryRead`/`ReadBatchInto`; design §5.2 wording updated (A1) | `ring.go`, `metrics.go`, `v2/ring.go`, `v2/metrics.go` | unit tests: enable-before-use works; double-enable panics; late-enable undercounts per documented contract |
| D1.3 | `Writer.Backoffs() uint32` exposing the existing atomic `backoffCount` | `writer.go`, `v2/writer.go` | test asserts count across a scripted backoff sequence |
| D1.4 | v2 parity mirror of D1.1–D1.3 | `v2/` | v2 suites green; API identical modulo `Ring[T]` |
| D1.5 | Exactness and race tests: single-goroutine scripted sequences assert exact counters; N colliding writers on one shard ⇒ `casFailures ≥ N−1` (pigeonhole); full shard ⇒ `fullRejected` exact; `-race` invariants (monotonic counters; `reads == consumed` under no-loss) | `metrics_test.go`, `v2/metrics_test.go` | all green incl. `-race` |
| D1.6 | Fuzz oracle extension (metrics-enabled runs): `FuzzConcurrentMPSC`, `FuzzWriteDrain` assert `reads == consumed`, `fullRejected == 0` unless the ring filled, counter monotonicity | `fuzz_test.go`, `v2/fuzz_test.go` | corpus + 30s `go test -fuzz` per oracle clean, `-race` |
| D1.7 | Benchmarks: `BenchmarkRing{Single,4,32}Shard` × `{MetricsOff,MetricsOn}` + `WriteWithBackoff` contention variants | `metrics_bench_test.go`, `v2/` | runs complete; results feed D1.8 |
| D1.8 | Overhead measurement: design §8 rows 1–3 (off ≤ 2% & p ≥ 0.05; on documented honestly; 0 B/op, 0 allocs/op); record in STATUS measurements table **and** fill the design §8 table | `/tmp` scratch | benchstat verdicts recorded with commands in STATUS |
| D1.9 | Phase gates: vet/race/both lint tiers/gosec both modules; `nix flake check -L`; STATUS updated | — | all green; STATUS current |

## Phase 2 — Harness instrumentation (design P2) · tasks D2.1–D2.7

| ID | Task | Files | Acceptance |
|----|------|-------|------------|
| D2.1 | `Packet.EnqueuedAt int64` (UnixNano), stamped immediately after a successful write returns; pool-put does not need to reset (overwritten on reuse) | `cmd/ring/ring.go` | producer stamp test; no allocation change (packets already allocated) |
| D2.2 | `nsHist`: 64 log2 buckets, exact max, `percentile(p)` (interpolated within bucket); boundary unit tests | `cmd/ring` (unexported) | exact assertions at bucket boundaries (deterministic) |
| D2.3 | Consumer instrumentation: latency histogram (from `EnqueuedAt`); drain = **exact counts `[1001]uint64`** (Q2, resolved); `idleWakes`; `insertNs`/`trimNs`; `runtime.ReadMemStats` at start/end — plain fields, consumer goroutine owns them | `cmd/ring/ring.go` | unit test with scripted batches asserts exact drain counts and idle wakes |
| D2.4 | Output: trailing `[stats]` fields (`casFail= fullReject= idleWakes=`) — existing `statsRe` unanchored, stays matching; final `=== Diagnostic Statistics ===` block per design §6.3 (stable keys); `-diag=false` suppression | `cmd/ring/ring.go` | golden test (D2.6); format frozen |
| D2.5 | Fixtures for Phase 3: **pre-P2-format log captured from a current-main build** (before P2 merges) + a post-P2 log, both into `integration-tests/testdata/` | `integration-tests/testdata/` | both fixtures committed; note in STATUS which binary/config produced them |
| D2.6 | cmd golden test: final block matches golden file; `-diag=false` emits no diagnostic lines | `cmd/ring` | `go test ./cmd/...` green |
| D2.7 | End-to-end budget: highrate matrix (800/1600/3200 offered cells) with diagnostics on — ±1% of the 2026-12 recorded numbers, 0 drops; record design §8 rows 4–5; phase gates (as D1.9) | `/tmp` scratch | measured numbers + verdicts in STATUS; gates green |

## Phase 3 — Parser and report (design P3) · tasks D3.1–D3.4

| ID | Task | Files | Acceptance |
|----|------|-------|------------|
| D3.1 | Regexes `ringMetricsRe`/`drainRe`/`latencyNsRe`/`consumerRe` (unanchored, tolerant of appended fields); `ParsedMetrics.Diagnostics *Diagnostics` (nil when absent) | `integration-tests/parser.go` | pre-P2 fixture parses with nil Diagnostics (backward compat); post-P2 fixture fills it; garbage-safe |
| D3.2 | Plumb through `TestResult` (validation untouched, asserted by test) | `integration-tests/results.go`, `strategy_runner.go` | suite green; `Validate` output byte-identical on fixtures |
| D3.3 | Report: `TestResultView.Classification` + `LatencyP99Ns`; HTML diagnostics column; p99 column in strategy tables | `integration-tests/reporter.go` | `make test-strategy-quick` with `-report` renders; artifact linked in PR |
| D3.4 | Phase gates + STATUS update | — | all green; STATUS current |

## Phase 4 — Classification and auto-profile (design P4) · tasks D4.1–D4.6

| ID | Task | Files | Acceptance |
|----|------|-------|------------|
| D4.1 | `Classification{Name, Confidence, Evidence}`; pure `Classify(tc, metrics)` implementing the design §7.2 rule table (verified rules tag high confidence; hypothesis rules tag low; `undetermined` otherwise) | `integration-tests/classifier.go` (new) | table-driven unit tests per rule |
| D4.2 | Test the classifier against the 2026-12 matrix fixtures (D2.5 testdata): consumer-drain-bound and spinner-starved fire on the known cells; writer-contention reports low/`undetermined` there | `classifier_test.go` | all assertions hold on real logs |
| D4.3 | Auto-profile: strategy runner re-runs degraded cells (validation failed or achieved < 90%) once with `-profile=cpu,heap` (existing executor plumbing); bound = 10 re-runs/suite; `cmd/ring` writes a goroutine dump at shutdown whenever `-profile` is set (`runtime/pprof.Lookup("goroutine")`) | `strategy_runner.go`, `cmd/ring/ring.go` | degraded cells produce profiles + dump; bound honored; profiles flow into report via existing `ProfileAnalysis` |
| D4.4 | Wire `Classify` into report generation | `reporter.go` | report renders classification + evidence |
| D4.5 | Validation run: SpinThenYield 32p case classifies `spinner-starved`; 16×200 case classifies `consumer-drain-bound` | `/tmp` scratch | evidence (report excerpt) in STATUS |
| D4.6 | Phase gates + STATUS update | — | all green; STATUS current |

## Phase 5 — Test matrices (design P5) · tasks D5.1–D5.6

| ID | Task | Files | Acceptance |
|----|------|-------|------------|
| D5.1 | `contention-scaling` testset: 4p×100 / 8p×50 / 16p×25 / 32p×12.5 (400 Mb/s each), all 6 strategies, 10s cases | `integration-tests/config.go` | matrix generates 24 cases; `make test-contention-scaling` |
| D5.2 | `shard-scaling` testset: 8p×100 with `RingShards` 8/16/32/64, all 6 strategies (executor already plumbs `RingShards`) | `config.go` | 24 cases; `make test-shard-scaling` |
| D5.3 | `consumer-scaling` testset: 16p×100 with `Frequency` 5/10/20/50 ms, all 6 strategies (executor already plumbs `Frequency`) | `config.go` | 24 cases; `make test-consumer-scaling` |
| D5.4 | Docs: testsets in `integration-tests/README.md`, Makefile help | README, `Makefile` | documented; not wired to CI |
| D5.5 | Run all three (idle machine, sequential); append dated results sections to STRATEGY-TEST-ANALYSIS.md — measured numbers only: the SpinThenYield cliff as a curve, ceiling-vs-cadence as a curve | STRATEGY-TEST-ANALYSIS.md | sections carry date + method; no claim unmeasured |
| D5.6 | Phase gates + STATUS update | — | all green; STATUS current |

---

## Dependency graph

```
D1.1 ─ D1.2 ─ D1.3 ─ D1.4 ─ D1.5 ─ D1.6 ─ D1.7 ─ D1.8 ─ D1.9
                                     (D1.5/D1.6 need D1.4 for v2 parity runs)
D2.1 ─ D2.2 ─ D2.3 ─ D2.4 ─ D2.6 ─ D2.7
                    \─ D2.5 (pre-P2 fixture MUST precede the P2 merge)
D2.4+D2.5 ─ D3.1 ─ D3.2 ─ D3.3 ─ D3.4
D3.1 ─ D4.1 ─ D4.2 ─ D4.3 ─ D4.4 ─ D4.5 ─ D4.6
D2.4 (output format) ─ D5.1/D5.2/D5.3 ─ D5.4 ─ D5.5 ─ D5.6
           (D5.5 ideally after D3.3 so results sections include p99)
```

Estimated effort (from the design): Phase 1 ~1 day, Phase 2 ~1 day,
Phase 3 ~½ day, Phase 4 ~1 day, Phase 5 ~½ day.
