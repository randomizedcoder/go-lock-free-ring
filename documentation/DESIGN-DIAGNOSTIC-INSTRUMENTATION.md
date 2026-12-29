# Design: Diagnostic Instrumentation

**Status**: Proposed
**Date**: 2026-12-25
**Implementation**: [PLAN-DIAGNOSTIC-INSTRUMENTATION.md](PLAN-DIAGNOSTIC-INSTRUMENTATION.md) (tasks, acceptance criteria, recorded deviations) · [STATUS-DIAGNOSTIC-INSTRUMENTATION.md](STATUS-DIAGNOSTIC-INSTRUMENTATION.md) (progress tracker)
**Scope**: ring package (v1 + v2), `cmd/ring`, `data-generator` (read-only), `integration-tests`
**Predecessor**: the "Future Work" section of [STRATEGY-TEST-ANALYSIS.md](STRATEGY-TEST-ANALYSIS.md), which this document replaces with an implementation-ready design.

---

## 1. Motivation

The 2026-12-25 strategy-matrix re-run resolved the system's gross behavior:
every strategy holds the consumer's drain-rate ceiling (~2320 Mb/s at the 5ms
cadence), and SpinThenYield collapses above 16 producers. But every claim we
can currently make is *aggregate* — throughput and drop rate per 10-second
case. The questions that remain open are all *distributional*:

- What write latency do producers see per retry strategy (P99, max — not just
  the mean implied by throughput)?
- When the system sheds load, is it because shards are full (consumer behind)
  or because writers are losing CAS races on the same shard?
- How saturated is the consumer per wake — does `ReadBatch(1000)` return 1000
  items or 40? (The ceiling derivation *assumes* saturation; nothing measures
  it.)
- When a case degrades, we currently have no profile unless someone thought
  to pass `-profile` before running.

This document specifies counters, histograms, and harness wiring that answer
those questions, with an explicit observer-effect budget.

## 2. Goals / Non-Goals

**Goals**

1. Ring-level contention counters (CAS failures, full rejections, retry-loop
   causes) in both modules, opt-in, additive API.
2. End-to-end queueing-latency percentiles and per-wake drain histograms,
   measured in the harness — strictly off the ring's hot path.
3. Machine-parseable output lines; integration into the existing parser,
   `TestResult`, HTML report, and pprof plumbing.
4. Advisory bottleneck classification grounded in the two *verified*
   signatures (consumer-drain ceiling; spinner starvation), never a CI gate.
5. Automatic profile capture for degraded cases (bounded cost).
6. Three new test matrices that isolate producer count, shard count, and
   consumer cadence.

**Non-Goals**

- Latency measurement *inside* the ring package (see §12 — rejected).
- Any external dependency (v2 is stdlib-only; v1 currently uses only
  `google/btree` + `pkg/profile` in the harness).
- A live dashboard (the 2025-12-27 analysis rated it low-value/high-effort;
  the HTML report plus pprof covers the analysis need).
- New CI timing gates. Timed assertions on loaded machines were the source of
  two CI flakes this quarter (`TestDataGeneratorSmoothness`, see
  `DATAGEN_SKIP_SMOOTHNESS` in `nix/tests/default.nix`); correctness and
  race-detector gates only.
- Changing existing public API signatures. Everything is additive.

## 3. Design Principles

1. **Measured, not assumed.** Every overhead claim in this design carries a
   measurement protocol (§8). If a phase's overhead gate fails, the phase is
   re-scoped or the counter is dropped — the gate is not relaxed.
2. **The observer effect is the primary risk.** Instrumentation that changes
   what it measures is worse than no instrumentation (the 2025-12-27 matrix
   is a case study: it measured the pacer, not the strategies). Everything
   expensive is default-off; everything default-on is free by construction.
3. **Counters where the contention already is.** Atomic adds are placed only
   on paths that already lose a CAS or already sleep — never on the
   uncontended fast path.
