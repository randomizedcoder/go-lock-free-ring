# Plan — Performance Next Steps (Consumer-Scaling Cycle)

Ranked recommendations for the next throughput gains, each anchored in the
measured record and carrying a pre-recorded decline rule. Companion tracker:
[STATUS-PERFORMANCE-NEXT.md](STATUS-PERFORMANCE-NEXT.md). The prior cycle's
record: [STRATEGY-TEST-ANALYSIS.md](STRATEGY-TEST-ANALYSIS.md) (five machine
classes, 2026-12-25 → 2026-12-27).

## Motivation (measured anchors)

1. **Every matrix is bounded by the consumer's cadence ceiling**, not the
   ring: sustained ≈ wakeRate × maxItems × packetBits. At 5 ms × 1000 ×
   1450 B that is 2320 Mb/s — the 2026-12-25 degradation zone (16p×200,
   3200 offered) landed 2256–2324 (70.5–72.6%) on *every* strategy, and the
   24-thread class delivers the model exactly (cadence cells 1159.9/580.0/
   232.0 = 99.99–100.0% at 10/20/50 ms).
2. **The walk is ~free on wide machines**: NextShard hit 1599.9 of 1600 at
   the 5 ms cell on 24t — within 0.01% of SleepBackoff. Shards are
   independent SPSC rings; no cross-shard ordering contract exists (the
   rotating `readStartShard` is a fairness heuristic).
3. **SpinThenYield's collapse is structural and mapped**: 100.0% at 16p on
   24t, 65.3% at 16p on 8t, 628–694 Mb/s at 32p on 24t (spinners
   outnumber cores); AdaptiveBackoff holds 2322–2328 at the same cells;
   Hybrid pays ~2% for its spin phase.
4. **The 5 ms cell leaves 0.1–0.6% on the table on small classes**
   (16p×100): 2c 1590.3, 4t 1592.4, 6t 1595.2, 8t 1599.0 vs 1600.0 on 24t.
5. **Cold-shard probing costs ≤ ~1%**: 8p×64sh mover cells measure
   790–800 (98.8–100%) — 56 cold probes per wake out of 64 shards.

## Operating discipline (carried over from the prior cycle)

- Idle-gated runs with loadavg logged per step; contaminated runs are
  discarded and documented, never recorded. l2 exception: a shared server
  that never goes idle — runs there use the asymmetric framing (a cell
  matching a baseline proves the load did not interfere; a low cell is
  inconclusive) and record the environment. The idle-gated watcher on l
  (`~/d24`) remains armed for the clean 24t refinement.
- Docs record measured claims only; hypotheses are labeled as such. No ✅
  without evidence. Status tracker updated in the same PR.
- Decline rules are pre-recorded here *before* execution.
- No CI timing gates. Lint via the nix stack (`golangci-lint` both
  configs, `gosec`); hp5 builds need `GOFLAGS=-buildvcs=false`.
- Machine classes: 2-core (hp5 CPUs 0–1, ambient in pinned shells),
  4t (taskset 2–5), 6t (2–7), 8t (0–7, mixed isolation), 24t (l2, or l
  when idle), and — added by B.1, 2026-12-28 — **Apple M5 Pro, 5P+10E,
  15 threads, darwin/arm64, GOMAXPROCS ambient** (macOS exposes no
  affinity control; shared-desktop environment recorded per step).
  Suite harness: `go test -run TestStrategyComparison
  ./integration-tests/ -args -testset=…`; direct cells: `./ring -producers
  … -duration=10s -statsInterval=1 -debugLevel=3` (the D.1 gate pattern).

## Execution order

B and D are pure measurement (no code, ~a day) and size the motivation
for A and C — run them first. C is harness-only. A is the library cycle.
E is conditional and last. Phase letters follow the recommendation
ranking, not execution order.

## Phase A — Parallel consumers (the architectural item)

**Goal:** break the single-consumer ceiling. N readers each owning a
disjoint shard subset multiply the drain capacity: N × wakeRate ×
maxItems × packetBits.

