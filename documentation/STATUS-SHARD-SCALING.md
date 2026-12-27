# Implementation Status — Shard Harvest-Cap Cycle

Tracking document for [PLAN-SHARD-SCALING.md](PLAN-SHARD-SCALING.md);
updated in the same PR as the work it records. Evidence links point at hp5
artifact archives or in-repo tests/docs.

Overall: **0 of 10 tasks done** · Phase A (analysis) in progress ·
B.3 decision deferred to Phase B entry · last updated 2026-12-26

Legend: ⬜ Not started · 🔄 In progress (note the branch) · ✅ Done (PR +
evidence required — no ✅ without evidence)

| Phase | Tasks | Done | Status |
|-------|------|------|--------|
| A — Analysis close-out | 3 | 0 | 🔄 in progress |
| B — Fixes (cmd/ring + docs) | 4 | 0 | ⬜ gated on A |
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
- Machine protocol: hp5 idle-gated as before (loadavg logged per step,
  contaminated steps discarded and documented, never recorded).

---

## Phase A — Analysis close-out (no code)

| Task | Description | Status | Date | Evidence |
|---|---|---|---|---|
| A.1 | Fit the harvest-cap model across all 24 shard-set cells; record residuals | ⬜ | — | — |
| A.2 | Prospective reproduction: 8p×100 64-shard SleepBackoff cell with (a) ring auto-size ×4, (b) `-frequency=1ms`; predictions per the model | ⬜ | — | — |
| A.3 | Replace the hypothesis paragraph in STRATEGY-TEST-ANALYSIS.md with the resolved mechanism, formula, fit table, and A.2 confirmation | ⬜ | — | — |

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