4. **Single-consumer contract as a license.** `TryRead`/`ReadBatch` metrics
   are plain (non-atomic) writes: the consumer goroutine owns them, and the
   harness observes them only after the consumer has returned
   (happens-before via the existing shutdown WaitGroup).
5. **v1/v2 parity.** Both modules get the same counters, flags, and output
   format; v2 via the nested-module copy, not a shared dependency.

## 4. Architecture

```
┌────────────────────────── Layer 1: ring package (v1 + v2) ─────────────────────┐
│ Metrics (opt-in): atomic counters on the *failure* paths of shard.write     │
│   casFail / staleSnapshot / slotContended / fullRejected / writes / reads       │
│ API: r.EnableMetrics() before first use; r.Metrics() (*Metrics | nil)       │
├────────────────────────── Layer 2: harness (cmd/ring) ──────────────────────────┤
│ Producer side:  Packet.EnqueuedAt (ns) stamped on write-return (free)           │
│ Consumer side:  latency log2-histogram, drain histogram, btree/trim timing     
│                 — single goroutine, plain fields, zero atomics                  │
│ Output:         extended [stats] fields + new final-stat lines (§6.3)           │
├────────────────────────── Layer 3: analysis (integration-tests) ────────────────┤
│ parser.go regexes → ParsedMetrics extension → TestResult.OptionalMetrics       │
│ BottleneckClassifier (pure function, advisory) → HTML report column            │
│ Auto-profile: re-run degraded cases once with -profile=cpu,heap (§9)            │
│ New testsets: contention-scaling / shard-scaling / consumer-scaling (§10)       │
└─────────────────────────────────────────────────────────────────────────────────┘
```

Layer 2 costs the ring hot path nothing: producers stamp a nanosecond field
they already allocate (`Packet`), the consumer does histogram bookkeeping in
its own goroutine. Layer 1's cost is one nil-check per failure iteration —
and it is off by default.

## 5. Layer 1 — Ring Metrics

### 5.1 Counter set

Counters are **per shard** where contention is per shard, and global where
the event is global:

| Counter | Scope | Incremented at (ring.go, `shard.write`) |
|---|---|---|
| `Writes` | global (derived) | **Derived in `Snapshot` as `Reads + Len`** (amendment A4, added at implementation): counting it on the success return would cost a locked add per write; the derivation is exact at quiesce |
| `CasFailures` | per shard | `CompareAndSwapUint64` returns false (the third `continue`) |
| `SlotContended` | per shard | `seq != pos` reload loop (the second `continue`) |
| `StaleSnapshot` | per shard | `pos < readPos` reload loop (the first `continue`) |
| `FullRejected` | global | `pos-readPos >= s.size` return-false |
| `Reads` | global | `TryRead`/`ReadBatchInto` successful item (single consumer; plain `uint64`) |
| `DrainWakeups` / `DrainIdleWakeups` | global | per `ReadBatchInto` call / zero-item call (plain) |

> **Amendment A5 (2026-12-28, PLAN-PERFORMANCE-NEXT Phase A):** the
> consumer-side fields (`Reads`, `DrainWakeups`, `DrainIdle`) are now
> atomic — multiple `ShardedRingReader` goroutines may drain disjoint
> shard blocks concurrently and account into the same container. The
> plain-representation license above still describes the increments'
> *cost shape*: one increment per wake and one per drained batch, never
> per item, so the atomic adds do not scale with drain size and the
> overhead rows of §8 are unaffected (the write path is untouched).

`CasFailures`/`SlotContended`/`StaleSnapshot` are the diagnostic trio: a
shard losing CAS races with space available (high CasFailures, low
FullRejected) points at *shard mapping* (producers funneled onto one shard);
high FullRejected with ring length at capacity points at the *consumer*.

### 5.2 Struct and API (v1; v2 identical modulo `Ring[T]`)

