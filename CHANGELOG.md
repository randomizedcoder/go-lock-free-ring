# Changelog

All notable changes to this project are documented here. The repository
hosts two Go modules; the root module (`github.com/randomizedcoder/
go-lock-free-ring`, tagged `vX.Y.Z`) and the generics module
(`github.com/randomizedcoder/go-lock-free-ring/v2`, tagged
`v2/vX.Y.Z` — the prefix the Go module proxy requires for a nested
module).

The format follows [Keep a Changelog](https://keepachangelog.com); the
project uses semantic versioning.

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
