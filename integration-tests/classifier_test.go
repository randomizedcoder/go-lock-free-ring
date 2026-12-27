package integration_tests

import (
	"strings"
	"testing"
	"time"
)

// classifyCase is the table-driven shape for TestClassify: a synthetic
// TestCase + ParsedMetrics pair, the expected classification, and whether
// the expected evidence substring must appear.
type classifyCase struct {
	name       string
	tc         TestCase
	m          *ParsedMetrics
	want       string
	confidence float64
	evidence   string // must appear in some evidence line
}

// diagMetrics builds a ParsedMetrics skeleton with diagnostics attached.
func diagMetrics(avgRate float64, d *Diagnostics, tailRingLen, tailRingCap int) *ParsedMetrics {
	return &ParsedMetrics{
		AverageRate: avgRate,
		IntervalStats: []IntervalStat{
			{Rate: avgRate, RingLen: tailRingLen, RingCap: tailRingCap},
		},
		Diagnostics: d,
	}
}

// drainCase builds the consumer-drain-bound shape: a consumer whose drain
// capacity (itemsP99 × wake rate × bytes) exactly explains the achieved
// rate, never idle, ring backed up.
func drainCase(achieved float64) *ParsedMetrics {
	// 200 wakes/s (2000 wakes / 10s), 1000 items per wake (P99), 1450 B
	// packets: capacity = 200×1000×1450×8/1e6 = 2320 Mb/s — the verified
	// ceiling.
	return diagMetrics(achieved, &Diagnostics{
		Wakes: 2000, IdleWakes: 0, ItemsP50: 1000, ItemsP99: 1000, MaxItems: 1000,
	}, 3000, 4096)
}

// testStrategyNextShard is the drain-signature strategy used across the
// classifier tests.
const testStrategyNextShard = "NextShard"

// runDur is the table cases’ test duration.
var runDur = 10 * time.Second

