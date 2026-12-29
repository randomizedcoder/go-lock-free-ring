# Changelog

All notable changes to this project are documented here. The repository
hosts two Go modules; the root module (`github.com/randomizedcoder/
go-lock-free-ring`, tagged `vX.Y.Z`) and the generics module
(`github.com/randomizedcoder/go-lock-free-ring/v2`, tagged
`v2/vX.Y.Z` — the prefix the Go module proxy requires for a nested
module).

The format follows [Keep a Changelog](https://keepachangelog.com); the
project uses semantic versioning.

## [v1.3.0] — 2026-12-28

### Added

- `ShardedRingReader` (PLAN-PERFORMANCE-NEXT Phase A.1):
  `(*ShardedRing).NewReader(group, groups)` returns a reader owning the
  contiguous shard block [group·S/groups, (group+1)·S/groups), extending
  the single-consumer model to N concurrent readers over disjoint
  blocks — every shard keeps exactly one draining goroutine, so the
  lock-free per-shard read path is unchanged. Per-reader start rotation
  mirrors `readStartShard` within each block. `ReadBatch`/
  `ReadBatchInto` per reader, same semantics as the ring-level walk.
  Readers must be active exclusively of the ring-level consumer
  methods; consumer-side metrics are atomic so multiple readers
  account into one container.
- `cmd/ring -readers=N` (PLAN-PERFORMANCE-NEXT Phase A.2): fan the
  consumer out to N reader goroutines, each owning a contiguous shard
  block via `ShardedRingReader` — one wake ticker signals all readers,
  preserving the wake-cadence model (N × drain capacity per wake). Each
  reader inserts into its own B-tree. Default 1 is the exact
  single-consumer path of record, untouched. Requires `-diag=false` (the
  diagnostic instrumentation is single-consumer by design) and
  `-readers` must divide `-ringShards` evenly.

### Changed

- Consumer-side metrics (`Reads`, `DrainWakeups`, `DrainIdle`) are now
  atomic so multiple readers may account into the same container
  (Phase A.1). The increments remain one per wake and one per drained
  batch — never per item — so the measured overhead shape (DESIGN §8) is
  unchanged; `Metrics.Snapshot` is now race-free while consumers run
  (the `Writes` derivation still requires quiesced producers for
  exactness). The write path is untouched.

- `cmd/ring -strategy=Auto` (PLAN-PERFORMANCE-NEXT Phase C.1):
  resolves the retry strategy from the machine shape at startup —
  `producers ≤ 0.75 × GOMAXPROCS → SpinThenYield` (undersubscribed:
  take the latency win), `else AdaptiveBackoff` (oversubscribed:
  spinners compete with producers for cores; AdaptiveBackoff holds the
  ceiling). The choice and its rule inputs are logged at startup. The
  constant was a conservative interpolation of the measured collapse
  table; Phase C.2 has now pinned the boundary on the 24-thread and
  Apple classes — STY holds at ratios ≤ 0.83 (homogeneous) / 0.80
  (heterogeneous) and collapses at ≥ 1.00 / 1.07, a monotone
  producers/GOMAXPROCS ratio on both architectures — validating 0.75
  with margin (see STATUS-PERFORMANCE-NEXT.md and
  STRATEGY-TEST-ANALYSIS.md).

- Paired v1/v2 drain benches (PLAN-PERFORMANCE-NEXT Phase D):
  `drain_cycle_bench_test.go` (root), identical in shape and pacing to
  the v2 module's. Micro: `BenchmarkProduceDrainCycle` — 1000 writes
  across 16 shards plus one `ReadBatchInto(1000)` per op. Macro:
  `BenchmarkConsumerCell16p5ms` — the consumer suite's 16×100 Mb/s,
  5 ms cadence cell in a 10 s bench (one iteration per run,
  `-benchtime=1x`), with the data-generator's absolute-target busy-wait
  pacer and a `writeWithSleepBackoff` replica so the bench reproduces
  harness dynamics. Measured outcome (recorded in
  STATUS-PERFORMANCE-NEXT.md): typed drain is ~5% cheaper per item but
  does not move the cadence ceiling — the decline rule closed Phase D.

## [v2.2.0] — 2026-12-28

### Added

- `Reader[T]` (PLAN-PERFORMANCE-NEXT Phase A.5, the typed mirror of
  v1's `ShardedRingReader`): `(*Ring[T]).NewReader(group, groups)`
  returns a reader owning the contiguous shard block
  [group·S/groups, (g+1)·S/groups), extending the single-consumer
  model to N concurrent readers over disjoint blocks with zero boxing
  (v is a T, not an `any`). Same validation, block geometry, and
  per-reader rotation as v1.

### Changed

- v2 consumer-side metrics (`Reads`, `DrainWakeups`, `DrainIdle`) are
  now atomic, with the same per-wake cost shape as v1 (never per item);
  `Snapshot` is race-free while readers run.
- v2 gains the paired drain bench
  (`v2/drain_cycle_bench_test.go`, Phase D): `Ring[*packet]` drains ~5%
  cheaper per item than v1/`Ring[any]` in the micro cycle, with the
  macro cadence ceiling identical across all three — typed drain does
  not move the ceiling.

## [v1.2.0] — 2026-12-26

Root module. The shard-scaling campaign
([PLAN-SHARD-SCALING.md](documentation/PLAN-SHARD-SCALING.md)): the
64-shard collapse is resolved, its classifier verdict shipped, and the
matrices now cover four machine classes. The library API is unchanged
from v1.1.0; the changes are the `cmd/ring` harness, the
`integration-tests` classifier, and documentation. (The nested v2 module
is unchanged since v2.1.0 — no v2 tag for this release.)

### Fixed

- `cmd/ring` ring auto-size no longer couples total capacity to the
  consumer's wake interval: a per-shard depth floor sizes the ring so
  each home shard can absorb one producer's arrivals between wakes
  (`ring 1024 → 8192` for the 8-producer 64-shard cell; `256 → 2048`
  at a 1 ms wake). With stay-on-shard strategies this removes the
  collapse from 18% to 99.6–100.0% of expected rate on every machine
  class measured (2-core, 4-thread, 6-thread SMT); an explicit
  `-ringSize` still overrides the floor — by design, and the classifier
  names the resulting signature.

### Added

- Classifier verdict `shard-harvest-cap` (advisory, pure, tested):
  names the resolved shard-scaling signature — achieved far below the
  consumer's own drain capacity, full rejections present but bounded
  (blocked-and-sleeping producers: 0.13–0.61 rejects/write, versus
  3–273 for movers and spinners), casFail quiet, ring near empty in
  tail stats. Validated out-of-sample on 144 suite cells across two new
  machine classes: zero false positives.
- Compound verdict `consumer-drain-bound+spinner-starved`: when the
  consumer-drain-bound signature closes and the spinner condition
  (SpinThenYield, producers > GOMAXPROCS) holds simultaneously, both
  are named instead of silently preferring the first.
- Machine-class sweep (D.1): the strategy matrices now cover 2-core,
  4-thread SMT (2 physical cores), 6-thread SMT (3 physical cores),
  and 24-core — consumer cadence ceilings are machine-class invariant
  (±1%); the 2-core mover variance collapses on ≥4 threads;
  SpinThenYield drops are non-monotonic in GOMAXPROCS (recorded as a
  measured observation, mechanism untested).
- README configuration guidance for stay-on-shard strategies (shard
  count vs depth, the collapse formula, the `-backoff` lever).

## [v2.1.0] — 2026-12-26

Generics module. Same diagnostics suite as v1.1.0, typed.

### Added

- Opt-in runtime diagnostics: `Ring[T].EnableMetrics()`, `Metrics() *Metrics[T]`,
  and `Metrics[T].Snapshot() MetricsSnapshot` — write-path counters
  (writes, casFail, slotContended, staleSnap, fullRejected), consumer
  drain counters (reads, drainWakeups, drainIdle), per-write latency
  percentiles (p50/p99/p999/max), per-shard failure counters, and a drain
  batch histogram. Zero allocations on the instrumented paths.
- The `vX.Y.Z` tag convention for the nested v2 module (plain tags, as
  v2.0.0 always was). Verified: the module proxy resolves
  `go get …/v2@vX.Y.Z` against the plain tag (its `.info` for v2.0.0
  carries `"Ref":"refs/tags/v2.0.0"`), while the `v2/vX.Y.Z` nested-prefixed
  form is refused (`unknown revision`). Plain `v2.x` tags do not pollute
  the root module's version list — a v2 tag is invalid for the root
  module path, and the proxy filters it out (verified: root list shows
  only v1.x despite `v2.0.0` existing). `v2/v2.0.0` and `v2/v2.1.0` are
  also pushed as belt-and-braces for tooling that enumerates the nested
  form.

### Performance

- Metrics off (default): `WriteContention` +4.1% (~0.8 ns/op, 2-core
  shape) from the retry-loop failure counters — irreducible given the
  opt-in-runtime design; every uncontended benchmark is unchanged.
  Metrics on adds ≤0.5% and 0 B/op. Full attribution chain and budget
  table: DESIGN-DIAGNOSTIC-INSTRUMENTATION.md §8.

## [v1.1.0] — 2026-12-26

### Added

- Opt-in runtime diagnostics: `ShardedRing.EnableMetrics()`,
  `Metrics() *Metrics`, and `Metrics.Snapshot() MetricsSnapshot` —
  write-path counters (writes, casFail, slotContended, staleSnap,
  fullRejected), consumer drain counters (reads, drainWakeups,
  drainIdle), per-write latency percentiles (p50/p99/p999/max),
  per-shard failure counters, and a drain batch histogram. Zero
  allocations on the instrumented paths.
- `cmd/ring` flags: `-diag` (default true; `-diag=false` for clean A/B
  baselines), `-profile` (cpu/heap pprof modes), and the
  `=== Diagnostic Statistics ===` report block including per-shard
  failure spread (`Shards:` line) and a goroutine dump on shutdown.
- `integration-tests` test harness: `-report` mode aggregating per-case
  throughput/drops, an advisory bottleneck classifier
  (`Classify`: consumer-drain-bound, spinner-starved,
  writer-contention, shard-imbalance — with evidence and confidence,
  never affecting pass/fail), automatic pprof capture of degraded
  cells, and three one-axis scaling testsets (`contention-`,
  `shard-`, `consumer-scaling`; `make test-*-scaling`).

### Performance

- Metrics off (default): `WriteContention` +4.1–4.2% (~0.8 ns/op,
  2-core shape) from the retry-loop failure counters — irreducible given
  the opt-in-runtime design; Write/TryRead unchanged (paired A/B,
  p ≥ 0.19). Metrics on adds ≤0.5% and 0 B/op over off. End-to-end
  harness overhead ≤0.16% with 0 drops on the 800/1600/3200 Mb/s
  cells. Full attribution chain and budget table:
  DESIGN-DIAGNOSTIC-INSTRUMENTATION.md §8.

### Documentation

- DESIGN / PLAN / STATUS diagnostic-instrumentation docs with the
  measured overhead budget (§8) and rule-order note (§7.2).
- STRATEGY-TEST-ANALYSIS.md: matrix re-verified (2026-12), plus dated
  2-core scaling matrices (hp5) — drain-ceiling model confirmed within
  ~1–1.5%; new finding: stay-on-shard strategies collapse to 10–18% at
  64 shards on narrow machines while shard-movers hold ~790 Mb/s.

## [v2.0.0] — 2026-12-25

The v2 module: `github.com/randomizedcoder/go-lock-free-ring/v2` — the
same sharded lock-free MPSC ring buffer, with the value type
parameterized. The v1 API is preserved by alias, so every existing call
site compiles unchanged.

## [v1.0.5] — 2026-12-25

Roadmap close-out: sizeMask P3.1 optimization, G115-safe integer
conversions, fuzz-oracle hardening, Nix build/test support (flake
checks, lint tiers, fuzz-all), documentation alignment. See
IMPROVEMENTS.md for the full 26-item record.
