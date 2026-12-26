package main

// Layer 2 diagnostic instrumentation (design §6, plan D2.1–D2.6).
//
// Everything here lives strictly off the ring's hot path: producers stamp a
// packet field they already allocate, the consumer goroutine owns every
// histogram and counter as plain fields (single-consumer contract,
// doc.go), and the formatter is a pure function so the golden test can
// assert it against fixed inputs. -diag=false disables the whole layer —
// no stamps, no histogram updates, no timing pairs, no output — which is
// what the §8 row-4/5 A/B runs compare.

import (
	"fmt"
	"log"
	"math"
	"math/bits"
	"os"
	"runtime"
	"runtime/pprof"
	"strconv"
	"strings"
	"time"

	ring "github.com/randomizedcoder/go-lock-free-ring"
)

// diagEnabled is set once from the -diag flag before any goroutine starts
// and is immutable thereafter, so producers and the consumer read it as a
// plain bool without synchronization.
var diagEnabled bool

// nsBucket returns the log2 bucket for a non-negative nanosecond value:
// bucket b covers [2^b, 2^(b+1)). Values 0 and 1 both land in bucket 0.
func nsBucket(ns int64) int {
	if ns <= 1 {
		return 0
	}
	b := bits.Len64(uint64(ns)) - 1
	if b > 63 {
		return 63
	}
	return b
}

// nsHist is a fixed 64-bucket log2 nanosecond histogram with an exact max
// and count. No atomics: the consumer goroutine owns it (design §6.1).
type nsHist struct {
	counts [64]uint64
	n      uint64
	max    int64
}

// record adds ns to the histogram. Negative values are clamped to 0: the
// latency stamp uses wall-clock UnixNano on both ends, and an NTP step can
// make a delta negative; a negative queueing time is noise, not signal.
func (h *nsHist) record(ns int64) {
	if ns < 0 {
		ns = 0
	}
	h.counts[nsBucket(ns)]++
	h.n++
	if ns > h.max {
		h.max = ns
	}
}

// percentile returns the p-th percentile (0 ≤ p ≤ 1) of the recorded
// values with linear interpolation inside the log2 bucket containing the
// rank: samples are assumed uniform within [2^b, 2^(b+1)), so the result
// is exact at bucket granularity and deterministic. p ≤ 0 returns the
// smallest observed bucket, p ≥ 1 the exact max. An empty histogram
// returns 0.
func (h *nsHist) percentile(p float64) int64 {
	if h.n == 0 {
		return 0
	}
	if p < 0 {
		p = 0
	}
	if p >= 1 {
		return h.max
	}
	// 0-based fractional rank; deterministic because all values here are
	// exact in float64 (counts and ranks are far below 2^53).
	rank := p * float64(h.n)
	var cum float64
	for b := 0; b < 64; b++ {
		c := float64(h.counts[b])
		if rank < cum+c {
			lo := float64(uint64(1) << uint(b))
			f := (rank - cum) / c
			v := lo + f*lo
			if v > float64(h.max) {
				return h.max
			}
			return int64(v)
		}
		cum += c
	}
	return h.max
}

// consumerDiag holds the consumer-goroutine diagnostics. Every field is
// written only by the consumer goroutine; printFinalStats reads them only
// after the consumer has returned (wg.Wait happens-before).
type consumerDiag struct {
	latency nsHist

	// drain[k] counts ReadBatch wakes that returned exactly k items —
	// exact counts, not buckets (Q2 resolution: no interpolation, exact
	// P50/P99). Index range is 0..1000 for ReadBatch(1000).
	drain [1001]uint64

	wakes    uint64
	idle     uint64
	maxItems int

	insertNs time.Duration
	trimNs   time.Duration
}

// wake records one consumer wake: the number of items ReadBatch returned.
func (c *consumerDiag) wake(items int) {
	c.wakes++
	c.drain[items]++
	if items > c.maxItems {
		c.maxItems = items
	}
	if items == 0 {
		c.idle++
	}
}

// drainPercentile returns the smallest item count k such that at least p of
// all wakes returned ≤ k items (nearest-rank over exact counts; 0 ≤ p ≤ 1).
func (c *consumerDiag) drainPercentile(p float64) int {
	if c.wakes == 0 {
		return 0
	}
	if p >= 1 {
		return c.maxItems
	}
	if p < 0 {
		p = 0
	}
	// Rank math stays in the float domain (counts are exact well below 2^53)
	// so no integer conversions can overflow.
	rank := math.Ceil(p * float64(c.wakes))
	if rank < 1 {
		rank = 1
	}
	var cum float64
	for k := 0; k <= 1000; k++ {
		cum += float64(c.drain[k])
		if rank <= cum {
			return k
		}
	}
	return c.maxItems
}

