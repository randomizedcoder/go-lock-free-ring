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

### Deferred 24-thread no-regression + 8-thread class (2026-12-27)

Closes the Phase B deferral (the 24-core no-regression re-run) and
extends the D.1 sweep with two more machine classes. Trees at `3af1a11`
(8t, same as D.1) and `9e59a87`/v1.2.0 (24t). Gate cells now cover
five classes:

| Gate cell (8p×100 Mb/s, 64 shards) | 2-core | 4t | 6t | 8t | 24t |
|---|---|---|---|---|---|
| auto-sized (ring 8192) | 798.6 | 798.9 | 799.8 | 798.5 | 800.0 |
| user ring 1024 (collapses) | 145.2 | 141.6 | 140.8 | 145.0 | 145.9 |

Both user-sized cells classify `shard-harvest-cap`; the floor holds on
every class measured.

**8t — hp5 full machine** (all 4 physical cores, SMT, CPUs 0–7; a
mixed-isolation class — CPUs 0–1 are the un-isolated housekeeping pair,
unlike the clean 4t/6t configs; otherwise idle, load logged per step,
`~/d8`). Shard suite: movers/Hybrid 99.0–100.0% (792–800 Mb/s);
SpinThenYield 720.0–725.9 (90.0–90.7%) with 9.22–9.79% drops. Consumer
cadence ceilings 1599.0/1159.9/578.6/232.0 — within ±1.3% of every other
class; movers at 5 ms: NextShard 98.6%, RandomShard 99.3%. Contention:
movers degrade only at 32p (NextShard 373.1 = 93.3%, RandomShard
362.8 = 90.7%); SpinThenYield fails 8p+ on drops (9.88% at 8p×50,
rate 90.05%). Classifier: zero harvest-cap suite firings and zero false
positives on a 4th class; 3 compound + 1 spinner on the 16p
SpinThenYield cadence cells (16 > 8 — oversubscribed).

**The SpinThenYield drop series gains a 4th point and is genuinely
non-monotonic**: ~3% (2-core) → ~10% (4t) → ~23% (6t) → **9.5% (8t)** —
the drop rate peaks at 6 threads and falls when every spinner gets its
own thread (8 spinners, 8 threads). Observed-only; mechanism untested.

**24t — l2, twin silicon of the baseline machine** (same Threadripper
PRO 3945WX 12C/24T, same go 1.27.5 via nix develop; a shared server —
persistent k3s/cilium/prometheus/clickhouse stack plus a QEMU VM,
loadavg 13–23 logged per step, `~/d24`; tree `9e59a87` = v1.2.0).
l2 never goes idle, so the deferred no-regression check ran as an
**asymmetric test**: a cell matching the 2026-12-25 baseline proves the
load did not interfere; a low cell would be inconclusive and discarded.
Result — **36/36 cells match the baseline within ±4%, no regression**:

| Zone | l2 post-B.2 | baseline (pre-B.2) | delta |
|---|---|---|---|
| 8p×100, 8p×200 (success) | all 100.0%, 0 drops | 100.0% | exact |
| 16p×100 (success) | all 100.0%; STY 100.0%/0.03% drops | 100.0%; STY 98.2%/1.7% drops | STY +1.8% |
| 16p×200 (degradation) | 2316.2–2319.9 | 2256.3–2323.6 | −0.2% … +2.8% |
| 32p×100 movers | 2317.2–2319.8 | 2314.3–2322.3 | −0.2% |
| 32p×100 SpinThenYield | 693.8, 78.16% drops | 706.9, 77.9% drops | −1.9% |
| 32p×200 (severe) | 652.3–2319.7 | 627.8–2328.4 | movers −0.3%; STY +3.9% |

The SpinThenYield 32p collapse is structural (32 spinners outnumber 24
CPUs; the baseline recorded the same signature) and reproduces on twin
silicon. The retry-heavy cells come in slightly *better* post-B.2 (STY
16p cells +1.5/+1.8%, Hybrid 16p×200 +2.8%) — consistent with the
per-shard depth floor giving retrying producers more headroom; recorded
as measured, causality not isolated.

