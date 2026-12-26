# Implementation Status — Diagnostic Instrumentation

Tracks progress against [PLAN-DIAGNOSTIC-INSTRUMENTATION.md](PLAN-DIAGNOSTIC-INSTRUMENTATION.md)
(from [DESIGN-DIAGNOSTIC-INSTRUMENTATION.md](DESIGN-DIAGNOSTIC-INSTRUMENTATION.md)).
**This document is updated in the same PR as the work it tracks — never in a
separate docs-only commit.** Nothing is marked done without evidence.

Legend: ⬜ Not started · 🔄 In progress (note the branch) · ✅ Done (PR +
evidence) · ⏸ Blocked (reason) · 🔀 Amended (changed scope, rationale) ·
❌ Dropped (rationale)

Overall: **17 of 32 tasks done** · Phase 1 code-complete (D1.8/D1.9 overhead measurement pending an idle machine) · Phase 2 code-complete (D2.7 same gate) · Phase 3 complete · last updated 2026-12-25

| Phase | Tasks | Done | Status |
|-------|-------|------|--------|
| 1 — Ring metrics (v1+v2) | 9 | 7 | 🔄 D1.8 blocked on machine availability (see measurements) |
| 2 — Harness instrumentation | 7 | 0 | ⬜ |
| 3 — Parser and report | 4 | 0 | ⬜ |
| 4 — Classification and auto-profile | 6 | 0 | ⬜ |
| 5 — Test matrices | 6 | 0 | ⬜ |

---

## Phase 1 — Ring metrics (D1.1–D1.9)

| ID | Task | Status | Date | PR/commit | Evidence/notes |
|----|------|--------|------|-----------|----------------|
| D1.1 | `metrics.go`: `RingMetrics`/`ShardMetrics`/`MetricsSnapshot`/`Snapshot` (both modules) | ✅ | 2026-12-25 | this PR | `metrics.go`, `v2/metrics.go` — type landed as `Metrics` / `Metrics[T]` (revive rename, decision A5); `ShardMetrics` padded to one 64-byte line |
| D1.2 | `EnableMetrics`/`Metrics` API (A1 semantics) + failure-path hooks + design §5.2 update | ✅ | 2026-12-25 | this PR | hooks at all four `shard.write` failure returns + `TryRead`/`ReadBatchInto`; design §5.2 rewritten for A1 + A4 (success path literally untouched); tests: double-enable panics, late-enable undercounts |
| D1.3 | `Writer.Backoffs()` (both modules) | ✅ | 2026-12-25 | this PR | returns the native `int32` (decision A6); per-episode semantics asserted (fail→3, success→0, Reset→0) |
| D1.4 | v2 parity mirror | ✅ | 2026-12-25 | this PR | `v2/metrics.go`, hooks in `v2/ring.go`, `v2/writer.go`; full v2 suite + `-race` green |
| D1.5 | Exactness + `-race` invariants tests | ✅ | 2026-12-25 | this PR | `metrics_test.go` ×2: deterministic exact counters; pigeonhole asserts `fullRejected == N−1` **exactly** — casFailures has no honest lower bound without controlling interleaving (deviation from plan wording, recorded here); monotonic snapshots + `Writes == Reads + Len` under `-race` |
| D1.6 | Fuzz oracle extensions (metrics-enabled) | ✅ | 2026-12-25 | this PR | `FuzzWriteDrain` gains exact per-round accounting (`checkDrainMetrics`); `FuzzConcurrentMPSC` gains quiesced invariants at both exits (`checkMPSCMetrics`); both modules, corpus + 10–15s fuzz runs clean, incl. `-race` |
| D1.7 | `metrics_bench_test.go` on/off variants | ✅ | 2026-12-25 | this PR | `BenchmarkWrite{Single,4,32}Shard/{MetricsOff,MetricsOn}` + `BenchmarkMetricsContention/{Off,On}` in both modules; identical B/op and allocs/op between variants (the 7 B/op is the benchmark's own `any` boxing, present in both; absent in v2's typed benches) |
| D1.8 | Overhead measurement (§8 rows 1–3) + fill design table | 🔄 | — | — | **First run discarded** — machine contaminated by an unrelated workload (load average 61; 17× python + tshark + a nix go bootstrap); within-run degradation (TryRead 63.7→96.2 ns/op across iterations) and physically implausible deltas (+96% for one nil-check on a single-threaded path). Protocol requires an idle machine; re-run pending |
| D1.9 | Phase gates | 🔄 | — | — | vet/race/golangci ×2 tiers/gosec: green both modules (local). `nix flake check -L`: via this PR's CI job; local re-run deferred with D1.8 (machine loaded) |

## Phase 2 — Harness instrumentation (D2.1–D2.7)