// runDiag bundles everything printFinalStats needs. memStart is captured
// before any goroutine starts; memEnd and snap after they all return (the
// snapshot's plain consumer-side fields are only safe to read at
// quiesce).
type runDiag struct {
	consumer *consumerDiag
	memStart runtime.MemStats
	memEnd   runtime.MemStats
	snap     ring.MetricsSnapshot
}

// formatDiagStats renders the final diagnostic block (design §6.3) as a
// pure function of its inputs, so the golden test can pin it. The caller
// logs each line; key names are frozen — the integration parser regexes
// match them (Phase 3). The Shards line is a Phase 4 addition (per-shard
// spread for the classifier's shard-imbalance rule, design §7.2); appended
// after the frozen lines, so pre-Shards logs keep parsing.
func formatDiagStats(c *consumerDiag, snap ring.MetricsSnapshot, memStart, memEnd runtime.MemStats) string {
	var casFail, slotCont, stale uint64
	for _, sh := range snap.Shards {
		casFail += sh.CasFailures
		slotCont += sh.SlotContended
		stale += sh.StaleSnapshots
	}
	gc := memEnd.NumGC - memStart.NumGC
	pause := memEnd.PauseTotalNs - memStart.PauseTotalNs
	return fmt.Sprintf(
		"=== Diagnostic Statistics ===\n"+
			"Metrics: writes=%d casFail=%d slotContended=%d staleSnap=%d fullRejected=%d reads=%d\n"+
			"Drain: wakes=%d idle=%d itemsP50=%d itemsP99=%d maxItems=%d\n"+
			"Latency ns: p50=%d p99=%d p999=%d max=%d n=%d\n"+
			"Consumer: insertNs=%d trimNs=%d heapBytes=%d gcCount=%d gcPauseNs=%d\n"+
			"Shards: casFail=%s slotContended=%s",
		snap.Writes, casFail, slotCont, stale, snap.FullRejected, snap.Reads,
		c.wakes, c.idle, c.drainPercentile(0.50), c.drainPercentile(0.99), c.maxItems,
		c.latency.percentile(0.50), c.latency.percentile(0.99), c.latency.percentile(0.999),
		c.latency.max, c.latency.n,
		c.insertNs, c.trimNs, memEnd.HeapAlloc, gc, pause,
		uint64List(shardField(snap.Shards, func(s ring.ShardMetricsSnapshot) uint64 { return s.CasFailures })),
		uint64List(shardField(snap.Shards, func(s ring.ShardMetricsSnapshot) uint64 { return s.SlotContended })))
}

// shardField projects one field out of the per-shard snapshots.
func shardField(shards []ring.ShardMetricsSnapshot, get func(ring.ShardMetricsSnapshot) uint64) []uint64 {
	out := make([]uint64, len(shards))
	for i, s := range shards {
		out[i] = get(s)
	}
	return out
}

// uint64List renders a comma-separated list, e.g. per-shard casFail counts
// ("5,7,0,0"); empty renders as an empty field.
func uint64List(v []uint64) string {
	parts := make([]string, len(v))
	for i, x := range v {
		parts[i] = strconv.FormatUint(x, 10)
	}
	return strings.Join(parts, ",")
}

// setupDiagnostics implements the -diag wiring (design §6): read the
// flag into the immutable package-level copy producers and the consumer
// read, enable the ring's Layer-1 metrics (the [stats] and final-block
// fields need them), and capture the memstats baseline. Returns nil when
// diagnostics are disabled (-diag=false) — the pure A/B baseline.
func setupDiagnostics(r *ring.ShardedRing) *runDiag {
	diagEnabled = *diagFlag
	if !diagEnabled {
		return nil
	}
	r.EnableMetrics()
	diag := &runDiag{consumer: &consumerDiag{}}
	runtime.ReadMemStats(&diag.memStart)
	return diag
}

// writeGoroutineDump captures runtime/pprof.Lookup("goroutine") to
// <path>/goroutine-dump.txt (design §7.4): what was still running when the
// run shut down. Only meaningful when profiling is enabled (the runner
// auto-profiles degraded cells); a healthy clean shutdown yields a nearly
// empty dump, a hung one shows the stuck stacks.
func writeGoroutineDump(path string) {
	// Contained root: "goroutine-dump.txt" is a name under the
	// user-supplied -profilepath directory, never an arbitrary path
	// (gosec G304; same pattern as the integration reporter).
	root, err := os.OpenRoot(path)
	if err != nil {
		log.Printf("goroutine dump: open root: %v", err)
		return
	}
	defer func() { _ = root.Close() }()
	f, err := root.Create("goroutine-dump.txt")
	if err != nil {
		log.Printf("goroutine dump: create: %v", err)
		return
	}
	defer func() { _ = f.Close() }()
	if g := pprof.Lookup("goroutine"); g != nil {
		if err := g.WriteTo(f, 2); err != nil {
			log.Printf("goroutine dump: write: %v", err)
		}
	}
}