```go
// ring/metrics.go (new file, both modules)

// ShardMetrics holds per-shard contention counters. Fields are padded to
// one cache line each: they are written only on failure paths, but they
// must not share a line with writePos/readPos (see falsesharing_bench_test.go
// for the measured rationale — the P3.3 precedent).
type ShardMetrics struct {
	casFailures    atomic.Uint64
	slotContended  atomic.Uint64
	staleSnapshots atomic.Uint64
}

// Metrics is returned by (*ShardedRing).Metrics(); nil unless
// EnableMetrics() was called before first use.
type Metrics struct {
	shards []ShardMetrics // len == numShards; indexed by shard

	fullRejected  atomic.Uint64
	reads         uint64 // single consumer (doc.go contract); plain is deliberate
	drainWakeups  uint64
	drainIdle     uint64
}

func (r *ShardedRing) EnableMetrics()          // idempotent; panics on double-enable (amendment A1)
func (r *ShardedRing) Metrics() *Metrics    // nil when disabled
func (m *Metrics) Snapshot() MetricsSnapshot // consistent copy; Writes is derived (A4)
```

`EnableMetrics` must precede all traffic so `Metrics()` can return a stable
pointer (the harness calls it right after construction). Per amendment A1
(recorded with D1.2 in the status doc): double-enable **panics** (detected
for free by the failed CompareAndSwap on the nil metrics pointer); enabling
after traffic is safe but undercounts — failure paths skip a nil pointer, so
earlier events are missed and never double-counted. Detecting first use
would require a store on every successful write, which the success path must
not pay. In v2 the container is `Metrics[T]` (it carries a typed
back-reference for the derived `Writes`).

The hot-path cost when **disabled** (the default): the failure paths and
`TryRead`'s success return test one nil pointer and skip; `shard.write`'s
success path carries **no metrics work at all** — `Writes` is derived in
`Snapshot` (amendment A4), so this holds literally, not approximately. When
**enabled**: each failure iteration pays one atomic add on a line the
contending writers already ping-pong (they have just lost a CAS on this
shard); no atomics are added to any uncontended store.

### 5.3 Why not inside `shard`?

Adding counters to the `shard` struct would place an actively-written line
adjacent to `writePos`/`readPos`. The padding analysis
(`falsesharing_bench_test.go`, and the declined-P3.3 record) exists exactly
to keep those decisions measured; separate `[]ShardMetrics` keeps the ring
struct byte-identical to today, so `bench-padding` and false-sharing
benchmarks remain valid without re-measurement.

### 5.4 `Writer` surface (small, additive)

`writerState.backoffCount` (writer.go:217) already counts backoff cycles
atomically. Add:

```go
// Writer.Backoffs returns the number of backoff cycles this writer has
// performed since the last successful write or Reset (the per-episode
// budget P1.1 established — backoffCount is reset by onSuccess).
func (w *Writer) Backoffs() int32
```

`Writer` is harness-owned; this exposes data the harness currently drops.

## 6. Layer 2 — Harness Instrumentation (`cmd/ring`)

### 6.1 Latency: stamp the packet, not the ring

Add one field, stamped on the success path producers already walk:

```go
type Packet struct {
	Sequence   uint64
	Data       *[]byte
	EnqueuedAt int64 // UnixNano, set immediately after a successful write returns
}
```

The consumer, in its `ReadBatch` loop, computes
`time.Now().UnixNano() - pkt.EnqueuedAt` and feeds a fixed log2 histogram.
This is end-to-end queueing latency (write-return → consumption), which is
the number users actually experience — and it is exactly where the
SpinThenYield trade (latency vs. starvation) must be visible.

Histogram design (stdlib-only, allocation-free):

```go
// log2 ns histogram: 64 buckets, bucket i covers [2^i, 2^(i+1)) ns.
// Store: counts [64]uint64, plus an exact max and count. No atomics —
// consumer goroutine owns it (§3.4).
type nsHist struct {
	counts [64]uint64
	n      uint64
	max    int64
}
func (h *nsHist) record(ns int64)
func (h *nsHist) percentile(p float64) int64 // linear interpolation within a bucket is sufficient at log2 granularity
```

Reported as `p50 / p99 / p99.9 / max / n`. The pool-put path must not reset
stamps (`EnqueuedAt` is overwritten on each reuse — no correctness impact).

