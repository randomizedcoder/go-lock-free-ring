# Strategy Test Results Analysis

Performance analysis from the strategy comparison matrix
(`make test-strategy-throughput`: all 6 strategies × {8, 16, 32} producers ×
{100, 200} Mb/s per producer, 10s per case, shard count matched to
producers, 5ms consumer cadence, 1450-byte packets — 36 cases).

## Test Environment

- **CPU**: AMD Ryzen Threadripper PRO 3945WX 12-Cores (24 threads)
- **Date**: 2026-12-25 (re-measured; the 2025-12-27 results are superseded)
- **Go Version**: 1.27.5

**What changed since the 2025-12-27 matrix.** The data generator's
high-rate pacing was rewritten from `rate.Limiter.Wait` to absolute-target
busy-wait: the limiter's timer wakes run late by the OS quantum under load,
so the old matrix's *producers* could not sustain the offered rates (the
same defect the 10 Mbps accuracy test exposed in CI — see the pacing-mode
comment in `data-generator/data-generator.go`). The ring's slot indexing
also moved to a power-of-two mask (IMPROVEMENTS.md P3.1). The old tables
showed every strategy degrading at 32 producers and NextShard collapsing at
16×200 (986 Mb/s); those numbers measured the *pacer*, not the strategies.

---

## Success Zone (≤ 1600 Mb/s offered)

| Config | All strategies |
|--------|----------------|
| 8p × 100Mb (800 Mb/s) | 100.0% — identical, 0 drops |
| 8p × 200Mb (1600 Mb/s) | 100.0% — identical (SpinThenYield 99.8%) |
| 16p × 100Mb (1600 Mb/s) | 100.0% (SpinThenYield 98.2%, 1.7% drops) |

Below the consumer's drain rate, every strategy delivers the offered load
exactly. This supersedes the 2025-12-27 quick/standard sections (40 and
400 Mb/s): those loads are far below the ceiling, so the "all strategies
identical" conclusion carries over unchanged.

## Degradation Zone (3200 Mb/s offered — 16p × 200Mb)

| Strategy | Achieved | % of offered | Drop rate |
|----------|----------|--------------|-----------|
| NextShard | 2323.6 Mb/s | 72.6% | 0.0% |
| RandomShard | 2323.6 Mb/s | 72.6% | 0.0% |
| AdaptiveBackoff | 2322.7 Mb/s | 72.6% | 0.0% |
| SleepBackoff | 2305.3 Mb/s | 72.0% | 0.0% |
| SpinThenYield | 2285.1 Mb/s | 71.4% | 28.5% |
| Hybrid | 2256.3 Mb/s | 70.5% | 0.0% |

**Finding (changed):** every strategy — *including NextShard* — lands on
the same ~2320 Mb/s ceiling. The 2025-12-27 "Critical Finding" (NextShard
significantly worse) is obsolete: the old 986 Mb/s was pacing starvation,
not the strategy's shard-iteration overhead.

## Severe Zone (32 producers)

| Strategy | 32p×100 (3200 offered) | 32p×200 (6400 offered) |
|----------|------------------------|------------------------|
| RandomShard | 2322.2 Mb/s (72.6%) | 2328.4 Mb/s (36.4%) |
| AdaptiveBackoff | 2322.3 Mb/s (72.6%) | 2327.6 Mb/s (36.4%) |
| NextShard | 2319.4 Mb/s (72.5%) | 2327.2 Mb/s (36.4%) |
| SleepBackoff | 2314.3 Mb/s (72.3%) | 2325.8 Mb/s (36.3%) |
| Hybrid | 2267.9 Mb/s (70.9%) | 2280.3 Mb/s (35.6%) |
| SpinThenYield | 706.9 Mb/s (22.1%), 77.9% drops | 627.8 Mb/s (9.8%), 90.2% drops |

**Finding (new):** five of six strategies hold the ceiling even at 32
producers. **SpinThenYield collapses above 16 producers**: its spinning
retry threads (32 of them on 24 logical CPUs) starve the producer
goroutines — achieved falls to ~700 Mb/s with 78–90% drops. The same
signature existed in the 2025-12-27 matrix (628/629 Mb/s at 32p), so it
is structural, not a regression: spin-then-yield trades CPU for latency,
and that trade inverts once spinners outnumber idle cores.

---

## Key Findings

### 1. The ceiling is the consumer's drain rate — now verified, not hypothesized

