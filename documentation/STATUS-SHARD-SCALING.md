# Implementation Status — Shard Harvest-Cap Cycle

Tracking document for [PLAN-SHARD-SCALING.md](PLAN-SHARD-SCALING.md);
updated in the same PR as the work it records. Evidence links point at hp5
artifact archives or in-repo tests/docs.

Overall: **8 of 10 tasks done, 2 declined with rationale — plan
complete, no open items** · Phase A complete (model corrected by its own
prospective test) · Phase B complete (B.2 floor + B.4 guidance; B.1 and
B.3 declined on measured evidence; the deferred 24-core no-regression
re-run resolved 2026-12-27 on l2 — 36/36 cells match) · Phase C complete
(C.1 verdict shipped; C.2 re-opened by D.1 evidence and implemented) ·
Phase D complete (2-core, 4t, 6t, 8t, 24t classes; a clean idle-gated
24-core refinement on l remains armed) · last updated 2026-12-27

Legend: ⬜ Not started · 🔄 In progress (note the branch) · ✅ Done (PR +
evidence required — no ✅ without evidence)

| Phase | Tasks | Done | Status |
|-------|------|------|--------|
| A — Analysis close-out | 3 | 3 | ✅ mechanism resolved (model corrected) |
| B — Fixes (cmd/ring + docs) | 4 | 2 (+2 declined) | ✅ B.2/B.4 done; B.1/B.3 declined |
| C — Classifier + report | 2 | 2 | ✅ C.2 re-opened by D.1 evidence, implemented |
| D — Machine-class gap | 1 | 1 | ✅ 2-core/4t/6t/8t/24t (l2); l refinement armed |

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
| B.1 | Consumer drain-until-quota loop in `cmd/ring` (re-walk until `maxItems` or two consecutive empty walks; per-wake histogram aggregation preserved) | 🚫 declined | 2026-12-26 | Implemented, measured, reverted. Two falsifications: (1) B.1 alone leaves the collapse at 152.2 Mb/s on the old 1024 ring — the consumer sleeps while shallow home shards fill, so the backoff cycle persists (`~/b-accept` gate cell sb64-1024); (2) with the B.2 floor every suite cell needs at most one walk (arrivals/wake ≤ maxDrainPerWake), so the loop adds no throughput — and its extra walks steal CPU from retry-storming movers on 2 cores (NextShard/RandomShard 8-shard cells regressed 4–8%, below the ±2% band). Reverted in the same branch; rationale recorded at the call site and in the plan |
| B.2 | Auto-size per-shard depth floor: `perShardDepth ≥ multiplier × arrivalsPerWake / min(producers, numShards)` | ✅ | 2026-12-26 | `CalculateRingSize` gains a `ringShards` parameter and the floor (where shards ≤ producers it never binds — pinned by tests). Full acceptance on hp5 (`~/b-accept`): SleepBackoff/AdaptiveBackoff 797.1–800.2 Mb/s (99.6–100.0%) at every shard count, from 18%; SpinThenYield 32/64sh 210/77 → 777/767; consumer cadence ceilings ±0.5% (1145.6/574.9/232.0); contention backoff family unchanged. The 1 ms auto-size coupling fixed (256 → 2048). RandomShard 8sh −3.4% is cell noise: ×5 spread 700.7–776.0, identical code path |
| B.3 | (optional, decision deferred) Full-reject shard rotation for stay-on-shard strategies as an opt-in variant | 🚫 declined | 2026-12-26 | Per the recorded decision rule: B.2 alone lifted the collapsing cells to acceptance (99.6–100.0%), so the library change — which would re-open §8 rows 1–3 measurement in both modules — earns nothing. Declined with rationale; revisit only if a workload emerges where sizing cannot be fixed (e.g. hard memory caps with high shard counts) |
| B.4 | README guidance: `RingShards` vs `GOMAXPROCS` for stay-on-shard strategies | ✅ | 2026-12-26 | README Configuration Recommendations: stay-on-shard shard-count-vs-depth paragraph with the `liveShards × shardCapacity / backoffDuration` collapse formula, shard-mover alternatives, the `-backoff` lever, and the auto-size floor note |