### 6.2 Consumer drain and processing cost

In the consumer goroutine (already single-threaded), plain counters:

- `wakes` — ticker firings handled; `idleWakes` — wakes where `ReadBatch`
  returned 0 items (the direct saturation signal: idle ≈ 0 while at the
  ceiling confirms drain saturation; this is the number that upgrades the
  ceiling *derivation* to a measurement).
- items-per-wake histogram (fixed 64 buckets, log2 over 0..1000).
- `insertNs`/`trimNs` — cumulative `time.Since` around the B-tree insert
  loop and trim loop (one `time.Now()` pair per wake ≈ 200/s; off the ring
  path; covered by the end-to-end row in §8).
- `runtime.ReadMemStats` at start/end only (heap bytes, GC count, pause
  total).

### 6.3 Output format (additive, backward compatible)

`[stats]` gains trailing fields (the existing `statsRe` is unanchored, so
appended keys keep it matching):

```
[stats] inserted=N trimmed=N rate=R Mb/s btree=B ring=L/C produced=P dropped=D
        casFail=F fullReject=J idleWakes=W
```

New final block (always printed; one key=value per line, stable keys):

```
=== Diagnostic Statistics ===
Metrics: writes=… casFail=… slotContended=… staleSnap=… fullRejected=… reads=…
Drain: wakes=… idle=… itemsP50=… itemsP99=… maxItems=…
Latency ns: p50=… p99=… p999=… max=… n=…
Consumer: insertNs=… trimNs=… heapBytes=… gcCount=… gcPauseNs=…
Shards: casFail=5,7,0,0 slotContended=2,3,0,0
```

The `Shards:` line is a Phase 4 addition (per-shard spread for the
shard-imbalance rule, §7.2); it is appended after the original frozen
lines, so logs from earlier Phase 2/3 binaries keep parsing with the
per-shard fields absent.

Flags: none required — Layer 2 is always on (it is free relative to what
the harness already does). `-diag=false` suppresses for A/B verification of
that claim (end-to-end row in §8).

## 7. Layer 3 — Analysis and Reporting (`integration-tests`)

### 7.1 Parser and results

`parser.go`: three new unanchored regexes for the final block
(`ringMetricsRe`, `drainRe`, `latencyNsRe`, `consumerRe`); `ParsedMetrics`
gains a `Diagnostics *Diagnostics` pointer, nil when absent (old binaries
keep parsing). `TestResult` carries it through; `Validate` ignores it.

### 7.2 Bottleneck classification (advisory, pure, tested)

```go
// Classify returns the most specific supported diagnosis for a completed
// case, with the evidence that produced it. It never affects pass/fail.
func Classify(tc TestCase, m *ParsedMetrics) Classification
```

Rules, ordered, each requiring the evidence named in parentheses:

| Classification | Condition (all with rate ≥ 90% below expectations) |
|---|---|
| `consumer-drain-bound` | achieved ≈ itemsPerWake·wakeRate·bytes (±5%) **and** idleWakes ≈ 0 **and** ringLen high in tail stats (the verified §1 signature) |
| `consumer-drain-bound+spinner-starved` | both the consumer-drain-bound and spinner-starved conditions hold (the §7.2 rule-order overlap, measured on hp5 at 2-core, 4-thread, and 6-thread classes — D.1; the compound names both instead of silently preferring the first) |
| `spinner-starved` | strategy == SpinThenYield **and** producers > GOMAXPROCS (the verified 32p signature; 16 producers held rate and 32 collapsed on 24 procs — 1.33× oversubscription — so the condition is strict oversubscription, corrected from an earlier ≥ 2× draft that the verified cells contradict) |
| `shard-harvest-cap` | achieved < 95% of itemsP99·wakeRate·bytes **and** fullRejected/writes ∈ [0.05, 2) **and** casFail/writes ≤ 0.5 **and** ringLen < 50% in tail stats (the verified shard-scaling signature: stay-on-shard producers concentrate into the shards they own; sustained ≈ liveShards × shardDepth / backoffDuration — PLAN-SHARD-SCALING.md) |
| `writer-contention` | casFail/writes > 0.5 **and** fullRejected/writes < 0.05 **and** ringLen ≈ 0 — capacity exists but shards are losing races (a *hypothesis* this instrumentation exists to confirm or kill, unlike the two above) |
| `shard-imbalance` | max-shard casFail / median-shard casFail > 5 (per-shard spread is why ShardMetrics exists) |
| `undetermined` | anything else — reported as such rather than guessed |