// classifyCases is the file-level table for TestClassifyTableDriven (the
// inline literal pushed the function over the funlen budget).
var classifyCases = []classifyCase{
	{
		name: "consumer-drain-bound fires on the verified signature",
		tc:   TestCase{Strategy: testStrategyNextShard, Producers: 16, Rate: 200, PacketSize: 1450, Duration: runDur},
		// expected 3200 Mb/s, achieved 2320 = 72.5% < 90% → degraded;
		// capacity 2320 → ratio 1.0.
		m:          drainCase(2320),
		want:       ClassConsumerDrainBound,
		confidence: ConfidenceHigh,
		evidence:   "drain capacity",
	},
	{
		name: "compound fires when the spinner condition holds too",
		tc:   TestCase{Strategy: StrategySpinThenYield, Producers: 16, Rate: 200, PacketSize: 1450, Duration: runDur, GOMAXPROCS: 4},
		// The same drain-bound shape with 16 spinners on 4 procs: both
		// conditions hold (§7.2 rule-order note; D.1 measured the overlap
		// on every hp5 machine class) — the verdict names both.
		m:          drainCase(2320),
		want:       ClassDrainSpinnerCompound,
		confidence: ConfidenceHigh,
		evidence:   "compound",
	},
	{
		name: "consumer-drain-bound requires degraded case",
		tc:   TestCase{Strategy: testStrategyNextShard, Producers: 4, Rate: 10, PacketSize: 1450, Duration: runDur},
		// expected 40, achieved 40 = 100% ≥ 90% → not degraded.
		m:    drainCase(40),
		want: ClassUndetermined,
	},
	{
		name: "consumer-drain-bound rejects rate above drain capacity",
		tc:   TestCase{Strategy: testStrategyNextShard, Producers: 16, Rate: 200, PacketSize: 1450, Duration: runDur},
		// achieved 3200 ≠ capacity 2320 (+38%) — producers, not the
		// consumer, would be the constraint.
		m:    drainCase(3200),
		want: ClassUndetermined,
	},
	{
		name: "consumer-drain-bound rejects idle consumer",
		tc:   TestCase{Strategy: testStrategyNextShard, Producers: 16, Rate: 200, PacketSize: 1450, Duration: runDur},
		m: diagMetrics(2280, &Diagnostics{
			Wakes: 2000, IdleWakes: 100, ItemsP50: 1000, ItemsP99: 1000, MaxItems: 1000,
		}, 3000, 4096),
		want: ClassUndetermined,
	},
	{
		name: "consumer-drain-bound rejects empty ring tail",
		tc:   TestCase{Strategy: testStrategyNextShard, Producers: 16, Rate: 200, PacketSize: 1450, Duration: runDur},
		m: diagMetrics(2300, &Diagnostics{
			Wakes: 2000, IdleWakes: 0, ItemsP50: 1000, ItemsP99: 1000, MaxItems: 1000,
		}, 0, 4096),
		want: ClassUndetermined,
	},
	{
		name: "spinner-starved fires from configuration alone",
		tc:   TestCase{Strategy: StrategySpinThenYield, Producers: 32, Rate: 100, PacketSize: 1450, Duration: runDur, GOMAXPROCS: 8},
		// 32 producers ≥ 2·8; no diagnostics needed (pre-P2 log shape).
		m:          &ParsedMetrics{AverageRate: 707, IntervalStats: []IntervalStat{{Rate: 707}}},
		want:       ClassSpinnerStarved,
		confidence: ConfidenceHigh,
		evidence:   "32 producers",
	},
	{
		name: "spinner-starved requires oversubscription",
		tc:   TestCase{Strategy: StrategySpinThenYield, Producers: 16, Rate: 200, PacketSize: 1450, Duration: runDur, GOMAXPROCS: 16},
		// 16 spinners ≤ 16 procs — not the verified signature; the drain
		// rule takes over instead.
		m:          drainCase(2320),
		want:       ClassConsumerDrainBound,
		confidence: ConfidenceHigh,
	},
	{
		name:       "spinner rule needs the SpinThenYield strategy",
		tc:         TestCase{Strategy: testStrategy, Producers: 32, Rate: 100, PacketSize: 1450, Duration: runDur, GOMAXPROCS: 8},
		m:          drainCase(2320),
		want:       ClassConsumerDrainBound,
		confidence: ConfidenceHigh,
	},
	{
		name: "writer-contention fires on the hypothesis shape",
		tc:   TestCase{Strategy: testStrategy, Producers: 16, Rate: 200, PacketSize: 1450, Duration: runDur},
		m: diagMetrics(1500, &Diagnostics{
			Writes: 100000, CasFail: 60000, FullRejected: 100,
		}, 10, 4096),
		want:       ClassWriterContention,
		confidence: ConfidenceLow,
		evidence:   "capacity exists",
	},
	{
		name: "writer-contention rejects full-ring alternative",
		tc:   TestCase{Strategy: testStrategy, Producers: 16, Rate: 200, PacketSize: 1450, Duration: runDur},
		m: diagMetrics(1500, &Diagnostics{
			Writes: 100000, CasFail: 60000, FullRejected: 100,
		}, 4000, 4096),
		// ring not ≈ 0: capacity does NOT exist → the casFail story
		// does not hold.
		want: ClassUndetermined,
	},
	{
		name: "writer-contention rejects when fullRejected dominates",
		tc:   TestCase{Strategy: testStrategy, Producers: 16, Rate: 200, PacketSize: 1450, Duration: runDur},
		m: diagMetrics(1500, &Diagnostics{
			Writes: 100000, CasFail: 60000, FullRejected: 20000,
		}, 10, 4096),
		// > 5% rejected: the ring is full, not race-lost.
		want: ClassUndetermined,
	},
	{
		name: "shard-imbalance fires on per-shard spread",
		tc:   TestCase{Strategy: testStrategy, Producers: 16, Rate: 200, PacketSize: 1450, Duration: runDur},
		m: diagMetrics(1500, &Diagnostics{
			Writes: 100000, CasFail: 70000, FullRejected: 100,
			ShardCasFail:       []uint64{60000, 50, 60, 55},
			ShardSlotContended: []uint64{10, 0, 0, 0},
		}, 10, 4096),
		// NOTE: writer-contention would also match (casFail 70% > 50%,
		// fullRejected 0.1% < 5%, ring ≈ 0) — rule order puts
		// writer-contention first.
		want:       ClassWriterContention,
		confidence: ConfidenceLow,
	},
	{
		name: "shard-imbalance fires when writer-contention does not",
		tc:   TestCase{Strategy: testStrategy, Producers: 16, Rate: 200, PacketSize: 1450, Duration: runDur},
		m: diagMetrics(1500, &Diagnostics{
			Writes: 100000, CasFail: 100, FullRejected: 100,
			ShardCasFail: []uint64{60000, 50, 60, 55},
		}, 10, 4096),
		want:       ClassShardImbalance,
		confidence: ConfidenceLow,
		evidence:   "per-shard",
	},
	{
		name: "balanced shards do not classify",
		tc:   TestCase{Strategy: testStrategy, Producers: 16, Rate: 200, PacketSize: 1450, Duration: runDur},
		m: diagMetrics(1500, &Diagnostics{
			Writes: 100000, CasFail: 100, FullRejected: 100,
			ShardCasFail: []uint64{100, 101, 99, 100},
		}, 10, 4096),
		want: ClassUndetermined,
	},
	{
		name:     "degraded without diagnostics is undetermined with reason",
		tc:       TestCase{Strategy: testStrategy, Producers: 16, Rate: 200, PacketSize: 1450, Duration: runDur},
		m:        &ParsedMetrics{AverageRate: 1500, IntervalStats: []IntervalStat{{Rate: 1500}}},
		want:     ClassUndetermined,
		evidence: "no diagnostics",
	},
	{
		name: "shard-harvest-cap fires on the verified 64-shard signature",
		tc:   TestCase{Strategy: testStrategy, Producers: 8, Rate: 100, PacketSize: 1450, Duration: runDur},
		// The pre-fix S004 cell: 8 producers × 100 Mb/s on 64 shards, ring
		// 1024 (depth 16, 8 live shards → 128/wake). Achieved 146 of 800;
		// drain capacity 199.9 × 115 × 1450B×8 ≈ 267 Mb/s → ratio 0.55 —
		// the consumer is not the constraint. Rejects 68851/113444 = 61%.
		m: diagMetrics(146, &Diagnostics{
			Wakes: 1999, IdleWakes: 34, ItemsP50: 64, ItemsP99: 115, MaxItems: 128,
			Writes: 113444, CasFail: 0, FullRejected: 68851,
		}, 32, 1024),
		want:       ClassShardHarvestCap,
		confidence: ConfidenceHigh,
		evidence:   "consumer is not the constraint",
	},
	{
		name: "shard-harvest-cap rejects a consumer at its drain capacity",
		tc:   TestCase{Strategy: testStrategy, Producers: 8, Rate: 100, PacketSize: 1450, Duration: runDur},
		// Achieved 260 ≈ capacity 267 (ratio 0.97 ≥ 0.95): the consumer
		// IS the constraint — with an empty tail and rejects present the
		// case is ambiguous, so undetermined, not guessed.
		m: diagMetrics(260, &Diagnostics{
			Wakes: 1999, IdleWakes: 0, ItemsP50: 64, ItemsP99: 115, MaxItems: 128,
			Writes: 113444, CasFail: 0, FullRejected: 68851,
		}, 32, 1024),
		want: ClassUndetermined,
	},
	{
		name: "shard-harvest-cap rejects absent full rejections",
		tc:   TestCase{Strategy: testStrategy, Producers: 8, Rate: 100, PacketSize: 1450, Duration: runDur},
		m: diagMetrics(146, &Diagnostics{
			Wakes: 1999, IdleWakes: 34, ItemsP50: 64, ItemsP99: 115, MaxItems: 128,
			Writes: 113444, CasFail: 0, FullRejected: 100,
		}, 32, 1024),
		want: ClassUndetermined,
	},
	{
		name: "shard-harvest-cap rejects a retry storm",
		tc:   TestCase{Strategy: testStrategy, Producers: 8, Rate: 100, PacketSize: 1450, Duration: runDur},
		// Rejects ≥ 2× writes: a mover or spinner retry storm, not
		// blocked-and-sleeping producers (measured movers 3–273×).
		m: diagMetrics(146, &Diagnostics{
			Wakes: 1999, IdleWakes: 34, ItemsP50: 64, ItemsP99: 115, MaxItems: 128,
			Writes: 113444, CasFail: 0, FullRejected: 300000,
		}, 32, 1024),
		want: ClassUndetermined,
	},
	{
		name: "shard-harvest-cap rejects casFail-dominated cells",
		tc:   TestCase{Strategy: testStrategy, Producers: 8, Rate: 100, PacketSize: 1450, Duration: runDur},
		// Both channels high: mixed — neither the reject-channel nor the
		// casFail-channel verdict fires (writer-contention needs casFail
		// > 50% AND rejects < 5%).
		m: diagMetrics(146, &Diagnostics{
			Wakes: 1999, IdleWakes: 34, ItemsP50: 64, ItemsP99: 115, MaxItems: 128,
			Writes: 113444, CasFail: 70000, FullRejected: 68851,
		}, 32, 1024),
		want: ClassUndetermined,
	},
	{
		name: "shard-harvest-cap rejects a full ring tail",
		tc:   TestCase{Strategy: testStrategy, Producers: 8, Rate: 100, PacketSize: 1450, Duration: runDur},
		m: diagMetrics(146, &Diagnostics{
			Wakes: 1999, IdleWakes: 34, ItemsP50: 64, ItemsP99: 115, MaxItems: 128,
			Writes: 113444, CasFail: 0, FullRejected: 68851,
		}, 600, 1024),
		want: ClassUndetermined,
	},
	{
		name: "spinner precedes shard-harvest-cap for SpinThenYield",
		tc:   TestCase{Strategy: StrategySpinThenYield, Producers: 8, Rate: 100, PacketSize: 1450, Duration: runDur, GOMAXPROCS: 2},
		// An STY cell whose reject ratio lands inside the harvest-cap
		// band still classifies spinner-starved: the config-only rule is
		// ordered first, and the spin-polluted reject counts cannot be
		// trusted for the harvest signature (measured STY 3–137×).
		m: diagMetrics(146, &Diagnostics{
			Wakes: 1999, IdleWakes: 0, ItemsP50: 64, ItemsP99: 115, MaxItems: 128,
			Writes: 113444, CasFail: 0, FullRejected: 113444,
		}, 32, 1024),
		want:       ClassSpinnerStarved,
		confidence: ConfidenceHigh,
		evidence:   "8 producers",
	},
	{
		name: "shard-harvest-cap fires for non-oversubscribed SpinThenYield",
		tc:   TestCase{Strategy: StrategySpinThenYield, Producers: 2, Rate: 400, PacketSize: 1450, Duration: runDur, GOMAXPROCS: 8},
		// STY with producers ≤ GOMAXPROCS: no spinner verdict, and the
		// strategy is stay-on-shard, so the harvest-cap signature stands.
		m: diagMetrics(146, &Diagnostics{
			Wakes: 1999, IdleWakes: 34, ItemsP50: 64, ItemsP99: 115, MaxItems: 128,
			Writes: 113444, CasFail: 0, FullRejected: 68851,
		}, 32, 1024),
		want:       ClassShardHarvestCap,
		confidence: ConfidenceHigh,
	},
}