24t suites (shared-server environment; the matrix above matching an
idle baseline on twin silicon demonstrates the load does not perturb
measurements at these offered rates): shard suite 800.0 across every
strategy × shard count (SpinThenYield included — 8 spinners on 24
threads); consumer cadence ceilings land exactly on the model
(1600.0/1159.9/580.0/232.0 = 99.99–100.0% of `wakeRate × maxItems ×
packetBits`); contention movers pass everywhere (32p: NextShard 99.6%,
RandomShard 99.8%), SpinThenYield fails only at 32p on drops (395.5 =
98.9%, 1.07% drops). Classifier: zero harvest-cap suite firings, zero
false positives on a 5th class, and **no spinner or compound verdicts —
16 producers on 24 threads are undersubscribed (16 ≤ GOMAXPROCS)**; the
SpinThenYield 20/50 ms cadence cells close as plain
`consumer-drain-bound`. The compound verdict thus fires exactly when
oversubscription holds (2-core/4t/6t/8t) and not when it doesn't.

**Contention movers improve monotonically with thread count** (32p
NextShard): 81.2% (4t) → 84.2% (6t) → 93.3% (8t) → 99.6% (24t).

The clean-idle 24-core refinement remains armed: a single-shot
idle-gated watcher on l (`~/d24`; sustained loadavg 1-min < 4 and
15-min < 6 for 10 minutes) will re-run the three suites when its VM
workload releases, to confirm the 24t columns under the same idle-gated
discipline as the other classes.

Artifacts: `~/d8` on hp5, `~/d24` on l2 (`run.log` load record, matrix,
gates, three suite runs with reports and auto-profiles).

### B.1 — the high-offer gap: the cadence ceiling holds on every class and both architectures (2026-12-28)

[PLAN-PERFORMANCE-NEXT.md](PLAN-PERFORMANCE-NEXT.md) Phase B: the 2320
Mb/s model ceiling (wakeRate × maxItems × packetBits, 5 ms × 1000 × 1450 B)
had only ever been demonstrated on the Threadrippers — the small classes
never saw more than 1600 offered. Cells: 16p×200 (3200 offered) × cadences
{5, 10, 20, 50} ms × {SleepBackoff, AdaptiveBackoff, NextShard}, direct
ring runs, 10 s per cell, loadavg logged per step. Classes: hp5's four
(2c, 4t, 6t, 8t; loads 0.00–0.69 — idle-gated), l2 24t (load 3.17–4.82,
the persistent stack only), and a sixth class: **Apple M5 Pro (Mac17,9),
5 performance + 10 efficiency cores, darwin/arm64, GOMAXPROCS=15 ambient**
(macOS exposes no affinity control; nix-managed go 1.27.5; shared desktop —
VS Code active, load 0.89–2.15 during the cells, power mode 0, no thermal
warnings). Achieved Mb/s (percent of model ceiling):

| Strategy | ms | 2c | 4t | 6t | 8t | 24t | Apple 15t |
|---|---|---|---|---|---|---|---|
| SleepBackoff | 5 | 2303.1 (99.3%) | 2313.4 (99.7%) | 2314.7 (99.8%) | 2315.5 (99.8%) | 2318.6 (99.9%) | 2319.9 (100.0%) |
| SleepBackoff | 10 | 1150.9 (99.2%) | 1153.5 (99.4%) | 1156.0 (99.7%) | 1157.3 (99.8%) | 1159.8 (100.0%) | 1159.8 (100.0%) |
| SleepBackoff | 20 | 577.4 (99.6%) | 579.9 (100.0%) | 576.0 (99.3%) | 578.6 (99.8%) | 579.9 (100.0%) | 579.9 (100.0%) |
| SleepBackoff | 50 | 232.0 (100.0%) | 230.7 (99.4%) | 232.0 (100.0%) | 232.0 (100.0%) | 232.0 (100.0%) | 232.0 (100.0%) |
| AdaptiveBackoff | 5 | 2302.1 (99.2%) | 2314.7 (99.8%) | 2314.6 (99.8%) | 2313.3 (99.7%) | 2319.6 (100.0%) | 2319.9 (100.0%) |
| NextShard | 5 | 2272.2 (97.9%) | 2267.1 (97.7%) | 2280.8 (98.3%) | 2304.3 (99.3%) | 2319.8 (100.0%) | 2318.4 (99.9%) |
| NextShard | 10 | 1148.3 (99.0%) | 1153.5 (99.4%) | 1151.8 (99.3%) | 1161.1 (100.1%) | 1159.9 (100.0%) | 1159.9 (100.0%) |

