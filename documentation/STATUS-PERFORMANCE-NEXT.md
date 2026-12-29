# Implementation Status — Performance Next Steps

Tracking document for [PLAN-PERFORMANCE-NEXT.md](PLAN-PERFORMANCE-NEXT.md);
updated in the same PR as the work it records. Evidence links point at
artifact archives or in-repo tests/docs.

Overall: **9 of 10 tasks done, 1 declined by trigger — PLAN COMPLETE**
(2026-12-28) · plan accepted 2026-12-27 · execution order: B, D
(measurement) → C (harness) → A (library cycle) → E (conditional) ·
B.1's decision rule fired: no small-class deficit, A re-ranked behind C ·
D.1's decline rule fired: typed drain does not move the ceiling ·
**Phase C complete: Auto shipped and accepted, boundary pinned as a
ratio on both architectures** · **Phase A complete: the gate passed at
100.0% of offered (decline rule nowhere near), the model holds through
N=8, no regression on either class** · **Phase E declined by trigger:
no qualifying mover exists in the post-A evidence (r1 at exactly the
model; 72/72 wide-class cells within −0.07%; 2-core scatter is class
noise) and Anchor 5 bounds the win at ~1%** · machine classes include
Apple M5 Pro (5P+10E, darwin/arm64)

Legend: ⬜ Not started · 🔄 In progress (note the branch) · ✅ Done (PR +
evidence required — no ✅ without evidence) · 🚫 declined (rule cited)

