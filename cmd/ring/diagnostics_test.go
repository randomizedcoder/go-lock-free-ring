package main

import (
	"bytes"
	"flag"
	"log"
	"math"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/google/btree"
	ring "github.com/randomizedcoder/go-lock-free-ring"
)

var updateGolden = flag.Bool("update", false, "rewrite golden files")

func TestNsBucketBoundaries(t *testing.T) {
	cases := []struct {
		ns   int64
		want int
	}{
		{0, 0}, {1, 0}, {2, 1}, {3, 1}, {4, 2}, {7, 2}, {8, 3},
		{1023, 9}, {1024, 10}, {2047, 10}, {2048, 11},
		{1 << 40, 40}, {(1 << 62) - 1, 61}, {1 << 62, 62},
		{math.MaxInt64, 62},
	}
	for _, c := range cases {
		if got := nsBucket(c.ns); got != c.want {
			t.Errorf("nsBucket(%d) = %d, want %d", c.ns, got, c.want)
		}
	}
}

func TestNsHistRecordMaxAndClamp(t *testing.T) {
	var h nsHist
	vals := []int64{1500, 0, 42, 7, 1_000_000}
	for _, v := range vals {
		h.record(v)
	}
	// A negative delta (wall-clock step between stamp and consumption) is
	// clamped to 0, not stored.
	h.record(-5)
	if h.n != uint64(len(vals)+1) {
		t.Fatalf("n=%d, want %d", h.n, len(vals)+1)
	}
	if h.max != 1_000_000 {
		t.Fatalf("max=%d, want 1000000", h.max)
	}
	if h.counts[nsBucket(0)] != 2 { // the explicit 0 and the clamped -5
		t.Fatalf("bucket[0]=%d, want 2 (0 and clamped negative)", h.counts[nsBucket(0)])
	}
}

func TestNsHistPercentileExact(t *testing.T) {
	t.Run("empty", func(t *testing.T) {
		var h nsHist
		if got := h.percentile(0.5); got != 0 {
			t.Fatalf("percentile of empty = %d, want 0", got)
		}
	})
	t.Run("p0 and p1 bounds", func(t *testing.T) {
		var h nsHist
		for _, v := range []int64{1500, 1600, 1700, 1800, 2000} {
			h.record(v)
		}
		// All samples are in bucket 10 [1024, 2048). p0 lands at the bucket
		// floor exactly (f = 0); p≥1 returns the exact max.
		if got := h.percentile(0); got != 1024 {
			t.Fatalf("p0 = %d, want 1024 (bucket floor)", got)
		}
		if got := h.percentile(1); got != 2000 {
			t.Fatalf("p1 = %d, want exact max 2000", got)
		}
		if got := h.percentile(1.5); got != 2000 {
			t.Fatalf("p>1 = %d, want clamped to max 2000", got)
		}
	})
	t.Run("uniform single bucket", func(t *testing.T) {
		var h nsHist
		// 1024 samples uniformly filling bucket 10 [1024, 2048): the
		// interpolated p50 is lo + 0.5*lo = 1536 — exact by construction.
		for i := int64(0); i < 1024; i++ {
			h.record(1024 + i*1000/1024) // strictly within [1024, 2024]
		}
		if got := h.percentile(0.5); got != 1536 {
			t.Fatalf("p50 = %d, want 1536", got)
		}
		if got := h.percentile(0.25); got != 1280 {
			t.Fatalf("p25 = %d, want 1280", got)
		}
	})
}