(Remaining cells 99.3–100.1%, same shape.) l2's 5 ms cells match the
2026-12-25 baseline zone (2256–2324) under the shared-server load — the
asymmetric test passes again.

**Finding: every cell ≥ 97.7% of the model ceiling.** A 2-core consumer
completes 1000-item batches at 5 ms under 16 writers (99.3%) — the
marginal-2-core hypothesis is refuted. The cadence model holds on both
architectures and on heterogeneous P+E cores (the Apple class hits 100.0%
at 5 ms). The mover penalty at 5 ms shrinks with thread count (97.9% →
99.9%), consistent with the walk-cost findings above.

**B.1's pre-recorded decision rule fires:** no small-class deficit exists,
so Phase A (parallel consumers) is justified purely as the exceed-2320
capacity feature — it re-ranks behind Phase C. Recorded in
[PLAN-PERFORMANCE-NEXT.md](PLAN-PERFORMANCE-NEXT.md).

Two additional measured records from the Apple run:

- **Gates (ARM/darwin column):** auto-sized 800.0 (ring 8192 — the B.2
  floor holds on ARM); user-sized 1024 collapses to 146.5 and classifies
  `shard-harvest-cap` (confidence 1.0). The C.1 verdict has now fired
  correctly on six machine classes across two architectures with zero
  false positives.
- **C.2 preview (labeled, feeds Phase C):** SpinThenYield at 16 producers
  on 15 heterogeneous threads — barely 1.07× oversubscribed — collapses
  to 47.3% at 5 ms with a retry storm (rejects/writes 14.5–55.3 across
  cadences; the load 0.93–11.44 during these cells is the spinners' own
  load). On homogeneous 8t the same shape at 2.0× oversubscription
  reached 65.3%. Heterogeneous silicon collapses earlier and deeper —
  the boundary is likely architecture-dependent, which C.2's pinning must
  cover (24t and the Apple class). The 0.75 auto-select rule correctly
  avoids STY here (16 > 0.75 × 15 = 11).

Artifacts: `~/b1-apple` on dave-m5, `~/b1` on hp5 (per-class dirs) and on
l2 (`run.log` load records per step).

## Future Work

The next cycle is planned in
[PLAN-PERFORMANCE-NEXT.md](PLAN-PERFORMANCE-NEXT.md) — parallel
consumers past the single-consumer cadence ceiling, the unmeasured
high-offer gap on small classes, GOMAXPROCS-aware strategy auto-select,
the v2 typed-drain measurement, and a conditional bitmap experiment.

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
4. **More machine classes.** *(Resolved for the targeted middle and the
   wide end, 2026-12-27: the matrices cover 2-core, 4-thread SMT,
   6-thread SMT, 8-thread full-machine, and 24-thread (l2, twin of the
   baseline machine) — the deferred no-regression check closed 36/36.
   Remaining refinement: a clean idle 24-core re-run on l, armed as an
   idle-gated watcher, pending its VM workload.)*

### C.2 — the STY boundary is a producers/GOMAXPROCS ratio, pinned on both a homogeneous wide class and the heterogeneous Apple class (2026-12-28)

[PLAN-PERFORMANCE-NEXT.md](PLAN-PERFORMANCE-NEXT.md) Phase C. `cmd/ring
-strategy=Auto` resolves `producers ≤ 0.75 × GOMAXPROCS → SpinThenYield,
else AdaptiveBackoff`; the constant was a conservative interpolation
(holds at 16/24 = 0.67, collapses at 32/24 = 1.33 and — per the idle
8-thread series — 8/8 = 1.0 shows 9.5% reject distress). C.2 pins where
the transition actually sits. Cells: 1600 Mb/s offered (success zone),
5 ms cadence, 16 shards, 10 s, STY vs AB.

**Boundary matrix** (real packet loss = 1 − writes/offered; offered
1,379,310 per cell):

