package ring

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// newMetricsRing builds a typed ring with metrics enabled — the documented
// harness call pattern: enable immediately after construction, before any
// traffic (amendment A1).
func newMetricsRing(t *testing.T, totalCapacity, numShards uint64) *Ring[uint64] {
	t.Helper()
	r, err := NewRing[uint64](totalCapacity, numShards)
	if err != nil {
		t.Fatalf("NewRing[uint64](%d, %d): %v", totalCapacity, numShards, err)
	}
	r.EnableMetrics()
	return r
}

func TestMetricsDisabledByDefault(t *testing.T) {
	r, err := NewRing[uint64](8, 2)
	if err != nil {
		t.Fatalf("NewShardedRing: %v", err)
	}
	if r.Metrics() != nil {
		t.Fatal("Metrics() != nil before EnableMetrics")
	}
	// Traffic with metrics off must behave exactly as before.
	if !r.Write(0, uint64(1)) {
		t.Fatal("Write failed on an empty ring")
	}
	if v, ok := r.TryRead(); !ok || v != 1 {
		t.Fatalf("TryRead = %v, %v; want 1, true", v, ok)
	}
	if r.Metrics() != nil {
		t.Fatal("Metrics() != nil after traffic without EnableMetrics")
	}
}

func TestMetricsEnableTwicePanics(t *testing.T) {
	r := newMetricsRing(t, 8, 2)
	defer func() {
		if recover() == nil {
			t.Fatal("second EnableMetrics did not panic")
		}
	}()
	r.EnableMetrics()
}

// TestMetricsExactSingleGoroutine is fully deterministic: every counter is
// asserted exactly, including the derived Writes (D1.5).
func TestMetricsExactSingleGoroutine(t *testing.T) {
	r := newMetricsRing(t, 8, 1) // one shard, capacity 8

	// 5 writes succeed.
	for i := 0; i < 5; i++ {
		if !r.Write(0, uint64(i)) {
			t.Fatalf("Write #%d failed on a non-full shard", i)
		}
	}
	// 3 more fill the shard.
	for i := 5; i < 8; i++ {
		if !r.Write(0, uint64(i)) {
			t.Fatalf("Write #%d failed on a non-full shard", i)
		}
	}
	// One more must be full-rejected.
	if r.Write(0, 99) {
		t.Fatal("Write succeeded on a full shard")
	}

	s := r.Metrics().Snapshot()
	if s.Writes != 8 || s.FullRejected != 1 || s.Reads != 0 {
		t.Fatalf("after writes: Writes=%d FullRejected=%d Reads=%d; want 8, 1, 0",
			s.Writes, s.FullRejected, s.Reads)
	}
	if s.DrainWakeups != 0 || s.DrainIdle != 0 {
		t.Fatalf("drain counters before any batch: wakeups=%d idle=%d; want 0, 0",
			s.DrainWakeups, s.DrainIdle)
	}
	sh := s.Shards[0]
	if sh.CasFailures != 0 || sh.SlotContended != 0 || sh.StaleSnapshots != 0 {
		t.Fatalf("single goroutine must not contend: %+v", sh)
	}

	// Three single reads.
	for i := 0; i < 3; i++ {
		if _, ok := r.TryRead(); !ok {
			t.Fatalf("TryRead #%d failed on a non-empty ring", i)
		}
	}
	// One batch drains the remaining 5; a second batch is idle.
	buf := r.ReadBatchInto(nil, 100)
	if len(buf) != 5 {
		t.Fatalf("ReadBatchInto drained %d items, want 5", len(buf))
	}
	if len(r.ReadBatchInto(nil, 100)) != 0 {
		t.Fatal("ReadBatchInto on an empty ring returned items")
	}

	s = r.Metrics().Snapshot()
	if s.Writes != 8 || s.Reads != 8 || s.FullRejected != 1 {
		t.Fatalf("after drain: Writes=%d Reads=%d FullRejected=%d; want 8, 8, 1",
			s.Writes, s.Reads, s.FullRejected)
	}
	if s.DrainWakeups != 2 || s.DrainIdle != 1 {
		t.Fatalf("drain counters: wakeups=%d idle=%d; want 2, 1",
			s.DrainWakeups, s.DrainIdle)
	}
	if r.Len() != 0 {
		t.Fatalf("Len()=%d after full drain, want 0", r.Len())
	}
}