Every strategy at every producer count sustains exactly
`ReadBatch(1000)` per wake × 200 wakes/s (5ms cadence) × 1450 B
= **2320 Mb/s**. This resolves the 2025-12-27 open question ("likely
system-level: CPU scheduling, memory bandwidth, or consumer capacity"):
it is consumer capacity, precisely. The Retry Strategies section of the
README states the same mechanism.

### 2. NextShard's old penalty is gone

With producers that can actually sustain the offered rate, NextShard
matches the ceiling everywhere. It remains a reasonable choice for uneven
load; the old "avoid under extreme load" warning is retired.

### 3. SpinThenYield is a latency tool, not a throughput tool

- ≤ 8 producers: 99.8–100% (its intended niche — pure spin latency)
- 16 producers: 98.2–99.8%, first drops appear
- \> 16 producers: collapse (77–90% drops)

### 4. The ring is not the bottleneck

Five strategies, three producer counts, identical ceilings: the sharded
CAS protocol keeps up at 6400 Mb/s offered. What limits throughput is the
single consumer's drain rate.

---

## Strategy Recommendations for Users

| Scenario | Recommended Strategy | Reason |
|----------|---------------------|--------|
| **Low-moderate load** (< 1600 Mb/s) | Any (AutoAdaptive is the default) | All perform identically |
| **High load, graceful degradation** | Any except SpinThenYield | All hit the same consumer-drain ceiling with 0 drops |
| **Latency-sensitive, ≤ 8 producers** | SpinThenYield | Lowest latency when not saturated |
| **Avoid** | SpinThenYield above ~16 producers | Spinner threads starve producers; 78–90% drops |

---

## Resolved: Why Maximum Speed Isn't Reached

The 2025-12-27 analysis listed five candidate bottlenecks. Measured:

1. **Consumer bottleneck — confirmed.** The ceiling equals
   `ReadBatch(1000) × wake rate` exactly (2320 Mb/s at 5ms). A faster
   consumer cadence or a larger batch raises the ceiling proportionally
   (the 10ms default consumer drains ~1160 Mb/s — see the integration
   matrix in the README).
2. **Producer scheduling — only for SpinThenYield.** Spin-threads
   outnumbering logical CPUs starve producers (32p rows).
3. **Memory subsystem / atomic contention — ruled out.** Five strategies
   hold the ceiling at every producer count; a ring-side bottleneck would
   not be strategy-uniform.
4. **Rate-limiter accuracy — was the 2025-12-27 confound.** Fixed by the
   absolute-target pacing rewrite; producers now hit offered rates
   exactly (+0.00%) below the ceiling.

## Scaling Matrices on a 2-Core Machine (2026-12-26, hp5)

The three one-axis scaling testsets from the diagnostic design (§9) were
run on an isolated 2-core machine (hp5: AMD Ryzen 5 PRO 2400G, 2 logical
cores, GOMAXPROCS=2, Go 1.27, post-Phase-2 binaries, idle-gated). This is a
deliberately different machine class from the 24-core matrix above — at
16× oversubscription every cell differentiates strategies far more sharply
than on a wide machine, and the curves below are the measured shapes. Each
suite: 6 strategies × 4 cells, 10 s per cell; PASS thresholds are the
absolute validation rules (≥90% of expected, drops ≤0.5%), so cells in the
documented degradation zones fail by design — the FAIL rows carry the
data, not surprises.

### Contention scaling (constant 400 Mb/s offered; 4/8/16/32 producers)

| Strategy | 4p | 8p | 16p | 32p |
|---|---|---|---|---|
| SleepBackoff | 399.5 | 399.2 | 397.1 | 392.9 |
| AdaptiveBackoff | 399.9 | 398.9 | 397.6 | 394.8 |
| Hybrid | 399.5 | 398.7 | 393.9 | 383.4 |
| NextShard | 398.9 | 346.2 | 374.6 | 357.3 |
| RandomShard | 400.1 | 364.5 | 354.2 | 354.1 |
| SpinThenYield | 380.2* | 385.0* | 385.5* | 377.8* |

(\* SpinThenYield cells FAIL on drop rate: 1.9–5.1% drops at every width.)

On 2 cores the non-shard backoff strategies hold ~400 Mb/s across the
whole sweep — CAS contention does not degrade them even at 32 producers
(8× oversubscription). The shard-selecting strategies lose 9–13% beyond 4
producers: NextShard's and RandomShard's shard-selection on CAS failure
walks cold cache lines, which a narrow machine cannot amortize. The
SpinThenYield drop rate is flat across width here — its 2-core failure mode
is the spinner/consumer interaction, not producer-count scaling.

### Shard scaling (8p × 100 Mb/s offered; 8/16/32/64 shards)

| Strategy | 8 sh | 16 sh | 32 sh | 64 sh |
|---|---|---|---|---|
| Hybrid | 793.5 | 793.9 | 789.8 | 792.8 |
| NextShard | 785.1 | 789.4 | 687.1 | 712.6 |
| SleepBackoff | 798.7 | 587.7 | 293.4 | 144.8 |
| AdaptiveBackoff | 798.7 | 592.6 | 297.8 | 146.5 |
| SpinThenYield | 766.3 | 658.8 | 210.3 | 76.9 |

New finding, not visible on the 24-core machine: three strategies **collapse
as shard count grows** — SleepBackoff and AdaptiveBackoff to 18% at 64
shards, SpinThenYield to 10% with 90% drops. **Mechanism resolved** (2026-12-27,
hp5 lever runs — [PLAN-SHARD-SCALING.md](PLAN-SHARD-SCALING.md)
Background): a **producer full-reject backoff cycle**. The ring and
consumer are identical in every cell, but each stay-on-shard producer
writes to one fixed home shard of depth `totalCapacity/shards` (16 at 64
shards); the home shards fill, the producer's 10 fast retries fail, and
`SleepBackoff` sleeps the 10 ms `-backoff` default while the consumer
drains. Equilibrium: `sustained ≈ liveCapacity / BackoffDuration ×
itemBits` — fitted within 2.6% on every stay-on-shard cell and confirmed
prospectively by both levers (capacity ×4 → rate ×4.07 measured; wake rate
×5 → rate ×1.18, refuting the consumer-cadence alternative). The
collapsed cells' pprof shows the box 98% idle — neither scan cost nor
retry-storm CPU. Shard-movers (NextShard/Hybrid/RandomShard) escape by
construction: they try all 64 shards × 10 retries before ever sleeping,
so their live capacity is the whole ring — at astronomic full-reject
cost (187M in 10 s, ~273 per write) burned on otherwise-idle CPU.
Practical guidance: on narrow machines keep `RingShards` modest or use a
shard-moving strategy; both `-ringSize` depth and the 10 ms `-backoff`
default are the collapse's two terms and are user levers. `Shards:`
per-shard casFail spread is roughly even in all cells, so the
shard-imbalance rule does not fire — this is a full-reject/topology
pathology, not an imbalance one.

### Consumer scaling (16p × 100 Mb/s offered; drain every 5/10/20/50 ms)

| Strategy | 5 ms | 10 ms | 20 ms | 50 ms |
|---|---|---|---|---|
| SleepBackoff | 1586.5 | 1144.5 | 573.6 | 232.0 |
| AdaptiveBackoff | 1584.4 | 1140.7 | 575.7 | 232.0 |
| Hybrid | 1573.4 | 1142.0 | 574.4 | 232.0 |
| NextShard | 1433.0 | 1116.9 | 576.2 | 232.0 |
| RandomShard | 1484.0 | 1142.7 | 574.3 | 232.0 |
| SpinThenYield | 1013.9 | 717.4 | 570.8 | 231.7 |

The drain-ceiling model — capacity ≈ wakeRate × itemsPerWake × packetSize,
proportional to 1/frequency — is confirmed to within ~1–1.5% on every
strategy: predicted ceilings at 1000 items/wake are 2320/1160/580/232 Mb/s,
and at 10/20/50 ms the measured medians are 98.4–98.9/98.9/99.9–100.0% of
prediction. At 5 ms the ceiling (2320) exceeds the offered 1600 and every
strategy except SpinThenYield delivers the full offered rate. SpinThenYield
alone falls short at fast cadence (63% at 5 ms, 35% drops) — its 16 spinners
on 2 cores starve the consumer that must wake to drain them, the exact
interaction the consumer-drain-bound/spinner-starved boundary in the
classifier (design §7.2) resolves.

Artifacts: `~/mq5` on hp5 (`d55-{contention,shard,consumer}-run.txt`, load
logs, auto-profiles for degraded cells); classification runs D4.5 in
`~/mq2`–`~/mq6`; overhead A/Bs in `~/mq`–`~/mq6`.

### Post-fix re-run (2026-12-26, per-shard depth floor — B.2)

`cmd/ring`'s ring auto-size now applies a per-shard depth floor (each
home shard must absorb one producer's arrivals between wakes), which
sizes the 64-shard cell's ring 1024 → 8192. Full suite re-run on the
same machine ([PLAN-SHARD-SCALING.md](PLAN-SHARD-SCALING.md) Phase B):

| Strategy | 8 sh | 16 sh | 32 sh | 64 sh |
|---|---|---|---|---|
| SleepBackoff | 797.6 | 798.4 | 798.7 | 797.1 |
| AdaptiveBackoff | 798.8 | 800.2 | 798.3 | 798.6 |
| Hybrid | 796.0 | 793.1 | 794.6 | 789.4 |
| NextShard | 776.6 | 793.0 | 792.3 | 790.7 |
| RandomShard | 749.0¹ | 790.8 | 792.7 | 787.1 |
| SpinThenYield | 771.4* | 775.2* | 777.2* | 766.5* |

(\* SpinThenYield cells still fail validation on drop rate, 2.3–4.1%
— its residual spinner interference, unchanged by ring size. ¹ the 8-shard
RandomShard cell is variance-dominated on 2 cores: ×5 standalone runs
spread 700.7–776.0, median 712.9, with an identical code path — the
floor does not bind at shards = producers, so this is cell noise, not
regression.)

The collapse is eliminated at every shard count for both stay-on-shard
backoff strategies (18% → 99.6–100.0% of expected), and the mover
cells are within ±2% of their pre-fix values except where improved
(NextShard 32/64sh +15.3/+11.0%). The consumer-scaling cadence
ceilings are unchanged to ±0.5% (1145.6/574.9/232.0 vs 1144.5/573.6/
232.0 Mb/s), and the contention suite's backoff family is unchanged.
A drain-until-quota consumer re-walk (B.1) was implemented, measured,
and **declined**: it does not remove the backoff cycle on its own
(152.2 Mb/s with the old ring — the consumer sleeps while shallow home
shards fill), and with the floor every suite cell needs at most one walk,
so its extra walks only stole CPU from the retry-storming movers
(NextShard/RandomShard 8-shard cells regressed 4–8%).

Artifacts: `~/b-accept` on hp5 (gate cells, three suite runs with
per-step load logs, the ×5 RandomShard variance series).

### D.1 — machine-class sweep (2026-12-26, 4-thread and 6-thread SMT)

Phase D of [PLAN-SHARD-SCALING.md](PLAN-SHARD-SCALING.md). hp5 is an
AMD Ryzen 5 PRO 2400G (4 cores / 8 threads) whose CPUs 2–7 are kernel
isolated (`isolcpus`, `nohz_full`, `rcu_nocbs`; performance governor,
`max_cstate=1`, 2 GB hugepages) — the historical 2-core runs used the
un-isolated CPUs 0–1, these runs use the isolated set via `taskset`:

- **4t**: CPUs 2–5 — 4 threads on 2 physical cores (SMT), GOMAXPROCS=4
- **6t**: CPUs 2–7 — 6 threads on 3 physical cores (SMT), GOMAXPROCS=6

Machine otherwise idle; per-step loadavg in `~/d1/d1.log` (entries in the
4–6 range during suites are the runs' own load on the isolated cores).
Tree at `3af1a11`. Gate cells (8p×100 Mb/s, 64 shards, SleepBackoff):

| Cell | 2-core | 4t | 6t |
|---|---|---|---|
| auto-sized (ring 8192) | 798.6 | 798.9 | 799.8 |
| user ring 1024 | 145.2 | 141.6 | 140.8 |

The floor holds on every machine class measured; the user-sized collapse
reproduces identically (p99 = max = 128 — the hard `liveShards ×
shardDepth` cap) and both gate logs classify `shard-harvest-cap`
(confidence 1.0). Shard-suite means (8/16/32/64 shards):

| Strategy | 4t | 6t | 2-core (post-B.2) |
|---|---|---|---|
| SleepBackoff | 798.2–798.7 | 799.0–800.4 | 797.1–798.7 |
| AdaptiveBackoff | 797.9–801.0 | 799.0–800.7 | 798.3–800.2 |
| Hybrid | 791.4–797.7 | 790.9–798.2 | 789.4–796.0 |
| NextShard | 790.3–797.6 | 791.1–799.3 | 776.6–793.0 |
| RandomShard | 794.5–797.4 | 790.3–798.9 | 749.0–792.7 |
| SpinThenYield | 711.5–726.6 (d 8.9–10.7%) | 612.9–619.8 (d 22.5–23.3%) | 766.5–777.2 (d 2.3–4.1%) |

Consumer cadence ceilings are machine-class invariant — the model's
`wakeRate × maxItems × packetBits` has no GOMAXPROCS term, and the
numbers agree within ±1%: SleepBackoff 16p 5/10/20/50 ms measured
1592.4/1150.7/579.9/230.7 (4t) and 1595.2/1153.4/579.9/232.0 (6t)
against 1590.3/1145.6/574.9/232.0 (2-core). Contention backoff families
pass everywhere; movers degrade only at 16p/32p (NextShard 32p
324.7/336.7 = 81.2/84.2%, RandomShard 32p 315.3/330.6 = 78.8/82.7%).

Findings, measured:

1. **The 2-core mover variance collapses on ≥4 threads.** The 8-shard
   RandomShard cell spread 700.7–776.0 across ×5 standalone runs on
   2 cores (§B acceptance); on 4t/6t every mover cell sits 790–799
   with no special handling — the retry storms stabilize when the
   scheduler has spare threads.
2. **SpinThenYield drops are non-monotonic in GOMAXPROCS**: ~3% (2
core), ~10% (4t), ~23% (6t) for the same 8 spinners. More schedulable
   threads deepen the spinner/consumer interference rather than
   relieving it. Observed, mechanism untested — a hypothesis for a
   future campaign, not a claim.
3. **The C.1 verdict held out-of-sample.** Across 144 suite cells:
   zero `shard-harvest-cap` firings (the auto-size floor removes the
   pathology from every suite cell) and zero false positives — the
   2× reject ceiling excluded every mover and spinner cell on both
   new classes, as calibrated on 2-core data. 36 `consumer-drain-bound`
   (all cadence cells, all strategies), 13 `spinner-starved`, and the
   first real `shard-imbalance` firing (6t 32p RandomShard, 82.7%,
   max-shard casFail > 5× median — the low-confidence hypothesis rule
   surfacing per-shard spread for human adjudication, observed once).
4. **The consumer-drain ∧ spinner overlap recurs on both new machine
   classes** (16p SpinThenYield cadence cells on 4t and 6t) — the
   trigger C.2's decline was gated on. C.2 is implemented: the compound
   verdict `consumer-drain-bound+spinner-starved` names both instead
   of silently preferring the first.

Harness note: the stored per-cell logs carry 9 `[stats]` intervals
while the suite's live parse includes the final partial interval, so
the suite-recorded rates (in the `-run.txt` files) differ slightly
from a re-parse of the stored logs near classification boundaries —
classification re-runs must use the suite-recorded rates.

Artifacts: `~/d1` on hp5 (`d1.log` load record, gate cells, six suite
runs with reports and auto-profiles).

## Future Work

Everything the original instrumentation design called for is implemented
and measured: per-write latency percentiles, CAS-failure and backoff
counters per shard, consumer drain histograms, automatic pprof capture of
degraded cells, the bottleneck classifier, the `-report` aggregation, and
the isolating test matrices — overhead budgets in
[DESIGN-DIAGNOSTIC-INSTRUMENTATION.md](DESIGN-DIAGNOSTIC-INSTRUMENTATION.md)
§8, the measured matrices in the section above.

What the instrumentation *found* is the forward roadmap:

1. **Verify the shard-scaling collapse mechanism.** The 64-shard
   stay-on-shard collapse (10–18% of expected) is recorded with measured
   curves but only a labeled hypothesis for its mechanism (per-shard fill
   pressure vs. consumer scan cost — the ring and consumer are identical in
   every cell, so the split follows from where retries concentrate writes).
   The auto-profiled degraded cells (`~/mq5` pprof captures on hp5) hold
   the evidence; a future analysis reads them and settles it.
2. **Fix it if confirmed.** Candidates: a shard-occupancy hint so
   `ReadBatchInto` can skip empty shards without walking them (bitmap or
   non-empty counter, maintained on the write path), guidance or
   auto-sizing for `RingShards` on narrow machines, or a shard-moving
   fallback inside the stay-on-shard strategies when full-reject storms
   are detected.
3. **Classifier refinement at extreme oversubscription.** *(Resolved,
   D.1/C.2, 2026-12-26: the overlap recurred on the 4-thread and
   6-thread classes and now carries the compound verdict
   `consumer-drain-bound+spinner-starved`.)*
4. **More machine classes.** *(Partially resolved, D.1: the matrices
   now cover 2-core, 4-thread SMT, 6-thread SMT, and 24-core; the
   remaining gap — a clean 8–16-thread idle window on the 24-core
   machine — is pending its VM workload releasing.)*