**Contract changes (explicit):** doc.go and metrics.go document a single
consumer ("plain values written by the single consumer goroutine"; the
`readStartShard` comment says "single consumer, no atomic needed").
Phase A amends both — deliberately un-freezing DESIGN §8, whose B.3 freeze
was scoped to the shard-scaling cycle ("no library change *needed*
there"); this is a new cycle with its own evidence bar.

- **A.1 Library (v1):** `ShardedRingReader` — `r.NewReader(group,
  groups int)` owns a contiguous shard block
  [group·S/groups, (group+1)·S/groups); per-reader start rotation;
  ReadBatch semantics per reader identical to today's walk. Convert the
  consumer-side metrics fields (Reads, DrainWakeups, DrainIdle — plain
  today, incremented at ring.go:227/303/304) to atomic; producer-side
  counters are already atomic. Gate: a `-race` test with 2 concurrent
  readers over a shared ring passes; single-reader metrics output is
  unchanged.

**A.1 recorded (2026-12-28, PR #35):** shipped. `reader.go` —
  `NewReader(group, groups)` validates (groups ≥ 1, divides S, group in
  range) and returns a reader owning block
  [group·S/groups, (group+1)·S/groups) with per-reader rotation
  (`wakeups & blockMask`, the readStartShard mechanism confined to the
  block). Consumer metrics are atomic (per-wake and per-batch
  increments, never per item — the §8 cost shape is preserved; write
  path untouched). Gates passed: `TestTwoReadersRaceLossless` — 2
  readers × 8 writers, 100k items, lossless under `-race`;
  `TestSingleReaderMetricsUnchanged` — Reads/DrainWakeups/DrainIdle/
  Writes exactly as before; block coverage/disjointness and rotation
  histogram pinned; external-API fan-out test added (P6.4 suite).
  DESIGN §5 amendment A5 records the representation change.
- **A.2 Harness:** cmd/ring `-readers=N` (default 1). One ticker; each
  tick signals all N readers (preserves the wake-cadence model: N ×
  capacity). N=1 must take the exact current code path.

**A.2 recorded (2026-12-28, PR #36):** shipped. `-readers=N` (default 1;
  validation: N ≥ 1, N | ringShards, N ≤ ringShards, and `-diag` must be
  off — the diagnostics are single-consumer by design, DESIGN §6.2).
  readers=1 dispatches to the exact current single-consumer path
  (untouched); readers>1 delegates to `consumerMulti`: one ticker fans
  out to N `readerGoroutine`s (one signal channel each, buffered 1,
  non-blocking send — a busy reader coalesces ticks the same way the
  runtime's ticker channel does in the single path). Each reader inserts
  into its own B-tree (drain and payload parallelize together), trims to
  its own cap, and publishes period counters once per wake (per-reader
  plain locals — the same per-wake discipline as the ring metrics).
  `[stats] btree=` is the consumed−trimmed derivation (unique sequences:
  exact sum of tree populations without touching tree internals
  concurrently). Guards and dispatch unit-tested; 2-reader and 4-reader
  end-to-end runs clean under `-race` (0 warnings, 274k items);
  `Starting:` logs readers=N.
- **A.3 Scaling gate (the falsifiable prediction):** 16p×200 (3200
  offered) on 24t, AdaptiveBackoff. Single reader = 2320 (72.5%).
  **Acceptance: readers=2 sustains ≥ 3040 Mb/s (95% of offered) with
  ~0 drops** (capacity 2 × 2320 = 4640 ≥ 3200). Then explore the next
  wall: 32p×200 (6400 offered) with readers ∈ {2,4} — record where
  producer-side write throughput saturates (unmeasured territory; a
  measurement, not an acceptance bar).
- **A.4 No-regression:** readers=1 across all three suites on 2-core and
  one wide class, within ±1% of the recorded matrices. N > 1 must not
  touch the write path (no code changes on it).
- **A.5 Productionize (conditional on A.3–A.4):** mirror the API in v2
  (same race discipline), README guidance (when fan-out pays), DESIGN
  record, CHANGELOG at release time.

**Decline rule (pre-recorded):** if readers=2 at 16p×200 on 24t sustains
< 3000 Mb/s (< 1.3× single), fan-out coordination dominates and the API
is declined — the measurement is recorded and Phase A closes without an
API change.

**A.3 recorded (2026-12-28, l2 `~/a3`, tree eac0a96, loads 6.19–15.81
— high results prove non-interference): the gate passes decisively.**
Readers=1 baseline 2320.01/2320.16/2320.13 Mb/s (the known ceiling,
reproduced under `-diag=false`). Readers=2: **3200.26/3199.96/3200.04
Mb/s — 100.0% of the 3200 offered** (consumed 99.996%, ~0 drops), vs
the ≥ 3040 bar. Exploration: 32p×200 readers=2 → 4639.84 (exactly the
2 × 2320 model capacity — the fan-out is the binding constraint);
readers=4 → 6406.77 (100.1% of 6400 offered); a 64p×200 readers=8 probe
→ 12,820 Mb/s (100.3% of 12,800 offered; ~552k packets/s aggregate on
24 threads). **Sustained is min(offered, N × wakeRate × maxItems ×
packetBits) at every measured point through N=8** — the producer side
is not the wall anywhere in the measured set. The decline rule is not
remotely fired.

**A.4 recorded (2026-12-28, `~/a4` on l2 and hp5): no regression.**
Wide class (l2 24t, AFTER tree vs the recorded d24 matrix of
2026-12-26): all 72 suite cells paired by S-ID, worst delta **−0.07%**
(contention), −0.01% (shard), −0.01% (consumer) — the ±1% bar passes
with 14× margin. 2-core class (hp5, paired same-machine A/B on the
exact change — BEFORE tree 5a29dac vs AFTER eac0a96, both sides
idle-gated, three suite runs per side for a same-binary noise envelope):
stable cells pass ±1%; the high-contention cells scatter outside ±1% in
both directions (+6.4/−12.1%…), **but the identical binary scatters up
to ±12.28% against itself on those cells** (S006: 319.61 vs 358.87 on
the same tree), and every BEFORE↔AFTER delta sits inside its cell's
same-code envelope — the ±1% literal bar is unmeetable on 2-core
contention cells even by a binary against itself, a property of the
class, recorded with evidence. No delta is attributable to the change;
the one monotonic drift (consumer S005: 1464→1450→1438 across 45 min)
tracks the run order, not the tree.

**A.5 recorded (2026-12-28, PR #37): shipped.** v2 mirror: `Reader[T]`
(`NewReader` on `Ring[T]`) with the same validation, block geometry,
and per-reader rotation; v2 consumer metrics atomic (same per-wake
cost shape); the same race-discipline tests mirrored (typed lossless
2-reader test — no boxing anywhere — and single-reader metrics
unchanged). READMEs: root gains the reader-fan-out section with the
measured map and the when-fan-out-pays table; v2 gains the typed
section. DESIGN §5 amendment A5 covers the representation change.
Phase A closes: 5/5.

## Phase B — The unmeasured high-offer gap (measurement, no code)

**Goal:** the 2320 ceiling has only ever been demonstrated on the
Threadrippers; the small classes never saw more than 1600 offered. We do
not know whether a 2-core consumer can complete 1000-item batches at 5 ms
under 16 writers — anchor 4 hints it is marginal.

- **B.1:** direct ring runs (the D.1 gate pattern, no harness change):
  16p×200, cadences {5, 10, 20, 50} ms, strategies {SleepBackoff,
  AdaptiveBackoff, NextShard}, on 2c, 4t, 6t, 8t, and 24t (l2 with the
  environment record, or the l refinement). Loadavg per step; 10 s per
  cell. Prediction to falsify: small classes fall below the model
  ceiling at 5 ms; 24t reaches ~2320 (matching the baseline zone).

**Acceptance:** a dated class × cadence × strategy table (ceiling
fraction per cell) appended to STRATEGY-TEST-ANALYSIS.md. **Decision rule
(pre-recorded):** if every class sustains ≥ 95% of the model ceiling at
every cadence, the small-class motivation for A weakens — A is then
about exceeding 2320 anywhere, and B's table re-ranks A behind C.

**Recorded (2026-12-28, `~/b1*` on hp5/l2/dave-m5):** done across six
classes (the five above plus the Apple M5 Pro class). Every cell
97.7–100.1% of the model ceiling — a 2-core consumer completes
1000-item batches at 5 ms (99.3%); the Apple class hits 100.0% at 5 ms;
l2's 5 ms cells match the 2026-12-25 baseline under its shared load.
**The decision rule fires: no small-class deficit exists** — Phase A is
justified purely as the exceed-2320 capacity feature and stays behind C
in execution order. Two additional records from the Apple run: the
B.2 floor holds on ARM (gate 800.0, ring 8192) and the user-sized gate
classifies `shard-harvest-cap` there (sixth class, second architecture);
a labeled C.2 preview shows SpinThenYield collapsing at only 1.07×
oversubscription on heterogeneous P+E cores (47.3% at 5 ms, retry
storm) — see the dated B.1 section in STRATEGY-TEST-ANALYSIS.md.

## Phase C — GOMAXPROCS-aware strategy auto-select (harness only)

**Goal:** encode the measured collapse table as one flag. Rule:
`producers ≤ 0.75 × GOMAXPROCS → SpinThenYield (latency), else
AdaptiveBackoff (holds the ceiling)`. The constant is a conservative
interpolation: STY holds at 16/24 (0.67) and collapses at 32/24 (1.33)
and 16/8 (2.0); the boundary between 0.67 and 1.33 is unmeasured.

- **C.1:** `strategy=Auto` in cmd/ring — logs the chosen strategy and
  the rule inputs. Library untouched.
- **C.2:** pin the boundary on 24t: offered ≤ 1600 (success zone, e.g.
  20p×80 Mb/s), producers ∈ {18, 20, 24, 28}; find where STY's drops
  first exceed 1%. Refine the constant with the measurement. **Added by
  B.1's Apple preview (2026-12-28): also pin on the Apple class** — the
  preview measured a collapse at 16p on 15 heterogeneous threads (1.07×
  oversubscription, 47.3% at 5 ms), worse than 2.0× on homogeneous 8t,
  so the boundary may be architecture-dependent; C.2 covers both a
  homogeneous wide class and a heterogeneous P+E class before the
  constant is trusted.

**Acceptance:** Auto across all three suites on all five classes:
(a) no cell more than 1% below AdaptiveBackoff (floor guarantee), and
(b) on cells where STY ≥ AB + 1%, Auto selects STY. **Decline rule
(pre-recorded):** if (a) fails on any class, Auto is declined and the
README guidance stands alone. If C.2 shows the collapse boundary is not
a producers/GOMAXPROCS ratio (absolute count or non-monotone), record
that and demote Auto to guidance-only even if (a) holds.

**Recorded (2026-12-28, `~/c2` on l2, `~/c2-apple` on dave-m5,
`~/c2-accept` on all three):** done, both tasks. The boundary **is a
producers/GOMAXPROCS ratio, monotone, on both architectures**: l2 24t
holds at 0.75/0.83 and collapses at 1.00/1.17; Apple 15t holds at
0.53/0.73/0.80 and collapses at 1.07 (heterogeneous P+E does not
collapse early — 0.80 holds). **The 0.75 constant is validated and
kept** — one step below the tightest measured hold band, with the
asymmetric-load framing one-sided in its favor (hold-points held under
loadavg 12–28; collapse points under load only lower-bound the idle
boundary). Acceptance: (a) holds — same-window Auto/AB pairs on every
cell where the rule diverges (Apple 8p, l2 8p/16p, hp5 16p) show the
worst Auto at 99.965% of AB; (b) vacuous — no measured cell has STY ≥
AB+1% in rate (STY's value is latency). Recorded characteristic: at
structural overload STY runs an 84% reject storm vs. AB's 7% —
rate-neutral on undersubscribed wide machines, CPU-wasteful; Auto
cannot see offered load, documented rather than fixed. Details and
tables: STRATEGY-TEST-ANALYSIS.md (C.2 sections, 2026-12-28).

## Phase D — v2 typed drain (make-or-break measurement)

**Goal:** anchor 4's shortfall (1590.3 on 2c vs 1600.0 on 24t) — is it
per-item drain cost that generics remove? Honest prior: delta ≈ 0
(cmd/ring stores `*Packet` as `any` — boxing at the call site, no
per-item allocation; `ReadBatchInto` takes a preallocated buffer).

- **D.1:** paired benches, both modules, same shape: (i) micro —
  prefilled ring, single `ReadBatchInto(1000)` drain: ns/op, allocs/op;
  (ii) macro — 16 producers + 1 consumer at the 5 ms cadence cell, 1600
  offered, on 2c and 8t: sustained Mb/s. A v2-side bench (extend
  `v2/generics_bench_test.go`) plus the v1 mirror.

**Acceptance:** either outcome is a recorded claim — the shortfall is
(or is not) per-item drain cost. **Decline rule (pre-recorded):** if the
macro delta is < 0.5% on both classes, record "typed drain does not move
the ceiling" (the residual is walk/CAS cost), no guidance change, close.

**Recorded (2026-12-28, `~/d1bench` on hp5, tree 3af1a11 + the bench
files):** done, and the decline rule fires. Micro (1000-item
produce+drain cycle, medians of 5): typed `Ring[*packet]` is
4.9–5.2% cheaper per item than v1 (36.58/36.62 ns vs 38.58/38.55 on
2c/8t — ~2 ns/item), while `Ring[any]` is exact v1 parity (±0.06%) —
the generic core costs nothing with `any`, the typing win is real and
consistent across classes. Macro (the 16p×100 Mb/s, 5 ms cadence cell,
1600 offered, medians of 3): 2c 1594/1594/1595 Mb/s and 8t
1598/1598/1598 (v1/any/typed), 0 drops — deltas +0.06% and 0.00%.
**Typed drain does not move the ceiling:** the 2 ns/item micro win is
~2 µs per 5 ms wake = 0.04% of the cadence budget; the residual
shortfall (1594 vs 1598) is class-scheduling, not drain cost. One
methodology record: a first draft of the macro bench dropped on first
rejection — 16 perpetual spinners starved the 2-core consumer (344
Mb/s, 78% drops); replicating `writeWithSleepBackoff` (the harness's
pressure valve) restores 1594. The SleepBackoff valve is load-bearing
on small classes, not a nicety.

## Phase E — Shard-activity bitmap (conditional, hypothesis-grade)

**Trigger:** only if, after A–D, movers remain > 2% below the backoff
strategies on a retained class at a cell where cold-shard probing is
implicated (Drain stats with itemsP50 = 0 and itemsP99 > 0, shard count
≫ producers). Anchor 5 already bounds the win at ~1% for the 8p×64sh
shape — this phase exists only for shapes B/A make relevant.

**E declined by trigger (2026-12-28, recorded with the Phase A
records): the precondition does not hold anywhere in the post-A
evidence.** The trigger requires a mover > 2% below the backoff
family at a cold-shard-implicated cell. Post-A measurements show:
readers=1 at 16p×200 sustains 2320.01/.16/.13 Mb/s — exactly 100.0%
of the model (A.3, l2); all 72 wide-class suite cells sit within
−0.07% of the recorded d24 matrix, so no backoff cell regressed (A.4,
l2); the consumer cadence cells sustain exactly their model ceilings
(1600/1600, 1160/1160, 580/580, 232/232 across D.1 and the suites);
the 2-core contention movers are class scheduling noise — the same
binary scatters ±12.28% against itself there (A.4, hp5), and 8
producers on 16 shards is not the shard-count ≫ producers shape the
trigger implicates. With no qualifying mover and Anchor 5 bounding the
win at ~1% for the only relevant shape, the bitmap stays unprototyped.
**PLAN-PERFORMANCE-NEXT closes: 9 executed, 1 declined by trigger —
plan complete.**

- **E.1 (bench-only prototype, not the default path):** per-shard
  `nonEmpty` flag, padded on the shard's line, set on the empty→nonempty
  write transition (relaxed store — once per burst, not per item),
  cleared by the reader that drains the last item; the walk consults a
  bitmap word (64 shards = one load) instead of probing every shard.
  Measure the 8p×64sh mover cells on 4t/6t/8t.

**Decline rule (pre-recorded):** no cell improves ≥ 2% → decline and
record; the anchor-5 record already explains why.

## Non-goals

- **NUMA tuning** — no in-repo evidence; both Threadrippers run
  `numa_balancing=0`. Revisit only if A.3's saturation point implicates
  locality.
- **Lock-free MPMC rewrite, write-side batching API** — no measured
  deficit to justify either.
- **Revisiting B.2 ring sizing** — the floor's math is sound in both
  regimes (producers < shards: the floor binds; producers ≥ shards: the
  total's per-shard average equals the need under even home-shard
  assignment). Re-derived 2026-12-27 in `CalculateRingSize`.
- **Removing strategies** — each has a measured niche (STY: latency in
  the success zone; movers: high shard counts; backoff families: high
  contention).