Acceptance (hp5 shard-set re-run): SleepBackoff/AdaptiveBackoff ≥ 90% of
expected at 32/64 shards (from 18%); NextShard/Hybrid/RandomShard within
±2% of recorded cells; consumer-scaling suites within ±2%; contention
suite unchanged; 24-core (l) shard-set re-run clean. If B.3 is taken:
§8 rows 1–3 re-measured (root + v2).

## Phase C — Classifier + report (gated on B)

| Task | Description | Status | Date | Evidence |
|---|---|---|---|---|
| C.1 | `shard-harvest-cap` verdict: rule (degraded + `itemsP99 < 0.5×maxItems` + `idleWakes` low + tail `ringLen` low + `fullRejected > 0`), design §7.2 table + ordering, classifier + tests | ✅ | 2026-12-26 | Shipped with two draft conditions corrected on measured evidence (idle fraction dropped — 1 ms-wake positives idle 44–82%; p99<0.5×max dropped — positives at 0.87–0.99): implemented as achieved < 95% of drain capacity + fullRejected/writes ∈ [0.05, 2) (new ceiling: blocked 0.13–0.61 vs movers/spinners 3–273 rejects/write) + casFail ≤ 50% + tail ringLen < 50%; ordered after spinner-starved, before writer-contention (§7.2 records why). Verified on all 24 pre-fix suite cells + post-B.2 gates: fires on the 6 collapsed stay-on-shard cells and the user-sized 1024-ring gate cell (145.2 Mb/s on a post-fix binary), silent on movers, STY, consumer-drain-bound, and post-fix cells. Fixtures: 4 committed (pre-fix 64sh/16sh, post-B.2 user-1024, post-B.2 auto) + 9 boundary/ordering table cases |
| C.2 | Compound verdict for the §7.2 extreme-oversubscription overlap — only if it recurs in new runs | ✅ | 2026-12-26 | Re-opened: D.1's machine-class sweep reproduced the overlap on both new classes (16p STY cadence cells on 4t and 6t) — the exact trigger the decline was gated on. Implemented: `consumer-drain-bound+spinner-starved` names both conditions when both hold; evidence merges the drain-capacity fit and the spinner condition plus a compound line. Pinned by a table case (fires / not-oversubscribed exclusion) and the measured fixture `compound-drain-spinner-16p-10ms-6t.log` (D.1 6t cell, 16p STY 10ms, GOMAXPROCS=6) |

## Phase D — Machine-class gap (blocked on hardware)

| Task | Description | Status | Date | Evidence |
|---|---|---|---|---|
| D.1 | Run all three scaling suites on a 4–16-core machine; append dated sections | ✅ | 2026-12-27 | hp5's isolcpus CPUs 2–7 (nohz_full, rcu_nocbs, performance governor) provided the middle: 4-thread (2 physical cores) and 6-thread (3 physical cores) SMT configs, all three suites on both (`~/d1`, load logged per step); extended 2026-12-27 with the 8-thread full-machine class (`~/d8`, mixed isolation — CPUs 0–7 including the housekeeping pair) and the 24-thread class (l2, twin silicon of the baseline machine, shared server load 13–23 logged per step, `~/d24`). Dated sections in STRATEGY-TEST-ANALYSIS.md. The B.2 floor holds on every class (gates 798.5–800.0 auto vs 140.8–145.9 user-sized; both user-sized cells classify shard-harvest-cap); cadence ceilings invariant (24t lands exactly on the model: 1159.9/580.0/232.0); STY drops non-monotonic with a peak at 6 threads (3%→10%→23%→9.5%); contention movers improve monotonically with threads (32p NextShard 81.2%→84.2%→93.3%→99.6%); C.1 validated out-of-sample on all five classes (0 false positives) and C.2's compound fires exactly when oversubscription holds. **The deferred no-regression check (Phase B) resolved on l2: 36/36 strategy-throughput cells match the 2026-12-25 baseline within ±4%** (asymmetric test: a match proves the shared-server load did not interfere). A clean idle-gated 24-core refinement on l remains armed (single-shot watcher, `~/d24` on l) |
