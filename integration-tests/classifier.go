package integration_tests

// Bottleneck classification (design §7.2, plan D4.1/D4.2/D4.4).
//
// Classify is advisory only: it never affects pass/fail. Every rule names
// the evidence that produced it; confidence is a fixed tag (1.0 = the
// verified signatures from the strategy-matrix re-run, 0.5 = hypotheses
// this instrumentation exists to confirm or kill), not a computed
// probability — there is no honest model behind one, and a fabricated
// number would be worse than a tag.

import (
	"fmt"
	"runtime"
	"sort"
)

// Classification names. Constants so callers (tests, reports) agree on
// spelling; the report renders these verbatim.
const (
	ClassConsumerDrainBound = "consumer-drain-bound"
	ClassSpinnerStarved     = "spinner-starved"
	ClassWriterContention   = "writer-contention"
	ClassShardImbalance     = "shard-imbalance"
	ClassUndetermined       = "undetermined"
)

// StrategySpinThenYield is the strategy the spinner rule keys on (goconst:
// one literal, one place).
const StrategySpinThenYield = "SpinThenYield"

// Confidence tags (fixed per rule, see the file comment).
const (
	ConfidenceHigh = 1.0 // verified signature
	ConfidenceLow  = 0.5 // hypothesis
)

// Classification is the result of Classify.
type Classification struct {
	Name       string
	Confidence float64
	Evidence   []string
}

// Classifier thresholds. Every value is a documented choice, not a
// measured constant: the rules' shapes are what the strategy-matrix
// re-run verified.
const (
	// A case is degraded when achieved < 90% of expected (the same line
	// the auto-profile trigger uses, design §7.4); classification only
	// names pathologies of degraded cases.
	degradedAchievedFraction = 0.90

	// consumer-drain-bound: achieved within ±5% of the case's own drain
	// capacity (itemsP99 per wake × wake rate × packet bits).
	drainTolerance = 0.05

	// idleWakes ≈ 0 means fewer than 1% of wakes returned nothing.
	idleWakeFraction = 0.01

	// ringLen "high in tail stats": the last [stats] line shows the ring
	// at least half full.
	ringHighFraction = 0.50

	// writer-contention: casFail above 50% of writes, fullRejected below
	// 5% of writes, and the ring near empty (< 5% of capacity) in the
	// tail stats — capacity exists but shards are losing races.
	casFailFraction    = 0.50
	fullRejectFraction = 0.05
	ringEmptyFraction  = 0.05

	// spinner-starved: the verified 32p signature — SpinThenYield with
	// more spinning producers than schedulable threads. NOTE: the design
	// doc originally said "producers ≥ 2·GOMAXPROCS", but the verified
	// cells are 16 producers holding rate and 32 collapsing on 24 procs
	// (1.33× oversubscription) — strict oversubscription is the condition
	// the data supports; the design's §7.2 row is corrected to match (see
	// STATUS decision log).
	spinnerOversubscription = 1.0

	// shard-imbalance: a shard losing CAS races > 5× more than the median
	// shard.
	shardImbalanceRatio = 5.0
)

// Classify returns the most specific supported diagnosis for a completed
// case, with the evidence that produced it. It never affects pass/fail.
func Classify(tc TestCase, m *ParsedMetrics) Classification {
	// Degradation precondition: classification names pathologies, and a
	// healthy case has none to name.
	if !isDegradedCase(tc, m) {
		return Classification{
			Name:       ClassUndetermined,
			Confidence: 0,
			Evidence: []string{
				fmt.Sprintf("achieved %.1f Mb/s ≥ %.0f%% of expected %.1f Mb/s — not degraded",
					m.AverageRate, 100*degradedAchievedFraction, tc.ExpectedTotalRate()),
			},
		}
	}

	if c, ok := classifyConsumerDrainBound(tc, m); ok {
		return c
	}
	if c, ok := classifySpinnerStarved(tc, m); ok {
		return c
	}
	if c, ok := classifyWriterContention(tc, m); ok {
		return c
	}
	if c, ok := classifyShardImbalance(tc, m); ok {
		return c
	}

	ev := []string{
		fmt.Sprintf("achieved %.1f Mb/s < %.0f%% of expected %.1f Mb/s (degraded)",
			m.AverageRate, 100*degradedAchievedFraction, tc.ExpectedTotalRate()),
	}
	if m.Diagnostics == nil {
		ev = append(ev, "log carries no diagnostics (pre-Phase-2 binary or -diag=false) — drain/latency/shard rules cannot evaluate")
	}
	return Classification{Name: ClassUndetermined, Confidence: 0, Evidence: ev}
}

// isDegradedCase mirrors the auto-profile trigger: achieved < 90% of
// expected (validation failure also counts; the caller treats a nil
// validation as degraded).
func isDegradedCase(tc TestCase, m *ParsedMetrics) bool {
	expected := tc.ExpectedTotalRate()
	if expected <= 0 || m == nil || m.AverageRate <= 0 {
		return false
	}
	return m.AverageRate < degradedAchievedFraction*expected
}

