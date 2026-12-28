# Implementation Status — Performance Next Steps

Tracking document for [PLAN-PERFORMANCE-NEXT.md](PLAN-PERFORMANCE-NEXT.md);
updated in the same PR as the work it records. Evidence links point at
artifact archives or in-repo tests/docs.

Overall: **0 of 10 tasks done** · plan accepted 2026-12-27 · execution
order: B, D (measurement) → C (harness) → A (library cycle) → E
(conditional)

Legend: ⬜ Not started · 🔄 In progress (note the branch) · ✅ Done (PR +
evidence required — no ✅ without evidence) · 🚫 declined (rule cited)

| Phase | Tasks | Done | Status |
|-------|------|------|--------|
| A — Parallel consumers | 5 | 0 | ⬜ un-freezes DESIGN §8 (new cycle) |
| B — High-offer gap | 1 | 0 | ⬜ measurement only |
| C — Strategy auto-select | 2 | 0 | ⬜ harness only |
| D — v2 typed drain | 1 | 0 | ⬜ make-or-break measurement |
| E — Shard-activity bitmap | 1 | 0 | ⬜ conditional on A–D |

---

## Decisions (recorded before execution)

- **Phase A decline rule:** readers=2 at 16p×200 on 24t < 3000 Mb/s
  (< 1.3× single-reader) → decline the reader API; record the
  measurement and close.
- **Phase B decision rule:** every class ≥ 95% of the model ceiling at
  every cadence → small-class motivation for A weakens; re-rank A behind
  C.
- **Phase C decline rules:** any class more than 1% below AdaptiveBackoff
  under Auto → decline Auto; if the collapse boundary is not a
  producers/GOMAXPROCS ratio → guidance-only.
- **Phase D decline rule:** macro delta < 0.5% on both classes → record
  "typed drain does not move the ceiling"; close.
- **Phase E decline rule:** no cell ≥ +2% → decline; the 8p×64sh record
  bounds the win at ~1%.

## Task log

| Task | Description | Status | Date | Evidence |
|------|-------------|--------|------|----------|
| A.1 | Library: `ShardedRingReader` (contiguous shard blocks, per-reader rotation); metrics Reads/DrainWakeups/DrainIdle → atomic; `-race` 2-reader test | ⬜ | — | — |
| A.2 | Harness: cmd/ring `-readers=N`, one ticker signaling N readers; N=1 = exact current path | ⬜ | — | — |
| A.3 | Scaling gate: 16p×200 on 24t, readers=2 ≥ 3040 Mb/s (~0 drops); then 32p×200 readers {2,4} saturation map | ⬜ | — | — |
| A.4 | No-regression: readers=1, all three suites, 2-core + one wide class, ±1% of recorded matrices | ⬜ | — | — |
| A.5 | Productionize: v2 mirror, README/DESIGN record, CHANGELOG at release | ⬜ | — | — |
| B.1 | 16p×200 × cadences {5,10,20,50}ms × {SB,AB,NS} on 2c/4t/6t/8t/24t; dated ceiling-fraction table | ⬜ | — | — |
| C.1 | cmd/ring `strategy=Auto` (producers ≤ 0.75×GOMAXPROCS → STY else AB); log the choice | ⬜ | — | — |
| C.2 | Pin the STY boundary on 24t (18/20/24/28p, success-zone rates); refine or falsify the ratio | ⬜ | — | — |
| D.1 | Paired v1/v2 benches: micro (drain ns/op, allocs/op) + macro (5 ms cadence cell, 2c + 8t) | ⬜ | — | — |
| E.1 | Conditional: bitmap prototype, 8p×64sh movers on 4t/6t/8t; decline below +2% | ⬜ | — | — |