// TestMetricsPigeonhole: N single-shot writers on a one-slot shard — exactly
// one wins, so fullRejected must be exactly N-1 (the plan's D1.5 pigeonhole;
// casFailures has no honest lower bound without controlling interleaving,
// so it is not asserted — see the D1.5 evidence note in the status doc).
func TestMetricsPigeonhole(t *testing.T) {
	const n = 8
	r := newMetricsRing(t, 1, 1) // single slot

	start := make(chan struct{})
	var successes atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if r.Write(0, 0) {
				successes.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()

	if got := successes.Load(); got != 1 {
		t.Fatalf("successes=%d on a one-slot shard, want 1", got)
	}
	s := r.Metrics().Snapshot()
	if s.FullRejected != n-1 {
		t.Fatalf("FullRejected=%d, want exactly %d (pigeonhole)", s.FullRejected, n-1)
	}
	if s.Writes != 1 {
		t.Fatalf("Writes=%d, want 1", s.Writes)
	}
	if s.Shards[0].StaleSnapshots != 0 {
		t.Fatalf("StaleSnapshots=%d without a consumer, want 0", s.Shards[0].StaleSnapshots)
	}
}

// TestMetricsConcurrentInvariants runs the MPSC shape under -race and
// asserts the quiesced invariants: every successful write is either read or
// still in the ring, no write fails on an over-provisioned ring, snapshots
// are monotonic, and Writes/Reads reconcile exactly (D1.5).
func TestMetricsConcurrentInvariants(t *testing.T) {
	const (
		producers = 4
		perProd   = 64
		shards    = 2
	)
	// Per-shard capacity must cover every producer routed to it (the
	// FuzzConcurrentMPSC over-provisioning contract), so writes never fail.
	r := newMetricsRing(t, producers*perProd, shards)

	var wg sync.WaitGroup
	done := make(chan struct{})
	var reads atomic.Int64
	for p := 0; p < producers; p++ {
		wg.Add(1)
		go func(pid uint64) {
			defer wg.Done()
			for i := 0; i < perProd; i++ {
				if !r.Write(pid, pid<<32|uint64(i)) {
					t.Errorf("producer %d: Write #%d failed on a non-full ring", pid, i)
					return
				}
			}
		}(uint64(p))
	}
	go func() {
		wg.Wait()
		close(done)
	}()

	var prev MetricsSnapshot
	first := true
	for total := int64(0); total < producers*perProd; {
		select {
		case <-done:
			for {
				buf := r.ReadBatchInto(nil, 32)
				if len(buf) == 0 {
					if total != producers*perProd {
						t.Fatalf("drained %d items, want %d", total, producers*perProd)
					}
					goto finished
				}
				total += int64(len(buf))
				reads.Add(int64(len(buf)))
				cur := r.Metrics().Snapshot()
				if first {
					prev, first = cur, false
					continue
				}
				if cur.Writes < prev.Writes || cur.Reads < prev.Reads ||
					cur.FullRejected < prev.FullRejected {
					t.Fatalf("snapshot counters decreased: %+v then %+v", prev, cur)
				}
				prev = cur
			}
		default:
			buf := r.ReadBatchInto(nil, 32)
			total += int64(len(buf))
			reads.Add(int64(len(buf)))
		}
	}
finished:
	<-done

	s := r.Metrics().Snapshot()
	if s.Writes != producers*perProd {
		t.Fatalf("Writes=%d, want %d", s.Writes, producers*perProd)
	}
	if s.Reads != uint64(producers*perProd) {
		t.Fatalf("Reads=%d, want %d (every item consumed)", s.Reads, producers*perProd)
	}
	if s.FullRejected != 0 {
		t.Fatalf("FullRejected=%d on an over-provisioned ring, want 0", s.FullRejected)
	}
	if s.Writes != s.Reads+r.Len() {
		t.Fatalf("Writes(%d) != Reads(%d)+Len(%d)", s.Writes, s.Reads, r.Len())
	}
	if got := reads.Load(); got != producers*perProd {
		t.Fatalf("consumer counted %d items, want %d", got, producers*perProd)
	}
}

// TestMetricsLateEnableUndercounts documents amendment A1: enabling after
// traffic is race-free but may miss earlier events (never overcount).
// Writes is derived from ring length, so it still counts pre-enable writes;
// the failure-side counters do not rewind history.
func TestMetricsLateEnableUndercounts(t *testing.T) {
	r, err := NewRing[uint64](2, 1)
	if err != nil {
		t.Fatalf("NewShardedRing: %v", err)
	}
	if !r.Write(0, 0) {
		t.Fatal("Write failed on an empty ring")
	}
	r.EnableMetrics() // late, but safe (A1)
	if !r.Write(0, 1) {
		t.Fatal("Write failed on a non-full shard")
	}
	s := r.Metrics().Snapshot()
	if s.Writes != 2 {
		t.Fatalf("derived Writes=%d, want 2 (derivation is enable-independent)", s.Writes)
	}
	if _, ok := r.TryRead(); !ok {
		t.Fatal("TryRead failed on a non-empty ring")
	}
}

// TestWriterBackoffs asserts the per-episode semantics of Writer.Backoffs
// (D1.3): it counts backoff cycles since the last success or Reset.
func TestWriterBackoffs(t *testing.T) {
	r, err := NewRing[uint64](1, 1)
	if err != nil {
		t.Fatalf("NewShardedRing: %v", err)
	}
	if !r.Write(0, 0) {
		t.Fatal("prefill failed")
	}
	w := NewWriter[uint64](r, 0, WriteConfig{
		Strategy:        SleepBackoff,
		MaxRetries:      2,
		BackoffDuration: time.Microsecond,
		MaxBackoffs:     3,
	})
	if got := w.Backoffs(); got != 0 {
		t.Fatalf("Backoffs()=%d before any write, want 0", got)
	}
	if w.Write(1) {
		t.Fatal("Write succeeded on a full shard")
	}
	if got := w.Backoffs(); got != 3 {
		t.Fatalf("Backoffs()=%d after a failed episode, want 3 (MaxBackoffs)", got)
	}

	// Drain; a successful write resets the episode counter (P1.1).
	if _, ok := r.TryRead(); !ok {
		t.Fatal("drain failed")
	}
	if !w.Write(1) {
		t.Fatal("Write failed on an empty shard")
	}
	if got := w.Backoffs(); got != 0 {
		t.Fatalf("Backoffs()=%d after success, want 0 (per-episode reset)", got)
	}

	// The successful write above filled the 1-slot shard; one failing write
	// runs a fresh 3-cycle episode.
	if w.Write(1) {
		t.Fatal("Write succeeded on a full shard")
	}
	if got := w.Backoffs(); got != 3 {
		t.Fatalf("Backoffs()=%d after a second failed episode, want 3", got)
	}
	w.Reset()
	if got := w.Backoffs(); got != 0 {
		t.Fatalf("Backoffs()=%d after Reset, want 0", got)
	}
}