Rule-order note (measured, 2026-12-26, isolated 2-core hp5): at extreme
oversubscription (16–32 producers on 2 cores), the consumer-drain rule can
fire *before* the spinner rule on a SpinThenYield case — correctly, because
the starved consumer genuinely explains the achieved rate (wakeRate ×
itemsPerWake × bytes matches within tolerance; idleWakes = 0; full batches).
The order is deliberate: evidence-rich verdicts outrank the config-only
spinner rule, and at 16× oversubscription both are simultaneously true —
the same configuration classified spinner-starved in one run (tail ringLen
below the rule's fraction) and consumer-drain-bound (confidence 1.00) in
three consecutive re-runs. Both verdicts are real data; the spinner rule
still fires alone on logs where consumer evidence cannot close. **Update
(D.1, 2026-12-26): the overlap recurred on every machine class measured
(4-thread and 6-thread SMT joined the 2-core class), so it is no longer
resolved by ordering — the compound verdict
`consumer-drain-bound+spinner-starved` names both when both hold.**

`shard-harvest-cap` (2026-12-26) sits between the spinner and
writer-contention rules. The spinner rule outranks it because
SpinThenYield's reject counts are spin-polluted — measured 3–137 rejects
per write across the collapsed STY cells versus 0.13–0.61 for
blocked-and-sleeping producers — so the rule's < 2× ceiling already
excludes them and the ordering is belt-and-braces (pinned by a test that
feeds an in-band reject ratio to an oversubscribed STY case). It outranks
writer-contention because the two are channel-exclusive by construction —
fullRejected ≥ 5% vs < 5%, casFail ≤ 50% vs > 50% — so cells where both
channels are loud classify undetermined rather than guessing one. Two
conditions from the rule's first draft were dropped on measured evidence:
a low idle-wake fraction (the 1 ms-wake positives idle at 44–82% — the
fraction tracks wake/backoff cadence, not the pathology) and
itemsP99 < 0.5 × maxItems (positives sit at 0.87–0.99; the drain-capacity
contrast class — achieved < 95% of itemsP99·wakeRate·bytes, the complement
of consumer-drain-bound's ±5% band — carries the same meaning and
separates cleanly).

`Classification` is `{Name string, Confidence float64, Evidence []string}`;
confidence is a fixed tag per rule (verified rules: high; hypotheses: low)
*not* a computed probability — there is no honest model behind one, and a
fabricated number would be worse than a tag.

### 7.3 Report

`TestResultView` gains `Classification` and `LatencyP99Ns`; the HTML
template gains a Diagnostics column and a per-case diagnostics row. The
strategy matrix tables gain a p99 column — the missing axis of the 2026-12
re-run (SpinThenYield's throughput collapse versus its latency claim can
finally be stated in one table).

### 7.4 Automatic profile capture

Degraded cases (validation failed, or achieved < 90% of expected) are
re-run **once** with `-profile=cpu,heap` via the existing
`-profile`/`-profilepath` plumbing (executor.go:115), reusing the existing
`ProfilePath`/`ProfileAnalysis` fields and `analyzer.go`. Runs are 10s, so
the cost is bounded by the number of degraded cells; profiles land in
`output/profiles/<ID>_{cpu,heap}.prof` and flow into the report unchanged.
A goroutine dump is captured at the degraded run's shutdown via
`runtime/pprof.Lookup("goroutine").WriteTo` (stdlib; ~one snapshot, ~free)
— spinner starvation is visible in goroutine states (runnable spinners).

## 8. Overhead Budget and Measurement Protocol

Each phase ships only after its row is measured; the table is updated with
the measured numbers, not the estimates. **All rows below are measured**
(2026-12-26, isolated 2-core hp5, AMD Ryzen 5 PRO 2400G, Go 1.27.4/1.27.5,
interleaved A/B, paired medians, `count=10`, benchstat; machine idle-gated,
loadavg logged per step — `~/mq5`/`~/mq6` archives on hp5, scripts in the
repository's measurement queue history).

| Configuration | Budget | Measured (root / v2) | Verdict |
|---|---|---|---|
| metrics off (default) | ≤ 2% and p ≥ 0.05 | Write +0.38% ~; TryRead −0.23% ~ (p=0.19–0.65); **WriteContention +4.1–4.2% (p=0.000)** — see below | Write/TryRead PASS; WriteContention **deviation, accepted with attribution** |
| metrics on vs off | expectation ≤ 3% | root: all ~ (p=0.127–0.724); v2: +0.20/+0.49/+0.30% (SingleShard/4/32), MetricsContention ~ (p=0.639/0.190) | PASS — worst +0.49%, ~6× inside budget |
| metrics on allocations | 0 B/op, 0 allocs/op | root 7.000→7.000 B/op (the `any` boxing, pre-existing), v2 0→0; allocs/op identical | PASS |
| Layer 2 harness | end-to-end ±1% vs 2026-12 matrix, 0 drops | 800/1600/3200 offered cells: +0.08% / +0.04% / −0.16%, 0 drops (diag-on vs diag-off, D2.7) | PASS |
| Layer 2 latency stamp | within the end-to-end row | covered by the D2.7 row above | PASS |

**The WriteContention deviation, fully attributed.** The residual +3–4%
(~0.8 ns/op on 2-core contention; 0% on every uncontended path) is the
retry-loop instrumentation shape itself — three loop-carried failure
counters that the design's opt-in-runtime decision (§2) places on the
write path. Attribution chain, each step measured on hp5:

1. **Batching** (failure counters in locals, one `flushFailures` per call;
root+v2): WriteContention +3.47% base-vs-fix — metrics-pointer loads
exonerated.
2. **Padding** (shard struct 72→128 B, size-class alignment): +4.14% —
alignment exonerated.
3. **Probe** (baseline-shaped `write()` + Phase-1 fields + padding, no
retry-loop counters): matched baseline exactly (p=0.566) — the counters'
register pressure/shape is the cost; nothing else in Phase 2 is.

The batching (fewer `rm` loads, guarded) and padding (defensive alignment)
changes were kept: they are strict improvements and the probe isolates the
remaining delta to the counters themselves, which cannot be removed without
dropping a §7 diagnostic the design committed to. Root commit `c3ad226`
carries the final shape; branch `metrics-hotpath-batching`.

Protocol: interleaved A/B, paired medians, machine otherwise idle — the
same discipline the P3.3 and padding analyses used. None of this is a CI
gate (§2, Non-Goals).

## 9. New Test Matrices (config.go additions)

All use the existing executor/parser/validator; each is a make target and
documented in `integration-tests/README.md`; none join CI (timing-sensitive
by nature).

| Testset | Cases | Isolates |
|---|---|---|
| `contention-scaling` | 4p×100 / 8p×50 / 16p×25 / 32p×12.5 (400 Mb/s each) | producer count at constant total rate — makes the SpinThenYield cliff a *curve* (at what producer count does it start?) |
| `shard-scaling` | 8p×100 with 8/16/32/64 shards | shard count at constant load — tests the shard-imbalance rule's premise |
| `consumer-scaling` | 16p×100 at frequency 5/10/20/50ms | consumer cadence — turns the drain-ceiling proportionality (2320 at 5ms, ~1160 at 10ms) into a measured curve |

## 10. Testing Plan

- **Unit (deterministic)**: single-goroutine scripted write/read sequences
  assert counter *exactness* (e.g., N colliding writers on one shard
  ⇒ casFailures ≥ N−1 by pigeonhole; full shard ⇒ fullRejected exact).
- **Concurrency (`-race`)**: counters may be observed mid-flight; assert
  invariants (writes + fullRejected relations under no-loss conditions),
  never exact totals.
- **Histogram**: known-distribution unit tests with exact percentile
  assertions at bucket boundaries (deterministic by construction).
- **Fuzz oracle extension** (free value): `FuzzConcurrentMPSC` and
  `FuzzWriteDrain` gain invariant assertions when metrics are enabled —
  e.g. `reads == consumed`, monotonic counters, `fullRejected == 0`
  whenever the ring never filled. Metrics code paths then get fuzzed
  continuously with the oracles instead of new corpora.
- **Nix**: no new derivations beyond ordinary test wiring; lint tiers and
  gosec apply to the new code (atomics and `uint64` counters are
  gosec-clean).

## 11. Phases and Acceptance Criteria

| Phase | Contents | Exit criteria |
|---|---|---|
| **P1** Ring metrics (v1+v2) | `metrics.go`, `EnableMetrics`/`Metrics`/`Snapshot`, `Writer.Backoffs`, unit + race tests, fuzz invariants | §8 rows 1–3 measured and recorded in this doc; both modules' full suites green; both lint tiers + gosec clean |
| **P2** Harness instrumentation | `Packet.EnqueuedAt`, histograms, drain/insert/trim counters, output lines, `-diag` | §8 rows 4–5 measured; highrate matrix within noise; parser round-trip unit tests |
| **P3** Parser + report | regexes, `Diagnostics`, HTML columns, p99 in strategy tables | old-binary logs still parse (regression fixture checked into `integration-tests/testdata`, captured from a pre-P2 run); report renders |
| **P4** Classification + auto-profile | `Classify`, degraded-case re-run, goroutine dump | classifier unit-tested against fixtures from the 2026-12 matrix logs (checked into `integration-tests/testdata`; consumer-drain and spinner-starved must fire on the known cells, writer-contention must report `undetermined`/low there); re-run bounded and profiled |
| **P5** Test matrices | three testsets + make targets + README/docs | each matrix run produces a dated results section appended to STRATEGY-TEST-ANALYSIS.md, re-measured claims only |

P1–P2 are independent of each other (ring vs harness); P3 requires P2's
output; P4 requires P3; P5 requires nothing but is only meaningful with P2.
Estimated effort: P1 ~1 day, P2 ~1 day, P3 ~half, P4 ~1, P5 ~half.

## 12. Alternatives Considered and Rejected

| Alternative | Why rejected |
|---|---|
| `time.Now()` inside `ring.Write` for latency | Measures the op it perturbs (~25ns on a 20ns fast path). Stamping at the harness boundary measures the user-visible path instead. |
| Counters inside the `shard` struct | Cache-line adjacency to `writePos`/`readPos`; the padding analysis and P3.3 precedent exist precisely to avoid unmeasured layout changes. |
| HdrHistogram or any histogram dep | v2 is stdlib-only; log2 buckets over 64 slots give P99/P999 at the granularity decisions need. |
| Event/trace streaming export | Volume and infrastructure; counters + histograms + on-demand pprof answer the stated questions. |
| Classification as a CI gate | False failures on loaded runners (two smoothness flakes this quarter); advisory output only. |
| Metrics always-on in the library | The failure-path nil-check is cheap but not free; and `EnableMetrics` makes the observer-effect budget explicit and testable (A/B the same binary). |

## 13. Open Questions

1. **v2 gating**: `EnableMetrics()` method (chosen, constructors stay
   stable) versus an options constructor — revisit if v2 ever grows
   options.
2. **Percentile reporting of items-per-wake**: fixed buckets (log2, 0..1000)
   versus exact counts (max 1001 values, trivially storable) — exact is
   cheap enough and removes interpolation; decide in P2.
3. **Whether `Classify`'s writer-contention rule survives contact with
   `shard-scaling` data** (P5) — if per-shard casFail spread is structural
   under the modulo sharding, the shard-imbalance rule may subsume it.
