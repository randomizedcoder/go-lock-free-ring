# Plan — Shard Harvest-Cap Cycle

Status: draft for review, 2026-12-26 · Source: the hp5 shard-scaling matrices
(STRATEGY-TEST-ANALYSIS.md, 2026-12-26 section) and the `~/mq5` evidence on
hp5; mechanism resolved and quantitatively fitted during planning (below).

## Background: the finding and the resolved mechanism

The 2-core shard-scaling suite found stay-on-shard strategies collapsing to
10–18% of expected at 64 shards while shard-movers hold ~790 Mb/s. The
analysis doc recorded two candidate mechanisms (per-shard fill pressure
vs. consumer scan cost) as an unverified hypothesis. The evidence on hp5
plus the Phase-A lever runs resolve it — and the model below is the
**corrected** one: the formula this plan originally recorded (a
consumer-side harvest cap, `wakeRate × liveCap × 0.5`) fit every 5 ms
suite cell numerically but was refuted by its own prospective test
(A.2, below): it was a degenerate fit. The real mechanism is a
**producer full-reject backoff cycle**.

`writeWithSleepBackoff` writes to one fixed home shard, tries
`MaxRetries` (10) fast attempts, then sleeps `BackoffDuration`
(10 ms default) — repeating while the shard is full. With 8 producers on
a 64-shard, 1024-slot ring, each home shard is `1024/64 = 16` deep, so the
live shards hold at most `8 × 16 = 128` items; the producers fill them,
sleep 10 ms while the consumer drains, and repeat. Equilibrium
throughput:

    sustained ≈ liveCapacity / BackoffDuration × itemBits

(with a weak lift from faster consumer sips — the consumer frees slots
mid-cycle — but no `wakeRate` term: waking 5× faster lifts the rate only
~18%, measured). The degeneracy that misled the original fit: at the
suite's 5 ms cadence, `liveCap/2 × 200 wakes/s` and `liveCap/10 ms` are
numerically identical, and `itemsP50 = liveCap/2` is simply two wakes per
backoff cycle. The consumer is not the bottleneck at all — pprof shows
the collapsed cell 98% idle (`Total samples = 180ms` over 10.01s).

**Lever confirmation (A.2, hp5, medians of ×3 runs each, 8p×100 64sh
SleepBackoff):**

| Variant | liveCapacity | predicted Mb/s | measured Mb/s | resid |
|---|---|---|---|---|
| ring 1024 (auto), 5 ms wake | 128 | 148.5 | 144.7 | −2.6% |
| ring 4096, 5 ms wake | 512 | 594.0 | 587.2 | −1.1% |
| ring auto (256!), 1 ms wake | 32 | 37.1 | 36.5 | −1.6% |
| ring 1024, 2 ms wake | 128 | 148.5 | 153.6 | +3.4% |
| ring 1024, 1 ms wake | 128 | 148.5 | 170.9 | +15% |

The capacity lever is linear (×4 capacity → ×4.07 rate); the wake-rate
lever is weak (×5 wakes/s → ×1.18 rate) — the wake-cap formula would have
predicted ×5 and 742 Mb/s for the last row; measured 170.9.

The third row is a second finding: **the ring auto-size couples total
capacity to the wake interval** (total = producers × rate × interval ×
multiplier), so a 1 ms wake auto-sizes the ring to 256 slots — 4-deep
shards, live capacity 32 — collapsing harder than the baseline.

Shard-movers (NextShard/Hybrid/RandomShard) escape by construction:
`writeWithNextShard` tries *all 64 shards* × 10 retries — 640 fast
attempts — before ever sleeping, so their live capacity is the whole
ring and they only sleep when it is genuinely full. The cost is
astronomic full-reject counts (S008: 187M rejections in 10 s, ~273 per
successful write) burned on otherwise-idle CPU — a throughput-preserving
CPU-for-latency trade on this workload.

