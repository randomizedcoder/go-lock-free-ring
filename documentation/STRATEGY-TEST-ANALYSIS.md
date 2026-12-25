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

## Future Work (diagnostic instrumentation)

The design for the instrumentation ideas below — per-write latency
percentiles, CAS-failure and backoff counters per shard, consumer drain
histograms, automatic pprof capture, and the isolating test matrices — is
specified in [DESIGN-DIAGNOSTIC-INSTRUMENTATION.md](DESIGN-DIAGNOSTIC-INSTRUMENTATION.md)
(phases, APIs, overhead budgets, and acceptance criteria). The strategy
comparison report (`-report`) already aggregates per-case throughput and
drop rate.
