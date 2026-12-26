# Implementation Status — Diagnostic Instrumentation

Tracks progress against [PLAN-DIAGNOSTIC-INSTRUMENTATION.md](PLAN-DIAGNOSTIC-INSTRUMENTATION.md)
(from [DESIGN-DIAGNOSTIC-INSTRUMENTATION.md](DESIGN-DIAGNOSTIC-INSTRUMENTATION.md)).
**This document is updated in the same PR as the work it tracks — never in a
separate docs-only commit.** Nothing is marked done without evidence.

Legend: ⬜ Not started · 🔄 In progress (note the branch) · ✅ Done (PR +
evidence) · ⏸ Blocked (reason) · 🔀 Amended (changed scope, rationale) ·
❌ Dropped (rationale)

Overall: **26 of 32 tasks done** · All five phases code-complete · Measurements pending an idle machine (load 17–29 on 24 cores): D1.8/D1.9 overhead, D2.7 end-to-end budget, D4.2 fresh fixture + D4.5 classification runs, D5.5 scaling-matrix results · last updated 2026-12-25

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
| D4.1 | `Classification` + pure `Classify()` | ✅ | 2026-12-25 | PR #17 | `classifier.go`: 5 rules ordered per design §7.2, fixed confidence tags (high = verified, low = hypothesis), evidence strings carrying the measured values; 16-case table-driven test incl. order precedence, degraded precondition, and every rule's reject path. **Rule correction (A8)**: spinner condition is `producers > GOMAXPROCS`, not the design's `≥ 2·GOMAXPROCS` — the verified cells are 16 held / 32 collapsed on 24 procs (1.33×); design §7.2 row corrected |
| D4.2 | Classifier tested against 2026-12 matrix fixtures | 🔄 | 2026-12-25 | PR #17 | `matrix-32p-spinthenyield-100mb.log` (spinner-starved fires from configuration alone, high confidence) + `matrix-16p-nextshard-200mb.log` (pre-P2 log → undetermined with the no-diagnostics reason named — never guessed) committed from the PR-#11 matrix logs. The consumer-drain-bound **fires-on-real-log** assertion needs a fresh-binary degraded fixture (deferred with D4.5); fires now on the 2320-ceiling synthetic in the table test |
| D4.3 | Auto-profile re-run (bound: 10/suite) + goroutine dump | ✅ | 2026-12-25 | PR #17 | `maybeAutoProfile`/`shouldAutoProfile` (bound A3 = 10 cells/suite, budget unit test); cmd/ring writes `goroutine-dump.txt` via contained root on both shutdown paths when `-profile` set. `TestAutoProfileDegradedCell` (23s, real binary): degraded cell → cpu+heap `.pprof` captured + dump found + original result preserved |
| D4.4 | Classification wired into report | ✅ | 2026-12-25 | PR #17 | `convertTestResult` calls `Classify`; view gains `Evidence`; Diagnostics column shows `name (confidence)`; per-case row renders evidence lines above the diagnostic fields; render tests assert both |
| D4.5 | Validation run (spinner-starved + consumer-drain-bound fire) | 🔄 | — | — | Deferred: machine load 17–29 on 24 cores (same gate as D1.8). Procedure: build fresh `./cmd/ring`, run 32p×100Mb/s SpinThenYield 10s (expect spinner-starved) and 16p×200Mb/s NextShard 10s (expect consumer-drain-bound), classify via `Classify`, record report excerpt here; the 16p log doubles as the D4.2 fresh fixture |
| D4.6 | Phase gates | ✅ | 2026-12-25 | PR #17 | vet/race/tests (full + -short)/golangci ×2 tiers/gosec (0 issues, 1 known nosec) green; `nix flake check -L` via this PR's CI; cmd golden regenerated for the Shards line |

## Phase 5 — Test matrices (D5.1–D5.6)

| ID | Task | Status | Date | PR/commit | Evidence/notes |
|----|------|--------|------|-----------|----------------|
| D5.1 | `contention-scaling` testset + make target | ✅ | 2026-12-25 | PR #18 | `ContentionScalingTestCases()`: 4p×100/8p×50/16p×25/32p×12.5 (constant 400 Mb/s), 6 strategies × 4 cells = 24 cases, 10s each, f=5ms, shards=producers; `TestContentionScalingSet` pins the sweep |
| D5.2 | `shard-scaling` testset + make target | ✅ | 2026-12-25 | PR #18 | `ShardScalingTestCases()`: 8p×100 Mb/s, RingShards 8/16/32/64, 24 cases; per-shard casFail spread is the measurement (Shards line); `TestShardScalingSet` |
| D5.3 | `consumer-scaling` testset + make target | ✅ | 2026-12-25 | PR #18 | `ConsumerScalingTestCases()`: 16p×100 Mb/s, Frequency 5/10/20/50 ms, 24 cases (predicted ceilings 2320/1160/580/232 Mb/s); `TestConsumerScalingSet` |
| D5.4 | Docs (integration-tests/README, Makefile) | ✅ | 2026-12-25 | PR #18 | `make test-{contention,shard,consumer}-scaling` + .PHONY + help; README gains the scaling-testsets table (swept axis / fixed / question answered); NOT wired to CI per plan (smoothness-flake precedent) |
| D5.5 | Run all three; dated results into STRATEGY-TEST-ANALYSIS.md | 🔄 | — | — | Deferred: needs an idle machine (same gate as D1.8/D4.5; load 17–29 on 24 cores at time of writing). Procedure: `make test-contention-scaling && make test-shard-scaling && make test-consumer-scaling` sequentially on an idle machine; append dated sections with method + measured numbers only — SpinThenYield cliff as a curve (contention set), ceiling-vs-cadence as a curve (consumer set), per-shard spread vs shard count (shard set) |
| D5.6 | Phase gates | ✅ | 2026-12-25 | PR #18 | vet/tests (-short)/golangci ×2 tiers/gosec (0 issues, 1 known nosec) green; `nix flake check -L` via this PR's CI. `strategyTestSet` helper preserves the strategy runner's fallback semantics (pinned by `TestScalingSetsRegistered`) |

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
| A7 | `Shards:` per-shard line added to the final diagnostic block (Phase 4) | shard-imbalance (§7.2) and Phase 5 shard-scaling need per-shard casFail spread; appended after the frozen lines so pre-Phase-4 logs parse with the fields absent; design §6.3 amended | 2026-12-25 | D4.1/D4.3 |
| A8 | spinner-starved condition = `producers > GOMAXPROCS` (corrected from design's `producers ≥ 2·GOMAXPROCS`) | The design's own verified cells contradict ≥2×: 16 producers held rate and 32 collapsed with default GOMAXPROCS on the 24-core run machine (1.33× oversubscription). Strict oversubscription matches both data points; design §7.2 row corrected | 2026-12-25 | D4.1 |
| A9 | Drain capacity uses `itemsP99` (not P50 or max) | The verified ceiling mechanism is ReadBatch(1000) × wake rate; P99 is the robust tail (max is one-wake noise, P50 underestimates a saturated consumer) | 2026-12-25 | D4.1 |

## Change log

- 2026-12-25 — Phase 1 code complete (D1.1–D1.7): metrics API + hooks in
  both modules, exact/race/pigeonhole tests, fuzz-oracle extensions,
  on/off benchmark pairs. All lint tiers + gosec clean. D1.8 overhead
  measurement pending an idle machine (first run discarded — contamination
  documented above). Decisions A4–A6 recorded.