| Phase | Tasks | Done | Status |
|-------|------|------|--------|
| A — Parallel consumers | 5 | 5 | ✅ gate passed at 100% of offered; model holds to N=8 |
| B — High-offer gap | 1 | 1 | ✅ rule fired — A re-ranked behind C |
| C — Strategy auto-select | 2 | 2 | ✅ rule shipped, boundary pinned, acceptance holds |
| D — v2 typed drain | 1 | 1 | ✅ rule fired — ceiling unmoved |
| E — Shard-activity bitmap | 1 | 0 | 🚫 **declined by trigger (2026-12-28)** — no mover > 2% below backoff anywhere in the post-A evidence; Anchor 5 bounds the win at ~1%; plan closes 9 executed + 1 declined |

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
| A.1 | Library: `ShardedRingReader` (contiguous shard blocks, per-reader rotation); metrics Reads/DrainWakeups/DrainIdle → atomic; `-race` 2-reader test | ✅ | 2026-12-28 | `reader.go`: `NewReader(group, groups)` (validation: groups ≥ 1, divides S, group in range) → reader owning [g·S/groups, (g+1)·S/groups) with per-reader rotation (`wakeups & blockMask`). Consumer metrics atomic (`metrics.go`): one Add per wake + one per batch, never per item — §8 cost shape preserved, write path untouched, DESIGN §5 amendment A5. Gates: `TestTwoReadersRaceLossless` (2 readers × 8 writers, 100k items, lossless, `-race`) ✓; `TestSingleReaderMetricsUnchanged` (Reads/Wakeups/Idle/Writes exactly as before) ✓; block coverage/disjointness + rotation histogram pinned; external-API fan-out test in the P6.4 suite. Full race suite green across all packages; lint ×2 + gosec clean |
| A.2 | Harness: cmd/ring `-readers=N`, one ticker signaling N readers; N=1 = exact current path | ✅ | 2026-12-28 | `-readers=N` (default 1; guards: N ≥ 1, N | ringShards, `-diag` must be off — single-consumer instrumentation). readers=1 = the untouched current path; readers>1 → `consumerMulti` (one ticker → per-reader buffered signal channels, non-blocking send = tick coalescing; per-reader B-trees; per-wake period publishing; `[stats] btree=` consumed−trimmed). Unit tests pin the guards; 2- and 4-reader end-to-end clean under `-race` (0 warnings, 274k items); full suite green; lint ×2 + gosec clean. Note for A.3: the scaling comparison must use `-diag=false` on both sides (the multi path requires it) |
| A.3 | Scaling gate: 16p×200 on 24t, readers=2 ≥ 3040 Mb/s (~0 drops); then 32p×200 readers {2,4} saturation map | ✅ | 2026-12-28 | l2 `~/a3` (tree eac0a96, loads 6.19–15.81): r1 2320.01/.16/.13 (baseline, `-diag=false`); **r2 3200.26/3199.96/3200.04 — 100.0% of 3200 offered** (bar 3040; consumed 99.996%, ~0 drops). Map: 32p r2 4639.84 (= 2×2320 capacity, fan-out binds); 32p r4 6406.77 (100.1%); 64p r8 probe 12,820 (100.3%, ~552k pps aggregate). **Sustained = min(offered, N×2320) at every point through N=8**; producer side not the wall in the measured set |
| A.4 | No-regression: readers=1, all three suites, 2-core + one wide class, ±1% of recorded matrices | ✅ | 2026-12-28 | **Wide (l2 24t, vs recorded d24 matrix): 72/72 cells paired, worst −0.07%** — ±1% passes with 14× margin. **2-core (hp5, paired A/B on the exact change, 5a29dac vs eac0a96, idle-gated, 3 runs/side):** stable cells pass ±1%; high-contention cells scatter ±1–12% in both directions, but the **same binary scatters up to ±12.28% against itself** on those cells (S006 319.61↔358.87) and every before↔after delta sits inside its cell's same-code envelope — the ±1% literal bar is unmeetable on 2-core contention cells by any binary; recorded with evidence. No delta attributable to the change. Artifacts `~/a4` on l2/hp5 |
| A.5 | Productionize: v2 mirror, README/DESIGN record, CHANGELOG at release | ✅ | 2026-12-28 | v2 `Reader[T]` (`NewReader` on `Ring[T]`, same validation/geometry/rotation; v2 metrics atomic, same cost shape) + mirrored race-discipline tests (typed 2-reader lossless — zero boxing — and single-reader metrics unchanged), all green under `-race`. Root README: reader-fan-out section with the measured map (when fan-out pays). v2 README: typed section. DESIGN §5 amendment A5. CHANGELOG Unreleased carries A.1/A.2/A.5 for the next release |
| B.1 | 16p×200 × cadences {5,10,20,50}ms × {SB,AB,NS} on 2c/4t/6t/8t/24t; dated ceiling-fraction table | ✅ | 2026-12-28 | Six classes (2c/4t/6t/8t loads 0.00–0.69 idle-gated; l2 3.17–4.82 environment recorded; **Apple M5 Pro 5P+10E darwin/arm64 added as a sixth class**, shared-desktop load 0.89–2.15). Every cell ≥ 97.7% of the model ceiling — 2-core completes 1000-item batches at 5 ms (99.3%), Apple 100.0% at 5 ms, l2 5 ms cells match the 2026-12-25 baseline. **Decision rule fired: no small-class deficit; A is exceed-2320 only, re-ranked behind C.** Bonus records: B.2 floor holds on ARM (gate 800.0, ring 8192; user-sized 1024 → 146.5, `shard-harvest-cap` fires — sixth class, second architecture, zero false positives); labeled C.2 preview: STY collapses at 1.07× oversubscription on heterogeneous cores (47.3% at 5 ms, rejects/writes 14.5–55.3) — C.2 now pins the boundary on 24t and Apple. Dated section + artifacts: STRATEGY-TEST-ANALYSIS.md (B.1, 2026-12-28), `~/b1-apple` on dave-m5, `~/b1` on hp5/l2 |
| C.1 | cmd/ring `strategy=Auto` (producers ≤ 0.75×GOMAXPROCS → STY else AB); log the choice | ✅ | 2026-12-28 | `resolveAutoStrategy` (cmd/ring/ring.go) with `autoSTYRatio = 0.75`; the choice and its inputs (producers, GOMAXPROCS, ratio) are logged: `Using retry strategy: SpinThenYield (strategy=Auto: producers=16 ≤ 0.75×GOMAXPROCS=24 (ratio 0.67))`. Unit table pins every measured collapse-table point (16/24→STY, 18/24 boundary→STY, 16/15 Apple→AB, 20/24→AB, 32/24→AB, 16/8→AB, 3/4 boundary→STY, 1/1→AB, gomaxprocs<1 clamped) + `parseStrategy` still rejects "auto" (Auto is main's job). Smoke: taskset 2-thread run resolves 1p→STY (0.50) via ambient GOMAXPROCS. Flag help + README row/guidance updated. The 0.75 constant is provisional until C.2 pins the boundary on 24t and Apple |
| C.2 | Pin the STY boundary on 24t (18/20/24/28p, success-zone rates); refine or falsify the ratio | ✅ | 2026-12-28 | **Ratio confirmed, monotone, both architectures.** l2 24t (loads 12–28 recorded; AB cells sustained model rates exactly — non-interference): 18p/0.75 holds (0.09% loss), 20p/0.83 holds (0.002%), 24p/1.00 collapses (54.2%), 28p/1.17 collapses (42.8%). Apple 15t (loads 10–11): 8/0.53, 11/0.73, 12/0.80 all hold (0%), 16/1.07 collapses (51.1%) — heterogeneous P+E does **not** collapse early. **0.75 validated and kept** (below the 0.80/0.83 hold band; load direction one-sided in its favor). Acceptance: same-window Auto/AB pairs on every diverging cell — Apple 8p×200 100.00%, l2 8p×200 100.00%, l2 16p×200 99.965%, hp5 16p×200 (Auto→AB) 99.997%; every Auto run logged the rule inputs and resolved per rule. (a) holds (worst 99.965% ≥ 99% floor); (b) vacuous (no cell with STY ≥ AB+1% rate). Recorded: STY reject storm (84% vs AB 7%) at structural overload — rate-neutral, CPU-wasteful, inherent to the rule. Artifacts `~/c2` (l2), `~/c2-apple` (dave-m5), `~/c2-accept` (all three, tree 5a29dac); tables in STRATEGY-TEST-ANALYSIS.md |
| D.1 | Paired v1/v2 benches: micro (drain ns/op, allocs/op) + macro (5 ms cadence cell, 2c + 8t) | ✅ | 2026-12-28 | hp5, tree 3af1a11 + bench files (loads 0.00 at gate, logged per step; artifacts `~/d1bench`). New paired harness: `drain_cycle_bench_test.go` (root) + `v2/drain_cycle_bench_test.go`, identical shape/pacing. Micro (1000-item produce+drain cycle, medians of 5, ns/op ÷ 1000): 2c — v1 38.58, `Ring[any]` 38.57 (−0.03%), `Ring[*packet]` 36.58 (**−5.2%**, ~2 ns/item); 8t — 38.55 / 38.57 (+0.06%) / 36.62 (**−5.0%**). `Ring[any]` = exact v1 parity; the typing win is real and class-invariant. Macro (1600 offered, medians of 3): 2c — 1594/1594/1595 Mb/s (+0.06%), 0 drops; 8t — 1598/1598/1598 (0.00%), ~0 drops. **Decline rule fires (< 0.5% both classes): typed drain does not move the ceiling** — 2 µs saved per 5 ms wake = 0.04% of cadence budget; the 2c↔8t residual (1594 vs 1598) is class scheduling, not drain cost. Methodology record: the first draft dropped on first rejection — 16 perpetual spinners starved the 2-core consumer (344 Mb/s, 78% drops); replicating `writeWithSleepBackoff` (10 attempts / 10 ms sleeps / 100 rounds) restores 1594 — the SleepBackoff valve is load-bearing on small classes. All 0 allocs/op on every path |
| E.1 | Conditional: bitmap prototype, 8p×64sh movers on 4t/6t/8t; decline below +2% | ⬜ | — | — |