The collapsed-cell signature is distinct from every existing classifier
rule: `casFail = 0` (not writer-contention), `idleWakes` low and batches
small (not consumer-drain-bound, which has full batches), and
`ringLen ≈ 0` at every stats tick — the live shards total 128 slots, so
the ring *cannot* accumulate. `fullRejected` is transient per-shard
fullness (59–77k in 10 s, all against each producer's own home shard).

## Phase A — Analysis close-out (no code)

- **A.1 Fit the model across all 24 shard-set cells.** Predict
  `itemsP99/maxItems` and achieved from the formula per cell; record
  residuals. Data: `mq5/d55-shard-out/logs/S*.log` (hp5).
- **A.2 Controlled reproduction.** Re-run the 16p/32sh and 8p/64sh cells
  with the ring auto-size ×4 (fix-preview) and with `-frequency=1ms`
  (ceiling ∝ wakeRate) — both should lift achieved per the model, proving
  it prospectively, not just retrospectively.
- **A.3 Update STRATEGY-TEST-ANALYSIS.md**: replace the hypothesis
  paragraph with the resolved mechanism, the formula, and the fit table.

## Phase B — Fixes (cmd/ring + docs; gated on A)

- **B.1 Consumer drain-until-quota loop** (harvest efficiency). The consumer
  wake re-walks `ReadBatchInto` until it reaches `maxItems` or sees two
  consecutive empty walks, bounded so idle cells don't spin. *Correction
  (2026-12-26 gate run): this is NOT the general fix the plan originally
  claimed* — with a shallow ring (the 1024-slot 64-shard cell, B.1 alone)
  the measured rate stays 152 Mb/s: the consumer is asleep when the home
  shards fill between wakes, and the producers are mid-backoff-sleep when
  the loop exits on its empty streak — the `liveCapacity/BackoffDuration`
  cycle persists. With sufficient depth (B.2) the loop turns 64-item sips
  into full 1000-item batches (itemsP50 64→311, maxItems 146→1000, ~5×
  fewer walks per item, lower drain latency). **Decision (2026-12-26,
  full suites): declined and reverted** — with the floor in place every
  suite cell needs at most one walk (arrivals per wake ≤ `maxItems`),
  so the loop adds no throughput, and its extra walks steal CPU from
  the retry-storming movers on 2 cores (NextShard/RandomShard 8-shard
  cells regressed 4–8%, below the ±2% acceptance band). The single-walk
  consumer stays; the rationale is recorded at the call site.
- **B.2 Auto-size depth floor** (the sizing fix). `cmd/ring`'s ring
  auto-size couples total capacity to the wake interval (A.2's third row:
  a 1 ms wake auto-sizes to 256 slots — 4-deep shards) and then divides
  it across shards, so depth collapses twice over. New rule:
  `perShardDepth ≥ multiplier × arrivalsPerWake / min(producers,
  numShards)` **and** decouple the total from the wake interval (size by
  arrivals per backoff-window, or keep the interval term but never below
  the depth floor), so total scales with shard count when shards >
  producers (64-shard cell: depth ≥ 86 → total 8192).
- **B.3 (optional, decide in review) Full-reject shard rotation** for
  stay-on-shard strategies: after k consecutive full-rejects (k ~ 32),
  move to the next shard, return home when it succeeds. Library change
  (root + v2), so it re-opens §8 rows 1–3 measurement; keep opt-in as a
  strategy variant rather than changing SleepBackoff semantics.
  **Decision (2026-12-26): declined** — B.2 alone lifted the collapsing
  cells to 99.6–100.0% (see acceptance below), so per the recorded
  rule the library change earns nothing; revisit only if a workload
  emerges where sizing cannot be fixed (hard memory caps with high
  shard counts).
- **B.4 Guidance.** README: `RingShards` should not exceed
  `~2 × GOMAXPROCS` unless a shard-moving strategy is used; document the
  `-backoff` default (10 ms) as the cycle parameter it is — the collapse
  is `liveCapacity/BackoffDuration`, so both terms are user levers;
  reference the matrices.

Acceptance: hp5 shard-set re-run — SleepBackoff/AdaptiveBackoff ≥ 90% of
expected at 32/64 shards (from 18%); NextShard/Hybrid/RandomShard within
±2% of the recorded cells; consumer-scaling suites within ±2% (ceilings
unchanged); contention suite unchanged. If B.3 is taken: §8 rows 1–3
re-measured (root + v2), same protocol. 24-core (l) shard-set re-run for
no-regression on wide machines.

**Recorded (2026-12-26, hp5, `~/b-accept`)**: met. SleepBackoff/
AdaptiveBackoff 797.1–800.2 Mb/s (99.6–100.0%) at every shard count;
Hybrid ±0.5%; NextShard −1.1%/+0.5%/+15.3%/+11.0%; RandomShard 8sh
−3.4% is cell noise (×5 standalone spread 700.7–776.0, identical code
path — the floor does not bind at shards = producers; recorded in the
analysis doc). Consumer cadence ceilings ±0.5% (1145.6/574.9/232.0 vs
1144.5/573.6/232.0); contention backoff family unchanged, movers ±2.4%.
B.1 declined on measured evidence (see its entry); B.3 declined per
the rule above — no library change shipped, so §8 stays frozen. The
24-core (l) re-run was pending machine availability (VM workload held
load 8–80). **Resolved 2026-12-27 on l2** — twin silicon of the
baseline machine (same Threadripper PRO 3945WX, same go 1.27.5 via
nix): the strategy-throughput matrix matched the 2026-12-25 baseline
on 36/36 cells within ±4% (success zones exact; the structural
SpinThenYield 32p collapse reproduces at −1.9%; retry-heavy cells
slightly better), run as an asymmetric test under l2's persistent
shared-server load — a match proves the load did not interfere. No
regression; recorded in the dated 2026-12-27 section of
STRATEGY-TEST-ANALYSIS.md. A clean idle-gated refinement on l itself
remains armed (single-shot watcher).

## Phase C — Classifier + report (small)

- **C.1 New verdict: `shard-harvest-cap`** (advisory, pure, tested):
  degraded + `itemsP99 < 0.5 × maxItems` + `idleWakes` low + tail
  `ringLen` low + `fullRejected > 0`. Design §7.2 rule table + ordering
  (before `spinner-starved`? — it shares the low-ringLen shape with
  nothing else, so order is cheap to pin by tests).
  **Implemented (2026-12-26) with two draft conditions corrected on
  measured evidence** (the collapsing cells + the A.2 frequency
  variants): `idleWakes low` dropped (the 1 ms-wake positives idle at
  44–82% — the fraction tracks wake/backoff cadence, not the pathology)
  and `itemsP99 < 0.5 × maxItems` dropped (positives sit at 0.87–0.99);
  the implemented signature is achieved < 95% of drain capacity (the
  complement of consumer-drain-bound's ±5% band) + fullRejected/writes
  ∈ [0.05, 2) (the ceiling is new: blocked-and-sleeping producers
  measure 0.13–0.61 rejects/write, movers and spinners 3–273 — the
  ceiling excludes retry storms) + casFail ≤ 50% (dual of
  writer-contention) + tail ringLen < 50%. Ordered after
  `spinner-starved` (STY reject counts are spin-polluted; the ceiling
  already excludes them, ordering is belt-and-braces) and before
  `writer-contention` (channel-exclusive by construction). Verified
  against all 24 pre-fix suite cells and the post-B.2 gate cells: fires
  on the 6 collapsed stay-on-shard cells + the user-sized 1024-ring
  gate cell; silent on every mover, STY, consumer-drain-bound, and
  post-fix cell. Fixtures + boundary tests committed.
- **C.2 Compound verdict** for the extreme-oversubscription overlap
  recorded in §7.2's rule-order note (spinner-starved ∧ consumer-drain) —
  only if more machines contribute runs that show it recurring.
  **Implemented (2026-12-26)**: D.1's machine-class sweep (4-thread and
  6-thread SMT classes) reproduced the overlap on 16p SpinThenYield
  cadence cells — the trigger the decline was gated on — so the compound
  verdict `consumer-drain-bound+spinner-starved` now names both
  conditions when both hold, instead of silently preferring the first.
  Pinned by a table case and the measured D.1 fixture
  (`compound-drain-spinner-16p-10ms-6t.log`).

## Phase D — Machine-class gap (blocked on hardware)

The matrices cover 24-core (l) and 2-core (hp5). The 4–16-core middle —
where most deployments live — needs a machine or a dedicated idle window;
re-run all three suites, append dated sections. No code.

**Recorded (2026-12-26, hp5 isolcpus, `~/d1`)**: done for the available
classes. hp5 is a 4-core/8-thread Ryzen whose CPUs 2–7 are kernel-isolated
(`nohz_full`, `rcu_nocbs`, performance governor, `max_cstate=1`); two
SMT configs cover the middle: 4-thread (2 physical cores) and 6-thread
(3 physical cores). All three suites re-run on both, dated section in
STRATEGY-TEST-ANALYSIS.md. Findings: the B.2 floor holds on every class
(99.6–100.1%); consumer cadence ceilings are machine-class invariant
(±1% across 2-core/4t/6t); the 2-core mover variance collapses on ≥4
threads; SpinThenYield drops are non-monotonic in GOMAXPROCS (3% → 10%
→ 23% for 8 spinners at 2c/4t/6t — observed, mechanism untested); C.1
held out-of-sample (zero harvest-cap suite firings, zero false
positives, first real shard-imbalance firing); the CDB∧spinner overlap
recurred, triggering C.2 (implemented). **Resolved 2026-12-27**: the
8-thread full-machine class (hp5 CPUs 0–7, mixed isolation) and the
24-thread class (l2, twin silicon of the baseline machine, shared
server, asymmetric no-regression test — 36/36 cells match the baseline
within ±4%) joined the sweep; STY drops are non-monotonic with a peak
at 6 threads (3% → 10% → 23% → 9.5%); the compound verdict fires on
every oversubscribed class and correctly not at 16p on 24 threads
(undersubscribed). A clean idle-gated 24-core refinement on l remains
armed (single-shot watcher, `~/d24`).

## Non-goals

- Library API changes beyond an optional B.3 variant.
- Making stay-on-shard strategies shard-movers by default.
- Any CI timing gates (unchanged policy).

## Evidence pointers

hp5 `~/mq5/d55-shard-out/` (per-cell logs, auto-profiles in
`profiles/20261226-114714/`); the matrices and fit table in
STRATEGY-TEST-ANALYSIS.md; `~/mq5/final.log` for the queue record.
