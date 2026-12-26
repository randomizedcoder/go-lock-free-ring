# Implementation Status — Diagnostic Instrumentation

Tracks progress against [PLAN-DIAGNOSTIC-INSTRUMENTATION.md](PLAN-DIAGNOSTIC-INSTRUMENTATION.md)
(from [DESIGN-DIAGNOSTIC-INSTRUMENTATION.md](DESIGN-DIAGNOSTIC-INSTRUMENTATION.md)).
**This document is updated in the same PR as the work it tracks — never in a
separate docs-only commit.** Nothing is marked done without evidence.

Legend: ⬜ Not started · 🔄 In progress (note the branch) · ✅ Done (PR +
evidence) · ⏸ Blocked (reason) · 🔀 Amended (changed scope, rationale) ·
❌ Dropped (rationale)

Overall: **0 of 32 tasks done** · no phase started · last updated 2026-12-25

| Phase | Tasks | Done | Status |
|-------|-------|------|--------|
| 1 — Ring metrics (v1+v2) | 9 | 0 | ⬜ |
| 2 — Harness instrumentation | 7 | 0 | ⬜ |
| 3 — Parser and report | 4 | 0 | ⬜ |
| 4 — Classification and auto-profile | 6 | 0 | ⬜ |
| 5 — Test matrices | 6 | 0 | ⬜ |

---

## Phase 1 — Ring metrics (D1.1–D1.9)

| ID | Task | Status | Date | PR/commit | Evidence/notes |
|----|------|--------|------|-----------|----------------|
| D1.1 | `metrics.go`: `RingMetrics`/`ShardMetrics`/`MetricsSnapshot`/`Snapshot` (both modules) | ⬜ | — | — | — |
| D1.2 | `EnableMetrics`/`Metrics` API (A1 semantics) + failure-path hooks + design §5.2 update | ⬜ | — | — | — |
| D1.3 | `Writer.Backoffs()` (both modules) | ⬜ | — | — | — |
| D1.4 | v2 parity mirror | ⬜ | — | — | — |
| D1.5 | Exactness + `-race` invariants tests | ⬜ | — | — | — |
| D1.6 | Fuzz oracle extensions (metrics-enabled) | ⬜ | — | — | — |
| D1.7 | `metrics_bench_test.go` on/off variants | ⬜ | — | — | — |
| D1.8 | Overhead measurement (§8 rows 1–3) + fill design table | ⬜ | — | — | — |
| D1.9 | Phase gates | ⬜ | — | — | — |

## Phase 2 — Harness instrumentation (D2.1–D2.7)

| ID | Task | Status | Date | PR/commit | Evidence/notes |
|----|------|--------|------|-----------|----------------|
| D2.1 | `Packet.EnqueuedAt` + producer stamp | ⬜ | — | — | — |
| D2.2 | `nsHist` + boundary tests | ⬜ | — | — | — |
| D2.3 | Consumer histograms/counters (drain = exact counts, Q2) | ⬜ | — | — | — |
| D2.4 | Output lines + `-diag=false` (format freeze) | ⬜ | — | — | — |
| D2.5 | Pre-P2 + post-P2 fixtures into `integration-tests/testdata/` | ⬜ | — | — | ⚠ pre-P2 fixture must be captured **before** the Phase 2 merge |
| D2.6 | cmd golden test | ⬜ | — | — | — |
| D2.7 | End-to-end budget (§8 rows 4–5) + phase gates | ⬜ | — | — | — |

## Phase 3 — Parser and report (D3.1–D3.4)

| ID | Task | Status | Date | PR/commit | Evidence/notes |
|----|------|--------|------|-----------|----------------|
| D3.1 | Parser regexes + `Diagnostics` (backward compat asserted) | ⬜ | — | — | — |
| D3.2 | `TestResult` plumbing (validation untouched) | ⬜ | — | — | — |
| D3.3 | Report columns + strategy-table p99 | ⬜ | — | — | — |
| D3.4 | Phase gates | ⬜ | — | — | — |

## Phase 4 — Classification and auto-profile (D4.1–D4.6)

| ID | Task | Status | Date | PR/commit | Evidence/notes |
|----|------|--------|------|-----------|----------------|
| D4.1 | `Classification` + pure `Classify()` | ⬜ | — | — | — |
| D4.2 | Classifier tested against 2026-12 matrix fixtures | ⬜ | — | — | — |
| D4.3 | Auto-profile re-run (bound: 10/suite) + goroutine dump | ⬜ | — | — | — |
| D4.4 | Classification wired into report | ⬜ | — | — | — |
| D4.5 | Validation run (spinner-starved + consumer-drain-bound fire) | ⬜ | — | — | — |
| D4.6 | Phase gates | ⬜ | — | — | — |

## Phase 5 — Test matrices (D5.1–D5.6)

| ID | Task | Status | Date | PR/commit | Evidence/notes |
|----|------|--------|------|-----------|----------------|
| D5.1 | `contention-scaling` testset + make target | ⬜ | — | — | — |
| D5.2 | `shard-scaling` testset + make target | ⬜ | — | — | — |
| D5.3 | `consumer-scaling` testset + make target | ⬜ | — | — | — |
| D5.4 | Docs (integration-tests/README, Makefile) | ⬜ | — | — | — |
| D5.5 | Run all three; dated results into STRATEGY-TEST-ANALYSIS.md | ⬜ | — | — | — |
| D5.6 | Phase gates | ⬜ | — | — | — |

---

## Overhead measurements (design §8)

Protocol: interleaved A/B, `count=10`, paired medians via benchstat, machine
otherwise idle, scratch in `/tmp` with `GOFLAGS=-buildvcs=false`. Record the
command alongside each result.

| Row | Configuration | Budget | Measured | Date | Verdict |
|-----|---------------|--------|----------|------|---------|
| 1 | metrics off (default) | ≤ 2% median delta, p ≥ 0.05 | — | — | — |
| 2 | metrics on | documented honestly (expectation ≤ 3%) | — | — | — |
| 3 | metrics on allocations | 0 B/op, 0 allocs/op | — | — | — |
| 4 | Layer 2 end-to-end | ±1% vs 2026-12 matrix (800/1600/3200 cells), 0 drops | — | — | — |
| 5 | latency stamp cost | covered by row 4 | — | — | — |

## Decisions log

| ID | Decision | Rationale | Date | Task |
|----|----------|-----------|------|------|
| A1 | `EnableMetrics`: double-enable panics; enable-after-traffic documented as undercount-only | First-use detection needs a per-success store — violates "success path untouched" and §8 row 1 | 2026-12-25 | D1.2 |
| Q2 | Drain histogram = exact counts `[1001]uint64` | 8 KB, exact P50/P99/max, no interpolation; resolves design §13 Q2 | 2026-12-25 | D2.3 |
| A3 | Auto-profile bound = 10 degraded-cell re-runs per suite | Makes design §7.4's "bounded" explicit; excess cells listed as `not-reprofiled` | 2026-12-25 | D4.3 |

## Change log

- 2026-12-25 — Plan and status documents created; nothing implemented yet.