func TestClassifyTableDriven(t *testing.T) {
	for _, c := range classifyCases {
		t.Run(c.name, func(t *testing.T) {
			got := Classify(c.tc, c.m)
			if got.Name != c.want {
				t.Fatalf("Classify = %q, want %q (evidence: %v)", got.Name, c.want, got.Evidence)
			}
			if got.Confidence != c.confidence {
				t.Errorf("confidence = %v, want %v", got.Confidence, c.confidence)
			}
			if c.evidence != "" && !evidenceContains(got.Evidence, c.evidence) {
				t.Errorf("evidence missing %q; got %v", c.evidence, got.Evidence)
			}
		})
	}
}

func evidenceContains(evidence []string, substr string) bool {
	for _, e := range evidence {
		if strings.Contains(e, substr) {
			return true
		}
	}
	return false
}

// TestClassifyMatrixFixtures runs the classifier against the committed
// 2026-12 matrix-cell logs (D4.2). The 32p SpinThenYield cell is the
// verified spinner signature and fires from the configuration alone —
// these logs predate Phase 2, which is exactly why the drain rule cannot
// evaluate on them (asserted, not hidden).
func TestClassifyMatrixFixtures(t *testing.T) {
	t.Run("32p SpinThenYield is spinner-starved", func(t *testing.T) {
		m, err := ParseOutput(loadFixture(t, "matrix-32p-spinthenyield-100mb.log"))
		if err != nil {
			t.Fatalf("ParseOutput: %v", err)
		}
		if m.Diagnostics != nil {
			t.Fatal("pre-P2 matrix log unexpectedly carried diagnostics")
		}
		tc := TestCase{
			Strategy: StrategySpinThenYield, Producers: 32, Rate: 100,
			PacketSize: 1450, Duration: 10 * time.Second,
			// The log was produced with default GOMAXPROCS on a 24-core
			// machine; the fixture pins that provenance.
			GOMAXPROCS: 24,
		}
		got := Classify(tc, m)
		if got.Name != ClassSpinnerStarved {
			t.Fatalf("Classify = %q, want %q (evidence: %v)", got.Name, ClassSpinnerStarved, got.Evidence)
		}
		if got.Confidence != ConfidenceHigh {
			t.Errorf("confidence = %v, want high", got.Confidence)
		}
		// 702.4 Mb/s average of 3200 expected = 22% — the verified collapse.
		if !evidenceContains(got.Evidence, "32 producers") {
			t.Errorf("evidence missing producer count: %v", got.Evidence)
		}
	})

	t.Run("16p NextShard 200Mb/s is undetermined on a pre-P2 log", func(t *testing.T) {
		m, err := ParseOutput(loadFixture(t, "matrix-16p-nextshard-200mb.log"))
		if err != nil {
			t.Fatalf("ParseOutput: %v", err)
		}
		if m.Diagnostics != nil {
			t.Fatal("pre-P2 matrix log unexpectedly carried diagnostics")
		}
		tc := TestCase{
			Strategy: testStrategyNextShard, Producers: 16, Rate: 200,
			PacketSize: 1450, Duration: 10 * time.Second,
		}
		got := Classify(tc, m)
		// The verified cell is consumer-drain-bound, but the rule needs
		// the Drain line this pre-Phase-2 log cannot carry. Undetermined
		// with the reason named — never guessed. The fresh-binary
		// validation is D4.5.
		if got.Name != ClassUndetermined {
			t.Fatalf("Classify = %q, want %q (evidence: %v)", got.Name, ClassUndetermined, got.Evidence)
		}
		if !evidenceContains(got.Evidence, "no diagnostics") {
			t.Errorf("evidence missing the no-diagnostics reason: %v", got.Evidence)
		}
	})

	t.Run("fresh post-P2 hp5 fixture is consumer-drain-bound", func(t *testing.T) {
		// D4.5 fresh-binary validation: the same 16p NextShard 200Mb/s
		// cell as the pre-P2 fixture above, re-run on the isolated 2-core
		// hp5 machine (2026-12-26, post-Phase-2 binary, GOMAXPROCS=2).
		// With the Drain line present, the rule that could not evaluate on
		// the pre-P2 log now closes: 1949 wakes/s × 1000 items × 1450 B
		// ≈ 2262 Mb/s ≈ achieved — the consumer cadence is the ceiling.
		m, err := ParseOutput(loadFixture(t, "ring-hp5-16p-nextshard-200mb-post-p2.log"))
		if err != nil {
			t.Fatalf("ParseOutput: %v", err)
		}
		if m.Diagnostics == nil {
			t.Fatal("post-P2 hp5 log missing diagnostics")
		}
		tc := TestCase{
			Strategy: testStrategyNextShard, Producers: 16, Rate: 200,
			PacketSize: 1450, Duration: 10 * time.Second,
			GOMAXPROCS: 2,
		}
		got := Classify(tc, m)
		if got.Name != ClassConsumerDrainBound {
			t.Fatalf("Classify = %q, want %q (evidence: %v)", got.Name, ClassConsumerDrainBound, got.Evidence)
		}
		if got.Confidence != ConfidenceHigh {
			t.Errorf("confidence = %v, want high", got.Confidence)
		}
	})

	t.Run("healthy post-P2 fixture stays undetermined", func(t *testing.T) {
		m, err := ParseOutput(loadFixture(t, "ring-post-p2.log"))
		if err != nil {
			t.Fatalf("ParseOutput: %v", err)
		}
		tc := TestCase{Strategy: testStrategy, Producers: 4, Rate: 10, PacketSize: 1450, Duration: 3 * time.Second}
		got := Classify(tc, m)
		if got.Name != ClassUndetermined {
			t.Fatalf("healthy case classified %q: %v", got.Name, got.Evidence)
		}
		if !evidenceContains(got.Evidence, "not degraded") {
			t.Errorf("evidence missing not-degraded reason: %v", got.Evidence)
		}
	})
}