| ID | Task | Status | Date | PR/commit | Evidence/notes |
|----|------|--------|------|-----------|----------------|
| D2.1 | `Packet.EnqueuedAt` + producer stamp | ✅ | 2026-12-25 | PR #15 | `cmd/ring/ring.go`: stamped on write-success path only (latency = queueing + drain, not pacing); pool reuse overwrites, no reset; negative deltas clamped (wall-clock step guard, tested) |
| D2.2 | `nsHist` + boundary tests | ✅ | 2026-12-25 | PR #15 | `cmd/ring/diagnostics.go` (64-bucket log2 + exact max/n); `TestNsBucketBoundaries`/`…PercentileExact`: p0 = bucket floor, p≥1 = exact max, single-bucket uniform p50/p25 exact by construction |
| D2.3 | Consumer histograms/counters (drain = exact counts, Q2) | ✅ | 2026-12-25 | PR #15 | `consumerDiag`: latency `nsHist`, drain `[1001]uint64`, wakes/idle/maxItems, insertNs/trimNs; `TestConsumerDiagWakeAndDrainPercentile` exact incl. rank-boundary cases |
| D2.4 | Output lines + `-diag=false` (format freeze) | ✅ | 2026-12-25 | PR #15 | `[stats]` gains trailing `casFail=%d fullReject=%d idleWakes=%d` (pre-P2 format stays a prefix — verified against `statsRe` on the live line); final block per design §6.3; `-diag=false` verified: 0 diagnostic lines in a 3s run; shutdown-timeout path skips the block (live consumer owns plain fields) |
| D2.5 | Pre-P2 + post-P2 fixtures into `integration-tests/testdata/` | ✅ | 2026-12-25 | PR #15 | `ring-pre-p2.log` captured from a **current-main build** (`32a1761`, pre-P2 by definition) **before** the Phase 2 merge; `ring-post-p2.log` from the Phase 2 branch build. Both: `/tmp/ring-{pre,post}p2` binary, `-producers=4 -rate=10 -ringShards=4 -frequency=10 -btreeSize=2000 -duration=3s`, defaults otherwise (debugLevel 3, diag on for post-P2) |
| D2.6 | cmd golden test | ✅ | 2026-12-25 | PR #15 | `TestFormatDiagStatsGolden` pins `formatDiagStats` to `cmd/ring/testdata/diag_block.golden` (regenerate with `go test ./cmd/ring -run TestFormatDiagStatsGolden -args -update`); `TestPrintFinalStatsDiagSuppression` pins the nil-diag contract |
| D2.7 | End-to-end budget (§8 rows 4–5) + phase gates | 🔄 | — | — | Code complete; measurement deferred with D1.8 (machine load avg ~36; procedure in this doc §“Deferred D1.8 re-run”). Gates: vet/race (cmd)/golangci ×2 tiers/gosec green locally; both modules' suites green; `nix flake check -L` via this PR's CI |

## Phase 3 — Parser and report (D3.1–D3.4)

| ID | Task | Status | Date | PR/commit | Evidence/notes |
|----|------|--------|------|-----------|----------------|
| D3.1 | Parser regexes + `Diagnostics` (backward compat asserted) | ✅ | 2026-12-25 | PR #16 | `parser.go`: `ringMetricsRe`/`drainRe`/`latencyNsRe`/`consumerRe` (all unanchored) + `ParsedMetrics.Diagnostics *Diagnostics` (lazy alloc). `TestParseDiagnostics{PreP2,PostP2}Fixture`: pre-P2 → nil Diagnostics, all legacy fields intact; post-P2 → every field exact vs fixture. `TestParseDiagnosticsGarbageSafe` + `…AppendedFields` (forward-compat) |
| D3.2 | `TestResult` plumbing (validation untouched) | ✅ | 2026-12-25 | PR #16 | Diagnostics flow via `ParsedMetrics` (already inside `TestResult`); `StrategyMetrics` gains `DiagCount`/`MaxLatencyP99Ns`/`TotalCasFail` (pre-P2 results contribute nothing — asserted). `TestValidateIgnoresDiagnostics`: identical verdicts+messages with/without Diagnostics |
| D3.3 | Report columns + strategy-table p99 | ✅ | 2026-12-25 | PR #16 | `TestResultView.{LatencyP99Ns,LatencyP99,Classification,Diagnostics}`; integration report: Diagnostics column + per-case diagnostics row; strategy/GOMAXPROCS/matrix tables + simple report: MaxP99 column. `make test-strategy-quick` 3/3 PASS, MaxP99 10.76–13.31 ms, rendered: https://gist.github.com/randomizedcoder/38da4e0ca9dd91fb126d49e820c3c2f3 |
| D3.4 | Phase gates | ✅ | 2026-12-25 | PR #16 | `go vet`/`go test` (full, incl. -short Nix set)/golangci ×2 tiers/gosec (0 issues, 1 known nosec) green; `nix flake check -L` via this PR's CI. Render tests: `TestReportRenders{Diagnostics,WithoutDiagnostics}`, `TestStrategyReportRendersP99` |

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

