# Plan — Shard Harvest-Cap Cycle

Status: draft for review, 2026-12-26 · Source: the hp5 shard-scaling matrices
(STRATEGY-TEST-ANALYSIS.md, 2026-12-26 section) and the `~/mq5` evidence on
hp5; mechanism resolved and quantitatively fitted during planning (below).

## Background: the finding and the resolved mechanism

The 2-core shard-scaling suite found stay-on-shard strategies collapsing to
10–18% of expected at 64 shards while shard-movers hold ~790 Mb/s. The
analysis doc recorded two candidate mechanisms (per-shard fill pressure
vs. consumer scan cost) as an unverified hypothesis. The evidence already
on hp5 resolves it — **neither, exactly: it is a drain harvest cap**.

`ReadBatchInto` harvests per wake at most `liveShards × perShardDepth`
items (each shard drains until empty; the walk visits every shard once).
Stay-on-shard producers write only to their home shards — with 8
producers on a 64-shard, 1024-slot ring, `liveShards = 8` and
`perShardDepth = 1024/64 = 16`, so a wake can harvest at most
`8 × 16 = 128` items however often it tries. The ceiling:

    achieved ≈ wakeRate × min(maxItems, liveShards × perShardDepth) × 0.5 × itemBits

(the ~0.5 factor is the consumer's own insert duty cycle — pprof shows
`main.consumer` cum 55% with `btree.items.find` 33%, and the box is 98%
idle: `Total samples = 180ms` over 10.01s).

Quantitative fit, SleepBackoff cells (8 producers, 1024-slot ring,
5 ms wake → 200 wakes/s, 1450 B items):

| Shards | Depth | Cap/wake | measured `maxItems` | itemsP50 | predicted Mb/s | measured Mb/s |
|---|---|---|---|---|---|---|
| 8 | 128 | 1000¹ | 1000 | 315 | (offered-bound) | 798.7 |
| 16 | 64 | 512 | 497 | 230 | 533 | 588.4 |
| 32 | 32 | 256 | 196 | 97 | 294 | 294.15 |
| 64 | 16 | 128 | 128 | 64 | 148.5 | 147.96 |

¹ capped by the consumer's `maxItems=1000`.

Shard-movers (NextShard/Hybrid/RandomShard) spread retries across all
shards, so `liveShards = numShards`, the cap reaches `maxItems`, and the
ceiling is the familiar 2320 Mb/s — at the cost of astronomic full-reject
retry counts (S008: 187M rejections in 10 s) burned on otherwise-idle
CPU. Their measured cells: `maxItems=1000`, `itemsP50=543–851`.

The signature is distinct from every existing classifier rule:
`casFail = 0` (not writer-contention), `idleWakes` low and batches small
(not consumer-drain-bound, which has full batches), and `ringLen ≈ 0` at
every stats tick — the live shards total 128 slots, so the ring *cannot*
accumulate. `fullRejected` is transient per-shard fullness (59–77k in
10 s).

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

- **B.1 Consumer drain-until-quota loop** (the general fix). The consumer
  wake re-walks `ReadBatchInto` until it reaches `maxItems` or sees two
  consecutive empty walks, bounded so idle cells don't spin. With depth 16
  and producers refilling during the wake, the loop harvests full
  batches — the ceiling returns to `maxItems × wakeRate` for any ring
  size. Drain-histogram semantics: one entry per *wake* (aggregate of the
  loop) to preserve the D2.x freeze.
- **B.2 Auto-size depth floor** (the sizing fix). `cmd/ring`'s ring
  auto-size currently sizes *total* capacity by arrivals-per-wake,
  independent of shard count; divide that across shards and depth
  collapses. New rule: `perShardDepth ≥ multiplier × arrivalsPerWake /
  min(producers, numShards)`, so total scales with shard count when
  shards > producers (64-shard cell: depth ≥ 86 → total 8192).
- **B.3 (optional, decide in review) Full-reject shard rotation** for
  stay-on-shard strategies: after k consecutive full-rejects (k ~ 32),
  move to the next shard, return home when it succeeds. Library change
  (root + v2), so it re-opens §8 rows 1–3 measurement; keep opt-in as a
  strategy variant rather than changing SleepBackoff semantics.
- **B.4 Guidance.** README: `RingShards` should not exceed
  `~2 × GOMAXPROCS` unless a shard-moving strategy is used; reference
  the matrices.

Acceptance: hp5 shard-set re-run — SleepBackoff/AdaptiveBackoff ≥ 90% of
expected at 32/64 shards (from 18%); NextShard/Hybrid/RandomShard within
±2% of the recorded cells; consumer-scaling suites within ±2% (ceilings
unchanged); contention suite unchanged. If B.3 is taken: §8 rows 1–3
re-measured (root + v2), same protocol. 24-core (l) shard-set re-run for
no-regression on wide machines.

## Phase C — Classifier + report (small)

- **C.1 New verdict: `shard-harvest-cap`** (advisory, pure, tested):
  degraded + `itemsP99 < 0.5 × maxItems` + `idleWakes` low + tail
  `ringLen` low + `fullRejected > 0`. Design §7.2 rule table + ordering
  (before `spinner-starved`? — it shares the low-ringLen shape with
  nothing else, so order is cheap to pin by tests).
- **C.2 Compound verdict** for the extreme-oversubscription overlap
  recorded in §7.2's rule-order note (spinner-starved ∧ consumer-drain) —
  only if more machines contribute runs that show it recurring.

## Phase D — Machine-class gap (blocked on hardware)

The matrices cover 24-core (l) and 2-core (hp5). The 4–16-core middle —
where most deployments live — needs a machine or a dedicated idle window;
re-run all three suites, append dated sections. No code.

## Non-goals

- Library API changes beyond an optional B.3 variant.
- Making stay-on-shard strategies shard-movers by default.
- Any CI timing gates (unchanged policy).

## Evidence pointers

hp5 `~/mq5/d55-shard-out/` (per-cell logs, auto-profiles in
`profiles/20261226-114714/`); the matrices and fit table in
STRATEGY-TEST-ANALYSIS.md; `~/mq5/final.log` for the queue record.