| Class (GOMAXPROCS) | producers | ratio | STY loss | AB loss |
|---|---|---|---|---|
| l2 24t | 18 | 0.75 | 0.09% (holds) | 0.03% |
| l2 24t | 20 | 0.83 | 0.002% (holds) | 0.002% |
| l2 24t | 24 | 1.00 | **54.2% — collapse** | 0.04% |
| l2 24t | 28 | 1.17 | **42.8% — collapse** | 0.03% |
| Apple 15t | 8 | 0.53 | 0% (holds) | 0% |
| Apple 15t | 11 | 0.73 | 0% (holds) | 0% |
| Apple 15t | 12 | 0.80 | 0% (holds) | 0% |
| Apple 15t | 16 | 1.07 | **51.1% — collapse** | ~0% |

The boundary is a **producers/GOMAXPROCS ratio, monotone, on both
architectures**: homogeneous 24t holds through 0.83 and collapses at
1.00; the heterogeneous Apple class holds through 0.80 and collapses at
1.07 — the earlier fear that P+E heterogeneity collapses at materially
lower ratios is not borne out (0.80 holds). The heterogeneous class is
*stricter* in one respect: its collapse point (1.07) sits closer to its
hold point (0.80) than the homogeneous class's measured span suggests,
so the unmeasured gap (0.80, 1.07] on Apple is where its boundary lives.

**Environment (recorded per step, artifacts `~/c2` on l2 and
`~/c2-apple` on dave-m5):** l2 ran under heavier shared load than the B.1
campaign (loadavg 12–28 across the steps vs. B.1's 3.2–4.8; the
persistent stack plus QEMU activity); Apple ran at 5.6–11.0. Direction
of error is one-sided: every AB cell sustained its model rate exactly
(1600.01–1600.26 at 1600 offered; 2321.26 vs. B.1's 2319.6 at 3200
offered), so the load did not interfere with the drain path — and
hold-points that hold under load hold a fortiori idle, while collapse
points under load only lower-bound the idle boundary (which can only sit
higher). 0.75 is below every measured hold-point on both classes.

**Verdict: the 0.75 constant is validated and kept** — one clean step
below the tightest measured hold band (0.80/0.83), with the idle 8t
series (ratio 1.0 → 9.5% reject distress) bounding the homogeneous
boundary from above at the same ratio where l2 collapses under load.

### C.2 acceptance — Auto never more than 1% below AdaptiveBackoff (2026-28-12, artifacts `~/c2-accept`)

Same-window STY/AB/Auto pairs on the cells where Auto diverges from AB
(all other class/cell combinations resolve Auto = AB by rule and are
covered analytically; tree `5a29dac` on all three hosts):

| Class | Cell (ratio, Auto→) | STY | AB | Auto | Auto/AB |
|---|---|---|---|---|---|
| Apple 15t | 8p×100 (0.53→STY) | 800.01 | 800.01 | — | = |
| Apple 15t | 8p×200 (0.53→STY) | 1599.98 | 1599.99 | 1599.98 (STY) | 100.00% |
| l2 24t | 8p×100 (0.33→STY) | 799.99 | 800.00 | — | = |
| l2 24t | 8p×200 (0.33→STY) | 1600.00 | 1600.03 | 1600.03 (STY) | 100.00% |
| l2 24t | 16p×200 (0.67→STY) | 2319.83 | 2321.26 | 2320.45 (STY) | 99.965% |
| hp5 8t | 16p×200 (2.00→AB) | — | 2320.07 | 2320.00 (AB) | 99.997% |

hp5 idle-gated (loadavg 0.00 both steps); every Auto run logged the rule
and its inputs, and every resolution matches the rule (0.53/0.33/0.67 →
SpinThenYield; 2.00 → AdaptiveBackoff). The 3200-offered cells cap at the
2320 cadence ceiling for every strategy (structural, see B.1).

**Acceptance (a) holds: no Auto cell more than 1% below AdaptiveBackoff
(worst 99.965%).** Acceptance (b) is vacuous in the measured set — no
cell has STY ≥ AB + 1% in throughput (STY's advantage is latency and
its sleep-free retry path, not rate); the rule's STY picks cost nothing
in sustained rate on any measured cell. One recorded characteristic: at
structural overload (3200 offered, 16p×200 on 24t) STY runs an 84%
reject ratio vs. AB's 7% — rate-neutral on the undersubscribed wide
machine, but CPU-wasteful; Auto only sees producers/GOMAXPROCS, not
offered load, so this is inherent to the rule and documented rather than
fixed.