// shardHarvestCapTestCase is the provenance for the shard-harvest-cap
// fixtures: all four are 8p×100 Mb/s × 1450 B × 5 ms SleepBackoff cells
// on the isolated 2-core hp5 machine (GOMAXPROCS=2), which is where the
// shard-scaling collapse was measured and resolved
// (PLAN-SHARD-SCALING.md).
func shardHarvestCapTestCase() TestCase {
	return TestCase{
		Strategy: testStrategy, Producers: 8, Rate: 100,
		PacketSize: 1450, Duration: 10 * time.Second,
		GOMAXPROCS: 2,
	}
}

// TestClassifyShardHarvestCapFixtures pins the C.1 verdict on the
// measured cells: the pre-fix suite cells (mq5 archive, 2026-12-26) and
// the post-B.2 acceptance gate cells (~/b-accept on hp5) — the
// user-sized 1024 ring still collapses on a post-fix binary (the
// auto-size floor does not override an explicit -ringSize), while the
// auto-sized cell passes at 99.8% and stays unclassified.
func TestClassifyShardHarvestCapFixtures(t *testing.T) {
	t.Run("pre-fix 64-shard suite cell is shard-harvest-cap", func(t *testing.T) {
		m, err := ParseOutput(loadFixture(t, "shard-harvest-cap-64sh-sleepbackoff-pre-fix.log"))
		if err != nil {
			t.Fatalf("ParseOutput: %v", err)
		}
		got := Classify(shardHarvestCapTestCase(), m)
		if got.Name != ClassShardHarvestCap {
			t.Fatalf("Classify = %q, want %q (evidence: %v)", got.Name, ClassShardHarvestCap, got.Evidence)
		}
		if got.Confidence != ConfidenceHigh {
			t.Errorf("confidence = %v, want high", got.Confidence)
		}
	})

	t.Run("pre-fix 16-shard suite cell (weakest positive) is shard-harvest-cap", func(t *testing.T) {
		// 588 Mb/s = 73.6% of expected, rejects 13% of writes — the
		// boundary positive; if this fires, the rule's floor is not
		// calibrated too high.
		m, err := ParseOutput(loadFixture(t, "shard-harvest-cap-16sh-sleepbackoff-pre-fix.log"))
		if err != nil {
			t.Fatalf("ParseOutput: %v", err)
		}
		got := Classify(shardHarvestCapTestCase(), m)
		if got.Name != ClassShardHarvestCap {
			t.Fatalf("Classify = %q, want %q (evidence: %v)", got.Name, ClassShardHarvestCap, got.Evidence)
		}
	})

	t.Run("post-B.2 user-sized 1024 ring is shard-harvest-cap", func(t *testing.T) {
		m, err := ParseOutput(loadFixture(t, "shard-harvest-cap-64sh-user-ring1024-post-b2.log"))
		if err != nil {
			t.Fatalf("ParseOutput: %v", err)
		}
		got := Classify(shardHarvestCapTestCase(), m)
		if got.Name != ClassShardHarvestCap {
			t.Fatalf("Classify = %q, want %q (evidence: %v)", got.Name, ClassShardHarvestCap, got.Evidence)
		}
		if !evidenceContains(got.Evidence, "consumer is not the constraint") {
			t.Errorf("evidence missing the capacity contrast: %v", got.Evidence)
		}
	})

	t.Run("post-B.2 auto-sized cell is not degraded", func(t *testing.T) {
		m, err := ParseOutput(loadFixture(t, "shard-healthy-64sh-auto-post-b2.log"))
		if err != nil {
			t.Fatalf("ParseOutput: %v", err)
		}
		got := Classify(shardHarvestCapTestCase(), m)
		if got.Name != ClassUndetermined {
			t.Fatalf("healthy case classified %q: %v", got.Name, got.Evidence)
		}
		if !evidenceContains(got.Evidence, "not degraded") {
			t.Errorf("evidence missing not-degraded reason: %v", got.Evidence)
		}
	})
}