// classifyConsumerDrainBound implements the verified §1 signature: the
// consumer's own drain capacity — itemsP99 per wake × wake rate × packet
// bytes — explains the achieved rate, the consumer is never idle, and the
// ring is backed up in the tail stats.
func classifyConsumerDrainBound(tc TestCase, m *ParsedMetrics) (Classification, bool) {
	d := m.Diagnostics
	if d == nil || d.Wakes == 0 || len(m.IntervalStats) == 0 {
		return Classification{}, false
	}
	durationSec := tc.Duration.Seconds()
	if durationSec <= 0 {
		return Classification{}, false
	}

	wakeRate := float64(d.Wakes) / durationSec
	drainCapacityMb := wakeRate * float64(d.ItemsP99) * float64(tc.PacketSize) * 8 / 1e6
	ratio := m.AverageRate / drainCapacityMb
	if ratio < 1-drainTolerance || ratio > 1+drainTolerance {
		return Classification{}, false
	}

	idleRatio := float64(d.IdleWakes) / float64(d.Wakes)
	if idleRatio >= idleWakeFraction {
		return Classification{}, false
	}

	tail := m.IntervalStats[len(m.IntervalStats)-1]
	if tail.RingCap <= 0 || float64(tail.RingLen) < ringHighFraction*float64(tail.RingCap) {
		return Classification{}, false
	}

	return Classification{
		Name:       ClassConsumerDrainBound,
		Confidence: ConfidenceHigh,
		Evidence: []string{
			fmt.Sprintf("achieved %.1f Mb/s ≈ drain capacity %.1f Mb/s (±%.0f%%): itemsP99=%d × %.1f wakes/s × %dB",
				m.AverageRate, drainCapacityMb, 100*drainTolerance, d.ItemsP99, wakeRate, tc.PacketSize),
			fmt.Sprintf("idleWakes %d/%d < %.0f%%", d.IdleWakes, d.Wakes, 100*idleWakeFraction),
			fmt.Sprintf("ringLen %d/%d ≥ %.0f%% in tail stats", tail.RingLen, tail.RingCap, 100*ringHighFraction),
		},
	}, true
}

// classifySpinnerStarved implements the verified 32p signature: the
// spinners burn the threads the consumer needs. Needs no diagnostics — it
// fires from the configuration alone, which is why pre-Phase-2 logs still
// classify. Fires when spinning producers strictly outnumber schedulable
// threads (see the spinnerOversubscription constant for the data).
func classifySpinnerStarved(tc TestCase, _ *ParsedMetrics) (Classification, bool) {
	if tc.Strategy != StrategySpinThenYield {
		return Classification{}, false
	}
	gmp := tc.GOMAXPROCS
	if gmp <= 0 {
		gmp = runtime.NumCPU()
	}
	if float64(tc.Producers) <= spinnerOversubscription*float64(gmp) {
		return Classification{}, false
	}
	return Classification{
		Name:       ClassSpinnerStarved,
		Confidence: ConfidenceHigh,
		Evidence: []string{
			fmt.Sprintf("strategy=SpinThenYield with %d producers > GOMAXPROCS(%d)",
				tc.Producers, gmp),
			"spinners starve the consumer's threads (verified 32p matrix signature)",
		},
	}, true
}

// classifyWriterContention implements the §7.2 hypothesis: CAS failures on
// most writes with almost no capacity rejections and an empty ring —
// capacity exists but shards are losing races.
func classifyWriterContention(_ TestCase, m *ParsedMetrics) (Classification, bool) {
	d := m.Diagnostics
	if d == nil || d.Writes == 0 || len(m.IntervalStats) == 0 {
		return Classification{}, false
	}
	if float64(d.CasFail) <= casFailFraction*float64(d.Writes) {
		return Classification{}, false
	}
	if float64(d.FullRejected) >= fullRejectFraction*float64(d.Writes) {
		return Classification{}, false
	}
	tail := m.IntervalStats[len(m.IntervalStats)-1]
	if tail.RingCap > 0 && float64(tail.RingLen) >= ringEmptyFraction*float64(tail.RingCap) {
		return Classification{}, false
	}
	return Classification{
		Name:       ClassWriterContention,
		Confidence: ConfidenceLow,
		Evidence: []string{
			fmt.Sprintf("casFail %d / writes %d > %.0f%%", d.CasFail, d.Writes, 100*casFailFraction),
			fmt.Sprintf("fullRejected %d / writes %d < %.0f%%", d.FullRejected, d.Writes, 100*fullRejectFraction),
			fmt.Sprintf("ringLen %d/%d ≈ 0 in tail stats — capacity exists", tail.RingLen, tail.RingCap),
			"hypothesis (low confidence): this instrumentation exists to confirm or kill it",
		},
	}, true
}

// classifyShardImbalance implements the §7.2 per-shard rule: one shard
// losing CAS races far more than the median shard. Requires the Phase 4
// Shards line; pre-Phase-4 logs simply do not evaluate.
func classifyShardImbalance(_ TestCase, m *ParsedMetrics) (Classification, bool) {
	d := m.Diagnostics
	if d == nil || len(d.ShardCasFail) == 0 {
		return Classification{}, false
	}
	sorted := append([]uint64(nil), d.ShardCasFail...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	maxCasFail := sorted[len(sorted)-1]
	medianCasFail := sorted[len(sorted)/2]

	// median == 0 with max > 0 is the degenerate spread (hot shard among
	// cold ones); it fires like any ratio above the threshold.
	if maxCasFail == 0 || (medianCasFail > 0 && float64(maxCasFail) <= shardImbalanceRatio*float64(medianCasFail)) {
		return Classification{}, false
	}

	return Classification{
		Name:       ClassShardImbalance,
		Confidence: ConfidenceLow,
		Evidence: []string{
			fmt.Sprintf("max-shard casFail %d > %.0f× median %d (per-shard: %v)",
				maxCasFail, shardImbalanceRatio, medianCasFail, d.ShardCasFail),
			"hypothesis (low confidence): per-shard spread is why ShardMetrics exists",
		},
	}, true
}

// confidenceLabel renders a confidence tag for report text.
func confidenceLabel(c float64) string {
	switch c {
	case ConfidenceHigh:
		return "high"
	case ConfidenceLow:
		return "low"
	default:
		return "none"
	}
}
