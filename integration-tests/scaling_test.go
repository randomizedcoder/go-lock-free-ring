package integration_tests

import (
	"testing"
	"time"
)

// checkScalingSet asserts the invariants every Phase 5 testset shares
// (plan D5.1–D5.3): 24 cases (all 6 strategies × 4 swept cells), 10s per
// case, and every cell valid per its set's own rule.
func checkScalingSet(t *testing.T, tests []TestCase, cellOK func(tc TestCase) *string) {
	t.Helper()
	if len(AllStrategies) != 6 {
		t.Fatalf("AllStrategies has %d entries, want 6", len(AllStrategies))
	}
	strategies := map[string]bool{}
	for _, s := range AllStrategies {
		strategies[s] = true
	}
	if len(tests) != 24 {
		t.Fatalf("len = %d, want 24", len(tests))
	}
	seen := map[string]int{}
	for _, tc := range tests {
		if !strategies[tc.Strategy] {
			t.Errorf("unexpected strategy %q", tc.Strategy)
		}
		if tc.Duration != 10*time.Second {
			t.Errorf("duration %v, want 10s", tc.Duration)
		}
		if msg := cellOK(tc); msg != nil {
			t.Errorf("%s: %s", tc.ID, *msg)
		}
		seen[tc.Strategy]++
	}
	for s, n := range seen {
		if n != 4 {
			t.Errorf("strategy %q has %d cells, want 4", s, n)
		}
	}
}

func strp(s string) *string { return &s }

func TestContentionScalingSet(t *testing.T) {
	wantCells := map[int]float64{4: 100, 8: 50, 16: 25, 32: 12.5}
	checkScalingSet(t, ContentionScalingTestCases(), func(tc TestCase) *string {
		if want, ok := wantCells[tc.Producers]; !ok || tc.Rate != want {
			return strp("cell not in the producers sweep")
		}
		if tc.ExpectedTotalRate() != 400 {
			return strp("total offered load drifted from 400 Mb/s")
		}
		if tc.RingShards != nextPowerOf2(tc.Producers) {
			return strp("shards not producer-sized")
		}
		if tc.Frequency != 5 {
			return strp("frequency not 5ms (fast consumer, isolating write side)")
		}
		return nil
	})
}

func TestShardScalingSet(t *testing.T) {
	wantShards := map[int]bool{8: true, 16: true, 32: true, 64: true}
	checkScalingSet(t, ShardScalingTestCases(), func(tc TestCase) *string {
		if tc.Producers != 8 || tc.Rate != 100 {
			return strp("fixed load drifted from 8p×100 Mb/s")
		}
		if !wantShards[tc.RingShards] {
			return strp("RingShards not in the sweep")
		}
		return nil
	})
}

func TestConsumerScalingSet(t *testing.T) {
	wantFreq := map[int]bool{5: true, 10: true, 20: true, 50: true}
	checkScalingSet(t, ConsumerScalingTestCases(), func(tc TestCase) *string {
		if tc.Producers != 16 || tc.Rate != 100 {
			return strp("fixed load drifted from 16p×100 Mb/s")
		}
		if !wantFreq[tc.Frequency] {
			return strp("Frequency not in the sweep")
		}
		if tc.RingShards != 16 {
			return strp("RingShards not fixed at 16 across the sweep")
		}
		return nil
	})
}

func TestScalingSetsRegistered(t *testing.T) {
	for _, name := range []string{"contention-scaling", "shard-scaling", "consumer-scaling"} {
		tests, ok := GetPredefinedTestSet(name)
		if !ok {
			t.Errorf("testset %q not registered", name)
			continue
		}
		if len(tests) != 24 {
			t.Errorf("testset %q has %d cases, want 24", name, len(tests))
		}
	}
	// The strategy runner's fallback must keep its pre-Phase-5 semantics:
	// non-strategy set names still get strategy-quick.
	if got := strategyTestSet("quick"); len(got) != len(QuickStrategyTestMatrixConfig().Strategies) {
		t.Errorf("-testset=quick under the strategy runner returned %d cases, want the strategy-quick fallback", len(got))
	}
}