// TestClassifyCompoundFixture pins the C.2 compound verdict on the D.1
// measured cell: 16 SpinThenYield producers on a 6-thread machine class
// (hp5 isolcpus CPUs 2-7, GOMAXPROCS=6) at a 10 ms wake cadence — the
// consumer's drain capacity explains the achieved rate AND the spinners
// starve it (16 > 6). The overlap was recorded in §7.2's rule-order note
// and recurred on every machine class D.1 measured (2-core, 4-thread,
// 6-thread), which is the trigger the C.2 decline was gated on.
func TestClassifyCompoundFixture(t *testing.T) {
	m, err := ParseOutput(loadFixture(t, "compound-drain-spinner-16p-10ms-6t.log"))
	if err != nil {
		t.Fatalf("ParseOutput: %v", err)
	}
	if m.Diagnostics == nil {
		t.Fatal("D.1 log missing diagnostics")
	}
	tc := TestCase{
		Strategy: StrategySpinThenYield, Producers: 16, Rate: 100,
		PacketSize: 1450, Duration: 10 * time.Second,
		GOMAXPROCS: 6,
	}
	got := Classify(tc, m)
	if got.Name != ClassDrainSpinnerCompound {
		t.Fatalf("Classify = %q, want %q (evidence: %v)", got.Name, ClassDrainSpinnerCompound, got.Evidence)
	}
	if got.Confidence != ConfidenceHigh {
		t.Errorf("confidence = %v, want high", got.Confidence)
	}
	if !evidenceContains(got.Evidence, "compound") {
		t.Errorf("evidence missing the compound line: %v", got.Evidence)
	}
	if !evidenceContains(got.Evidence, "drain capacity") {
		t.Errorf("evidence missing the drain-capacity fit: %v", got.Evidence)
	}
}
