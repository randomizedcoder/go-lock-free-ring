# Implementation Status — Shard Harvest-Cap Cycle

Tracking document for [PLAN-SHARD-SCALING.md](PLAN-SHARD-SCALING.md);
updated in the same PR as the work it records. Evidence links point at hp5
artifact archives or in-repo tests/docs.

Overall: **3 of 10 tasks done** · Phase A complete (model corrected by its
own prospective test) · Phase B next · B.3 decision deferred to Phase B
entry · last updated 2026-12-26

Legend: ⬜ Not started · 🔄 In progress (note the branch) · ✅ Done (PR +
evidence required — no ✅ without evidence)

| Phase | Tasks | Done | Status |
|-------|------|------|--------|
| A — Analysis close-out | 3 | 3 | ✅ mechanism resolved (model corrected) |
| B — Fixes (cmd/ring + docs) | 4 | 0 | ⬜ next |
| C — Classifier + report | 2 | 0 | ⬜ gated on B |
| D — Machine-class gap | 1 | 0 | ⬜ blocked on hardware |

---

## Decisions (recorded before execution)

- **Verdict name** (C.1): `shard-harvest-cap` — as drafted in the plan.
- **A.2 frequency variant**: included — two 10 s runs are cheap and the
  wake-rate proportionality is the strongest prospective confirmation
  available.
- **B.3 (full-reject shard rotation)**: decision deferred to Phase B
  entry. If B.1 + B.2 lift the collapsing cells to acceptance on their
  own, B.3 is declined-with-rationale (a library change that re-opens §8
  rows 1–3 must earn its cost). If either fix falls short, B.3 is
  reconsidered with the residual gap quantified.
- **Model correction (2026-12-26, Phase A)**: the plan's original
  wake-cap formula (`wakeRate × liveCap × 0.5`) fit all 5 ms suite cells
  but was a degenerate fit — numerically identical to the true
  `liveCapacity/BackoffDuration` at the suite's fixed cadence. A.2's
  frequency lever broke the tie (wake ×5 → rate ×1.18, refuting any
  `wakeRate` term); the capacity lever confirmed (×4 capacity → ×4.07
  rate). Plan Background rewritten around the producer full-reject
  backoff cycle; B.1's rationale strengthened (it removes the cycle
  entirely), B.2 extended (auto-size also couples total to the wake
  interval — the 256-slot/1 ms discovery).
- Machine protocol: hp5 idle-gated as before (loadavg logged per step,
  contaminated steps discarded and documented, never recorded).

---

## Phase A — Analysis close-out (no code)

| Task | Description | Status | Date | Evidence |
|---|---|---|---|---|
| A.1 | Fit the harvest-cap model across all 24 shard-set cells; record residuals | ✅ | 2026-12-26 | Stay-on-shard cells (SleepBackoff −0.2/−1.0/−1.2/−2.5%, AdaptiveBackoff −0.2/−0.2/+0.3/−1.3%) fit `liveCapacity/BackoffDuration`; movers offered-bound with retry overhead (Hybrid −1%, NextShard −1 to −6%, RandomShard −3 to −14%); SpinThenYield compounds spinner starvation (−29/−48% at 32/64sh, drops 62–90%) — ceiling-only prediction, recorded as such. Script + table in `/tmp/shardfit/` (local), source logs `mq5/d55-shard-out/logs/` (hp5) |
| A.2 | Prospective reproduction: capacity lever (ring ×4) and wake-rate lever (1 ms/2 ms, ring fixed); ×3 reps each | ✅ | 2026-12-26 | `~/a2-harvest/` on hp5 (a2.sh, a2b.sh, a2c.sh + logs + load log). Medians: ring×4 587.2 (predicted 594), 1 ms auto-ring 36.5 (32-slot live capacity — auto-size couples total to wake interval: new finding), 1 ms fixed-ring 170.9, 2 ms fixed-ring 153.6 (predicted 148.5; the +15% is the weak sip-frequency lift). **Refuted the plan's `wakeRate` term** (×5 wakes → ×1.18 rate); capacity lever linear (×4.07) |
| A.3 | Replace the hypothesis paragraph in STRATEGY-TEST-ANALYSIS.md with the resolved mechanism, formula, and A.2 confirmation | ✅ | 2026-12-26 | STRATEGY-TEST-ANALYSIS.md shard-scaling section: mechanism resolved paragraph (backoff cycle, formula, both levers, 98%-idle pprof, mover escape-by-construction, user levers); PLAN-SHARD-SCALING.md Background rewritten (corrected model, degeneracy note, lever table) |

## Phase B — Fixes (gated on A)

| Task | Description | Status | Date | Evidence |
|---|---|---|---|---|
| B.1 | Consumer drain-until-quota loop in `cmd/ring` (re-walk until `maxItems` or two consecutive empty walks; per-wake histogram aggregation preserved) | ⬜ | — | — |
| B.2 | Auto-size per-shard depth floor: `perShardDepth ≥ multiplier × arrivalsPerWake / min(producers, numShards)` | ⬜ | — | — |
| B.3 | (optional, decision deferred) Full-reject shard rotation for stay-on-shard strategies as an opt-in variant | ⬜ | — | — |
| B.4 | README guidance: `RingShards` vs `GOMAXPROCS` for stay-on-shard strategies | ⬜ | — | — |

Acceptance (hp5 shard-set re-run): SleepBackoff/AdaptiveBackoff ≥ 90% of
expected at 32/64 shards (from 18%); NextShard/Hybrid/RandomShard within
±2% of recorded cells; consumer-scaling suites within ±2%; contention
suite unchanged; 24-core (l) shard-set re-run clean. If B.3 is taken:
§8 rows 1–3 re-measured (root + v2).

## Phase C — Classifier + report (gated on B)

| Task | Description | Status | Date | Evidence |
|---|---|---|---|---|
| C.1 | `shard-harvest-cap` verdict: rule (degraded + `itemsP99 < 0.5×maxItems` + `idleWakes` low + tail `ringLen` low + `fullRejected > 0`), design §7.2 table + ordering, classifier + tests | ⬜ | — | — |
| C.2 | Compound verdict for the §7.2 extreme-oversubscription overlap — only if it recurs in new runs | ⬜ | — | — |

## Phase D — Machine-class gap (blocked on hardware)

| Task | Description | Status | Date | Evidence |
|---|---|---|---|---|
| D.1 | Run all three scaling suites on a 4–16-core machine; append dated sections | ⬜ | — | — |