A 2026-12-25 baseline-vs-branch run was **discarded without recording**:
the machine was running an unrelated workload (load average 61) and the
samples degrade within the run — deltas of +96% (single-threaded `TryRead`)
and −73% (`WriteContention`, ±113%) are physically implausible for the
diff (nil-check loads). The protocol requires an idle machine; D1.8 re-runs
when one is available. Allocation counts from that run remain valid
evidence (they are load-independent): identical B/op and allocs/op between
baseline and branch on every benchmark.

**Re-run procedure** (D1.8, requires 1-min load average < ~3 for the whole
run, ~15 min):

```bash
# Row 1 — baseline (main) vs this branch, interleaved per run to cancel drift:
git worktree add --detach /tmp/metrics-baseline main
for i in $(seq 10); do
  (cd /tmp/metrics-baseline && GOFLAGS=-buildvcs=false go test -run XXX \
    -bench '^(BenchmarkWrite|BenchmarkTryRead|BenchmarkWriteContention)$' \
    -benchmem -count=1 . >> /tmp/base-v1.txt)
  (cd <branch-worktree> && GOFLAGS=-buildvcs=false go test -run XXX \
    -bench '^(BenchmarkWrite|BenchmarkTryRead|BenchmarkWriteContention)$' \
    -benchmem -count=1 . >> /tmp/new-v1.txt)
done
GOFLAGS=-buildvcs=false go run golang.org/x/perf/cmd/benchstat@latest /tmp/base-v1.txt /tmp/new-v1.txt

# Row 2 — on vs off, same binary (Off/On sub-benches interleave within each count):
GOFLAGS=-buildvcs=false go test -run XXX -bench 'BenchmarkWrite(SingleShard|4Shards|32Shards)$|BenchmarkMetricsContention' \
  -benchmem -count=10 . | tee /tmp/pairs.txt
grep MetricsOff /tmp/pairs.txt > /tmp/off.txt; grep MetricsOn /tmp/pairs.txt > /tmp/on.txt
GOFLAGS=-buildvcs=false go run golang.org/x/perf/cmd/benchstat@latest /tmp/off.txt /tmp/on.txt

# v2 mirrors both (typed rings; `go -C v2` for the branch runs).
```

Verdicts: row 1 ≤ 2% median delta with p ≥ 0.05 on every benchmark; row 2
documented as measured; row 3 asserts 0 B/op / 0 allocs/op deltas between
variants. Record results here and fill design §8.

## Decisions log

| ID | Decision | Rationale | Date | Task |
|----|----------|-----------|------|------|
| A1 | `EnableMetrics`: double-enable panics; enable-after-traffic documented as undercount-only | First-use detection needs a per-success store — violates "success path untouched" and §8 row 1 | 2026-12-25 | D1.2 |
| Q2 | Drain histogram = exact counts `[1001]uint64` | 8 KB, exact P50/P99/max, no interpolation; resolves design §13 Q2 | 2026-12-25 | D2.3 |
| A3 | Auto-profile bound = 10 degraded-cell re-runs per suite | Makes design §7.4's "bounded" explicit; excess cells listed as `not-reprofiled` | 2026-12-25 | D4.3 |
| A4 | `Writes` is derived in `Snapshot` as `Reads + Len`, not counted on the success path | A locked add per successful write would dominate the §8 row-2 budget; the derivation is exact at quiesce (the harness prints metrics only at shutdown) and makes "success path untouched" literally true. Exact even for pre-enable writes (Len is enable-independent) | 2026-12-25 | D1.1/D1.2 |
| A5 | Type renamed `RingMetrics` → `Metrics` (`Metrics[T]` in v2) | revive: `ring.RingMetrics` stutters; fixed in source per repo rules, design + plan updated | 2026-12-25 | D1.1 |
| A6 | `Writer.Backoffs()` returns `int32`, not `uint32` | gosec G115 (int32→uint32 conversion); returning the counter's native type is the honest fix — no dead guard branch, no suppression | 2026-12-25 | D1.3 |

## Change log

- 2026-12-25 — Phase 1 code complete (D1.1–D1.7): metrics API + hooks in
  both modules, exact/race/pigeonhole tests, fuzz-oracle extensions,
  on/off benchmark pairs. All lint tiers + gosec clean. D1.8 overhead
  measurement pending an idle machine (first run discarded — contamination
  documented above). Decisions A4–A6 recorded.