func TestConsumerDiagWakeAndDrainPercentile(t *testing.T) {
	var c consumerDiag
	for _, items := range []int{0, 100, 1000, 500, 0} {
		c.wake(items)
	}
	if c.wakes != 5 || c.idle != 2 || c.maxItems != 1000 {
		t.Fatalf("wakes=%d idle=%d maxItems=%d; want 5, 2, 1000", c.wakes, c.idle, c.maxItems)
	}
	if c.drain[0] != 2 || c.drain[100] != 1 || c.drain[500] != 1 || c.drain[1000] != 1 {
		t.Fatalf("drain counts wrong: %v", c.drain[:1001])
	}
	// rank = ceil(0.5*5) = 3 → third-smallest wake count = 100.
	if got := c.drainPercentile(0.5); got != 100 {
		t.Fatalf("itemsP50 = %d, want 100", got)
	}
	// rank = ceil(0.99*5) = 5 → largest = 1000.
	if got := c.drainPercentile(0.99); got != 1000 {
		t.Fatalf("itemsP99 = %d, want 1000", got)
	}
	if got := c.drainPercentile(0); got != 0 {
		t.Fatalf("itemsP0 = %d, want 0 (smallest observed)", got)
	}
	if got := c.drainPercentile(1); got != 1000 {
		t.Fatalf("itemsP1 = %d, want maxItems", got)
	}

	var empty consumerDiag
	if got := empty.drainPercentile(0.5); got != 0 {
		t.Fatalf("empty drainPercentile = %d, want 0", got)
	}
}

// fixedDiagInputs returns the deterministic inputs pinned by the golden
// file. Every value is chosen so the arithmetic is exact (see
// TestNsHistPercentileExact for the interpolation checks).
func fixedDiagInputs() (*consumerDiag, ring.MetricsSnapshot) {
	var c consumerDiag
	for _, v := range []int64{1500, 1600, 1700, 1800, 2000} {
		c.latency.record(v)
	}
	for _, items := range []int{0, 100, 1000, 500, 0} {
		c.wake(items)
	}
	c.insertNs = 123456789 * time.Nanosecond
	c.trimNs = 9876543 * time.Nanosecond

	snap := ring.MetricsSnapshot{
		Writes:       1000,
		FullRejected: 3,
		Reads:        997,
		DrainWakeups: 5,
		DrainIdle:    2,
		Shards: []ring.ShardMetricsSnapshot{
			{CasFailures: 5, SlotContended: 2, StaleSnapshots: 1},
			{CasFailures: 7, SlotContended: 3, StaleSnapshots: 0},
		},
	}
	return &c, snap
}

func fixedMemStats(start bool) runtime.MemStats {
	if start {
		return runtime.MemStats{NumGC: 2, PauseTotalNs: 100000, HeapAlloc: 500000}
	}
	return runtime.MemStats{NumGC: 5, PauseTotalNs: 250000, HeapAlloc: 64000}
}

func TestFormatDiagStatsGolden(t *testing.T) {
	c, snap := fixedDiagInputs()
	got := formatDiagStats(c, snap, fixedMemStats(true), fixedMemStats(false))

	goldenPath := "testdata/diag_block.golden"
	if *updateGolden {
		if err := os.WriteFile(goldenPath, []byte(got), 0o644); err != nil {
			t.Fatalf("update golden: %v", err)
		}
	}
	want, err := os.ReadFile(goldenPath)
	if err != nil {
		t.Fatalf("read golden: %v (run go test ./cmd/ring -run Golden -update once)", err)
	}
	if got != string(want) {
		t.Fatalf("diag block drifted from golden:\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

// TestPrintFinalStatsDiagSuppression pins the -diag=false contract at the
// call site: a nil runDiag must emit no diagnostic block (and the normal
// path must emit one).
func TestPrintFinalStatsDiagSuppression(t *testing.T) {
	capture := func(diag *runDiag) string {
		var buf bytes.Buffer
		old := log.Writer()
		log.SetOutput(&buf)
		defer log.SetOutput(old)
		printFinalStats(btree.New(32).Len, diag)
		return buf.String()
	}

	if out := capture(nil); bytes.Contains([]byte(out), []byte("Diagnostic Statistics")) {
		t.Fatalf("nil diag emitted the diagnostic block:\n%s", out)
	}

	c, snap := fixedDiagInputs()
	diag := &runDiag{
		consumer: c,
		snap:     snap,
		memStart: fixedMemStats(true),
		memEnd:   fixedMemStats(false),
	}
	if out := capture(diag); !bytes.Contains([]byte(out), []byte("Diagnostic Statistics")) {
		t.Fatalf("non-nil diag emitted no diagnostic block:\n%s", out)
	}
}
