package ring

// Fuzz targets: each one encodes a CONTRACT of the library, not just "no
// panic". Found crashers are committed under testdata/fuzz/ as regression
// seeds (go test replays them forever); FUZZTIME etc. via `nix run .#fuzz-all`
// or `make fuzz` (nix/scripts/fuzz-all.bash discovers every target here).
//
// Contracts encoded:
//
//	FuzzNewShardedRing          accepted configs hold exactly the requested
//	                             capacity (P3.1 power-of-two contract)
//	FuzzWriteDrain              fill→full→write-fails, drain→exact FIFO, Len()
//	FuzzReadBatchInto           batch reads: bounded, lossless, order-preserving
//	FuzzWriterStrategies        MaxBackoffs is a per-EPISODE budget: a writer
//	                             that has contended before must still be able to
//	                             wait through later contention (P1.1)
//	FuzzWriteWithBackoffStrategy WriteWithBackoff honors config.Strategy (P1.2)
//	FuzzWriteWithBackoffZeroConfig a zero-value WriteConfig terminates (P1.3)
//	FuzzConcurrentMPSC          MPSC integrity: no loss, no duplication,
//	                             per-producer FIFO under real concurrency

import (
	"sync"
	"testing"
	"time"
)

// fuzzWatchdog bounds calls that must terminate; a hang is a finding.
func fuzzWatchdog(t *testing.T, name string, fn func() bool) bool {
	t.Helper()
	done := make(chan bool, 1)
	go func() { done <- fn() }()
	select {
	case ok := <-done:
		return ok
	case <-time.After(500 * time.Millisecond):
		t.Fatalf("%s: did not terminate within 500ms (hang)", name)
		return false
	}
}

// validFuzzRing builds a ring from fuzz-derived dimensions, skipping
// dimensions that legitimately fail validation (FuzzNewShardedRing covers
// those).
func validFuzzRing(t *testing.T, numShards, totalCapacity uint8) (*ShardedRing, uint64) {
	t.Helper()
	ns := uint64(1) << (uint64(numShards) % 4)     // 1, 2, 4 or 8
	tc := uint64(1) << (uint64(totalCapacity) % 8) // power of 2, 1..128 (P3.1)
	if tc < ns {
		tc = ns
	}
	r, err := NewShardedRing(tc, ns)
	if err != nil {
		// Only possible if tc < ns collapsed to 0, which the above prevents;
		// defend anyway so a contract change here is visible.
		t.Fatalf("NewShardedRing(%d, %d): %v", tc, ns, err)
	}
	return r, tc
}

func FuzzNewShardedRing(f *testing.F) {
	f.Add(uint8(1), uint8(16))  // valid: single shard
	f.Add(uint8(2), uint8(16))  // valid: divisible
	f.Add(uint8(4), uint8(64))  // valid
	f.Add(uint8(8), uint8(128)) // valid: max power-of-two uint8 capacity
	f.Add(uint8(3), uint8(16))  // invalid: not a power of two
	f.Add(uint8(0), uint8(16))  // invalid: zero shards
	f.Add(uint8(4), uint8(10))  // invalid: not a power of 2 (was: silently truncated before P1.4)
	f.Add(uint8(8), uint8(4))   // invalid: capacity < shards
	f.Add(uint8(4), uint8(0))   // invalid: zero capacity
	f.Add(uint8(8), uint8(255)) // invalid: 255 not a power of 2
	f.Fuzz(func(t *testing.T, numShards, totalCapacity uint8) {
		ns, tc := uint64(numShards), uint64(totalCapacity)
		r, err := NewShardedRing(tc, ns)
		if err != nil {
			if r != nil {
				t.Fatalf("NewShardedRing(%d, %d) = (%v, %v); ring must be nil on error", tc, ns, r, err)
			}
			return
		}
		// Accepted: the ring must hold EXACTLY what was asked for.
		if got := r.Cap(); got != tc {
			t.Fatalf("NewShardedRing(%d, %d) accepted but Cap()=%d: silent capacity truncation", tc, ns, got)
		}
		if r.NumShards() != ns {
			t.Fatalf("NumShards()=%d, want %d", r.NumShards(), ns)
		}
		if got := r.Len(); got != 0 {
			t.Fatalf("Len()=%d on a fresh ring, want 0", got)
		}
		if _, ok := r.TryRead(); ok {
			t.Fatal("TryRead succeeded on a fresh ring")
		}
	})
}

func FuzzWriteDrain(f *testing.F) {
	f.Add(uint8(1), uint8(16), uint8(3), uint64(7))
	f.Add(uint8(2), uint8(32), uint8(1), uint64(0))
	f.Add(uint8(3), uint8(64), uint8(5), uint64(1<<63)) // max pid: shard = pid & mask
	f.Fuzz(func(t *testing.T, numShards, totalCapacity, rounds uint8, producerID uint64) {
		r, tc := validFuzzRing(t, numShards, totalCapacity)
		r.EnableMetrics() // D1.6: exact counter oracle (single goroutine, deterministic)
		ns := r.NumShards()
		size := tc / ns // per-shard capacity: Write's failure contract is per shard
		R := int(rounds%8) + 1
		for round := 0; round < R; round++ {
			// Phase A — single producer: its shard fills after exactly `size`
			// writes; one more must fail; drain is strict FIFO.
			for i := uint64(0); i < size; i++ {
				if !r.Write(producerID, i) {
					t.Fatalf("round %d: Write #%d failed on a non-full shard", round, i)
				}
			}
			if r.Write(producerID, size) {
				t.Fatalf("round %d: Write succeeded on a full shard", round)
			}
			if got := r.Len(); got != size {
				t.Fatalf("round %d: Len()=%d when the producer's shard is full, want %d", round, got, size)
			}
			for i := uint64(0); i < size; i++ {
				v, ok := r.TryRead()
				if !ok {
					t.Fatalf("round %d: TryRead #%d failed on a full shard", round, i)
				}
				if got, ok := v.(uint64); !ok || got != i {
					t.Fatalf("round %d: read #%d = %v, want %d (FIFO violated)", round, i, v, i)
				}
			}
			if _, ok := r.TryRead(); ok {
				t.Fatalf("round %d: TryRead succeeded on an empty ring", round)
			}

			// Phase B — every producer fills its shard; the whole ring is full.
			for p := uint64(0); p < ns; p++ {
				for i := uint64(0); i < size; i++ {
					if !r.Write(p, p<<32|i) {
						t.Fatalf("round %d: producer %d Write #%d failed on a non-full shard", round, p, i)
					}
				}
			}
			if got := r.Len(); got != tc {
				t.Fatalf("round %d: Len()=%d when full, want %d", round, got, tc)
			}
			// Drain: per-producer FIFO across shards.
			next := make([]uint64, ns)
			for i := uint64(0); i < tc; i++ {
				v, ok := r.TryRead()
				if !ok {
					t.Fatalf("round %d: TryRead #%d failed on a full ring", round, i)
				}
				checkMPSCValue(t, v, next)
			}
			if got := r.Len(); got != 0 {
				t.Fatalf("round %d: Len()=%d when empty, want 0", round, got)
			}
		}

		// D1.6: every event of every round is accounted exactly.
		checkDrainMetrics(t, r, R, size, tc)
	})
}

// checkDrainMetrics asserts FuzzWriteDrain's exact per-round accounting:
// Phase A does size writes + 1 full rejection + size reads; Phase B does tc
// writes and tc reads. Single goroutine => no CAS losses, no reload loops,
// and TryRead only => no drain wakeups (D1.6).
func checkDrainMetrics(t *testing.T, r *ShardedRing, rounds int, size, tc uint64) {
	t.Helper()
	s := r.Metrics().Snapshot()
	want := uint64(rounds) * (size + tc)
	if s.Writes != want {
		t.Fatalf("Writes=%d, want %d", s.Writes, want)
	}
	if s.Reads != want {
		t.Fatalf("Reads=%d, want %d", s.Reads, want)
	}
	if s.FullRejected != uint64(rounds) {
		t.Fatalf("FullRejected=%d, want %d (one per round)", s.FullRejected, rounds)
	}
	if s.DrainWakeups != 0 || s.DrainIdle != 0 {
		t.Fatalf("drain counters without ReadBatchInto: wakeups=%d idle=%d", s.DrainWakeups, s.DrainIdle)
	}
	var casFail, slotCont, stale uint64
	for _, sh := range s.Shards {
		casFail += sh.CasFailures
		slotCont += sh.SlotContended
		stale += sh.StaleSnapshots
	}
	if casFail != 0 || slotCont != 0 || stale != 0 {
		t.Fatalf("single-goroutine contention: casFail=%d slotContended=%d staleSnapshots=%d", casFail, slotCont, stale)
	}
}

func FuzzReadBatchInto(f *testing.F) {
	f.Add(uint8(1), uint8(16), uint8(4), uint8(1))
	f.Add(uint8(2), uint8(32), uint8(100), uint8(3)) // maxItems > capacity
	f.Add(uint8(4), uint8(64), uint8(0), uint8(2))   // maxItems = 0: legal, reads nothing
	f.Fuzz(func(t *testing.T, numShards, totalCapacity, maxItems, rounds uint8) {
		r, tc := validFuzzRing(t, numShards, totalCapacity)
		size := tc / r.NumShards() // single producer ⇒ per-shard capacity
		buf := make([]any, 0, int(maxItems)+1)
		for round := 0; round <= int(rounds%4); round++ {
			for i := uint64(0); i < size; i++ {
				if !r.Write(7, i) {
					t.Fatalf("round %d: Write #%d failed on a non-full shard", round, i)
				}
			}
			// maxItems == 0: batches must read nothing and leave the ring intact.
			if maxItems == 0 {
				if got := r.ReadBatchInto(buf, 0); len(got) != 0 {
					t.Fatalf("round %d: ReadBatchInto(buf, 0) returned %d items", round, len(got))
				}
				if got := r.Len(); got != size {
					t.Fatalf("round %d: Len()=%d after zero-item batch, want %d", round, got, size)
				}
				// Batches cannot drain; fall back to TryRead for the round's reset.
				for i := uint64(0); i < size; i++ {
					v, ok := r.TryRead()
					if !ok || v.(uint64) != i {
						t.Fatalf("round %d: TryRead #%d = %v, want %d", round, i, v, i)
					}
				}
				continue
			}
			// Drain by batches; single producer ⇒ exact FIFO across batches.
			next := uint64(0)
			for r.Len() > 0 {
				batch := r.ReadBatchInto(buf, int(maxItems))
				if len(batch) > int(maxItems) {
					t.Fatalf("round %d: batch of %d exceeds maxItems=%d", round, len(batch), maxItems)
				}
				for _, v := range batch {
					if got, ok := v.(uint64); !ok || got != next {
						t.Fatalf("round %d: batch item = %v, want %d (FIFO violated)", round, v, next)
					}
					next++
				}
			}
			if next != size {
				t.Fatalf("round %d: drained %d items, want %d (loss/duplication)", round, next, size)
			}
		}
	})
}

// FuzzWriterStrategies: MaxBackoffs is a PER-EPISODE budget. A writer that
// contended (and eventually succeeded) in the past must still be able to wait
// through new contention. Deterministic by design:
//   - after each successful write, the backoff state must be reset (checked
//     white-box — same package), and
//   - in a final episode the ring is drained mid-backoff: a writer whose
//     budget is intact waits for the space; one whose budget was spent in
//     earlier episodes bails immediately.
func FuzzWriterStrategies(f *testing.F) {
	f.Add(uint8(0), uint8(1), uint8(16), uint8(32)) // SleepBackoff
	f.Add(uint8(1), uint8(2), uint8(32), uint8(32)) // NextShard
	f.Add(uint8(2), uint8(3), uint8(64), uint8(32)) // RandomShard
	f.Add(uint8(3), uint8(0), uint8(16), uint8(32)) // AdaptiveBackoff
	f.Add(uint8(4), uint8(1), uint8(32), uint8(32)) // SpinThenYield
	f.Add(uint8(5), uint8(2), uint8(64), uint8(32)) // Hybrid
	f.Add(uint8(6), uint8(3), uint8(16), uint8(32)) // AutoAdaptive
	f.Add(uint8(7), uint8(0), uint8(16), uint8(32)) // Unknown → default
	f.Fuzz(func(t *testing.T, strategy, numShards, totalCapacity, cycles uint8) {
		retryStrategy := RetryStrategy(strategy % 8)
		r, tc := validFuzzRing(t, numShards, totalCapacity)
		cfg := WriteConfig{
			Strategy:        retryStrategy,
			MaxRetries:      2,
			BackoffDuration: 50 * time.Microsecond,
			MaxBackoffs:     6,
			// Adaptive knobs small so AutoAdaptive exercises its sleep path.
			MaxBackoffDuration:       1 * time.Millisecond,
			BackoffMultiplier:        1.5,
			AdaptiveIdleIterations:   1,
			AdaptiveWarmupIterations: 1,
			AdaptiveSleepDuration:    50 * time.Microsecond,
		}
		w := NewWriter(r, 0, cfg)
		episodes := int(cycles%16) + 4
		for ep := 0; ep < episodes; ep++ {
			// Clear the residual value the previous episode's successful
			// write left.
			for r.Len() > 0 {
				r.TryRead()
			}
			// Fill EVERY shard (producer 0's strategy may try other shards).
			for i := uint64(0); i < tc; i++ {
				if !r.Write(i, i) { // producerID i ⇒ shard i&mask: all shards full
					t.Fatalf("episode %d: fill Write #%d failed", ep, i)
				}
			}
			// Full ring: a bounded writer must give up (and must not hang).
			if w.Write(uint64(ep)) {
				t.Fatalf("episode %d/%d (retryStrategy %s): Write succeeded on a full ring", ep, episodes, retryStrategy)
			}
			for r.Len() > 0 {
				r.TryRead()
			}
			// Empty ring: must succeed immediately.
			if !w.Write(uint64(ep)) {
				t.Fatalf("episode %d/%d (retryStrategy %s): Write failed on an empty ring", ep, episodes, retryStrategy)
			}
			// P1.1 invariant: a successful write ends the backoff episode.
			// White-box on purpose — the reset is the contract fix, and the
			// same-package oracle keeps this deterministic under the fuzz
			// engine's scheduler load.
			if got := w.state.backoffCount.Load(); got > 0 {
				t.Fatalf("episode %d/%d (retryStrategy %s): backoffCount=%d after a successful write; the episode's backoff state leaked, MaxBackoffs is acting as a lifetime budget (P1.1)",
					ep, episodes, retryStrategy, got)
			}
		}

		// Final episode: deterministic P1.1 check. The racy ancestor of this
		// block drained the ring from a goroutine mid-backoff and asserted the
		// write still succeeds — sound in principle, but under the fuzz engine's
		// 24-worker scheduler load the drainer can be starved past the writer's
		// 6 × 50µs budget, false-failing the oracle. The same invariant is
		// checkable without any race: earlier episodes ended in successful
		// writes (each of which resets the budget), so a full-ring write in the
		// final episode must burn its ENTIRE 6-cycle budget — a leaked,
		// lifetime-style budget would bail after fewer. Then space arrives
		// (from the test goroutine, sequentially), the next write must succeed,
		// and that success must reset the budget again.
		for r.Len() > 0 {
			r.TryRead()
		}
		for i := uint64(0); i < tc; i++ {
			if !r.Write(i, i) {
				t.Fatalf("final episode: fill Write #%d failed", i)
			}
		}
		if w.Write("final") {
			t.Fatalf("final episode (retryStrategy %s): Write succeeded on a full ring", retryStrategy)
		}
		if got := w.state.backoffCount.Load(); got != 6 {
			t.Fatalf("final episode (retryStrategy %s): full-ring write burned %d backoffs, want exactly 6 — earlier episodes spent this episode's budget (P1.1)",
				retryStrategy, got)
		}
		for r.Len() > 0 {
			r.TryRead()
		}
		if !w.Write("final") {
			t.Fatalf("final episode (retryStrategy %s): Write failed on a drained ring", retryStrategy)
		}
		if got := w.state.backoffCount.Load(); got != 0 {
			t.Fatalf("final episode (retryStrategy %s): backoffCount=%d after success; the budget did not reset (P1.1)",
				retryStrategy, got)
		}
	})
}

// FuzzWriteWithBackoffStrategy: WriteWithBackoff must honor config.Strategy.
// The home shard (producer 0) is full but every other shard has space, so
// shard-exploring strategies must succeed while home-shard strategies must
// respect their bounded budget.
func FuzzWriteWithBackoffStrategy(f *testing.F) {
	f.Add(uint8(1), uint8(5)) // NextShard
	f.Add(uint8(2), uint8(5)) // RandomShard
	f.Add(uint8(5), uint8(5)) // Hybrid
	f.Add(uint8(0), uint8(5)) // SleepBackoff
	f.Add(uint8(6), uint8(5)) // AutoAdaptive
	f.Fuzz(func(t *testing.T, strategy, extraFullShards uint8) {
		retryStrategy := RetryStrategy(strategy % 8)
		r, err := NewShardedRing(16, 4)
		if err != nil {
			t.Fatalf("NewShardedRing(16, 4): %v", err)
		}
		// Full: shard 0 (4 values). Optionally shards 1-2 as well; at least
		// one shard always keeps space, so shard-exploring strategies win.
		fullShards := int(extraFullShards%3) + 1 // 1..3, never all 4
		for s := 0; s < fullShards; s++ {
			for i := 0; i < 4; i++ {
				if !r.Write(uint64(s), i) {
					t.Fatalf("shard %d: fill Write #%d failed", s, i)
				}
			}
		}
		cfg := WriteConfig{
			Strategy:        retryStrategy,
			MaxRetries:      2,
			BackoffDuration: 50 * time.Microsecond,
			MaxBackoffs:     3,
		}
		ok := fuzzWatchdog(t, "WriteWithBackoff", func() bool {
			return r.WriteWithBackoff(0, "v", cfg)
		})
		switch retryStrategy {
		case NextShard, Hybrid:
			// Deterministic round-robin: must reach a shard with space.
			if !ok {
				t.Fatalf("WriteWithBackoff with strategy %s failed although shards %d.. have space (strategy not dispatched, P1.2)",
					retryStrategy, fullShards)
			}
		case RandomShard:
			// Probabilistic by design: it must terminate, but a shard pick may
			// repeatedly land on full shards, so no result assertion.
		default:
			// Home-shard strategies only reach shard 0 (always full here) and
			// must respect the bounded budget.
			if ok {
				t.Fatalf("WriteWithBackoff with strategy %s succeeded on a full home shard", retryStrategy)
			}
		}
	})
}

// FuzzWriteWithBackoffZeroConfig: a zero-value WriteConfig must terminate
// (MaxRetries<=0 used to busy-sleep forever without ever attempting a write).
func FuzzWriteWithBackoffZeroConfig(f *testing.F) {
	f.Add(uint8(0)) // WriteConfig{} — the original hang
	f.Add(uint8(1))
	f.Add(uint8(6))
	f.Add(uint8(42))
	f.Fuzz(func(t *testing.T, strategy uint8) {
		r, err := NewShardedRing(64, 4)
		if err != nil {
			t.Fatalf("NewShardedRing(64, 4): %v", err)
		}
		cfg := WriteConfig{Strategy: RetryStrategy(strategy % 8)} // everything else zero
		if !fuzzWatchdog(t, "WriteWithBackoff (zero-value config)", func() bool {
			return r.WriteWithBackoff(0, "v", cfg)
		}) {
			t.Fatalf("WriteWithBackoff with zero-value config returned false on an EMPTY ring (retryStrategy %s)", cfg.Strategy)
		}
	})
}

// FuzzConcurrentMPSC: the MPSC contract under real concurrency — every value
// written is delivered exactly once, per-producer FIFO order preserved.
func FuzzConcurrentMPSC(f *testing.F) {
	f.Add(uint8(2), uint8(8), uint8(1))
	f.Add(uint8(4), uint8(16), uint8(2))
	f.Add(uint8(3), uint8(4), uint8(3))
	f.Add(uint8(2), uint8(1), uint8(0))
	f.Fuzz(func(t *testing.T, numProducers, valuesPerProducer, numShards uint8) {
		P := int(numProducers%3) + 2               // 2..4 producers
		V := int(valuesPerProducer%31) + 1         // 1..31 values each
		ns := uint64(1) << (uint64(numShards) % 3) // 1, 2 or 4 shards
		// Per-shard capacity must cover every producer routed to it:
		// worst case ceil(P/ns) producers × V values each. Over-provision to the
		// next power of two ≥ V*P per shard (P3.1 contract), so writes must never fail.
		perShard := 1
		for perShard < V*P {
			perShard <<= 1
		}
		r, err := NewShardedRing(uint64(perShard)*ns, ns)
		if err != nil {
			t.Fatalf("NewShardedRing(%d, %d): %v", perShard*int(ns), ns, err)
		}
		r.EnableMetrics() // D1.6: quiesced invariants (verified at both exits)

		var wg sync.WaitGroup
		producersDone := make(chan struct{})
		for p := 0; p < P; p++ {
			wg.Add(1)
			go func(pid uint64) {
				defer wg.Done()
				for i := 0; i < V; i++ {
					if !r.Write(pid, pid<<32|uint64(i)) {
						t.Errorf("producer %d: Write #%d failed on a non-full ring", pid, i)
						return
					}
				}
			}(uint64(p))
		}
		go func() { wg.Wait(); close(producersDone) }()

		// Single consumer (MPSC contract): verify per-producer FIFO.
		next := make([]uint64, P)
		total := P * V
		for seen := 0; seen < total; {
			select {
			case <-producersDone:
				for {
					v, ok := r.TryRead()
					if !ok {
						if seen != total {
							t.Fatalf("drained %d values, want %d (loss)", seen, total)
						}
						checkMPSCMetrics(t, r, total)
						return
					}
					checkMPSCValue(t, v, next)
					seen++
				}
			default:
				if v, ok := r.TryRead(); ok {
					checkMPSCValue(t, v, next)
					seen++
				}
			}
		}
		<-producersDone
		checkMPSCMetrics(t, r, total)
	})
}

// checkMPSCMetrics asserts the quiesced metrics invariants of
// FuzzConcurrentMPSC: on an over-provisioned ring every write succeeds and
// is eventually consumed, so Writes == Reads == total, nothing was
// full-rejected, and the ring is empty (D1.6).
func checkMPSCMetrics(t *testing.T, r *ShardedRing, total int) {
	t.Helper()
	s := r.Metrics().Snapshot()
	if s.Writes != uint64(total) {
		t.Fatalf("metrics: Writes=%d, want %d", s.Writes, total)
	}
	if s.Reads != uint64(total) {
		t.Fatalf("metrics: Reads=%d, want %d (every value consumed)", s.Reads, total)
	}
	if s.FullRejected != 0 {
		t.Fatalf("metrics: FullRejected=%d on a non-full ring, want 0", s.FullRejected)
	}
	if got := r.Len(); got != 0 {
		t.Fatalf("metrics: Len()=%d after draining all %d values", got, total)
	}
}

func checkMPSCValue(t *testing.T, v any, next []uint64) {
	t.Helper()
	u, ok := v.(uint64)
	if !ok {
		t.Fatalf("read non-uint64 value %v", v)
	}
	pid, seq := u>>32, uint32(u)
	if int(pid) >= len(next) {
		t.Fatalf("value %d carries unknown producer %d", u, pid)
	}
	if seq != uint32(next[pid]) {
		t.Fatalf("producer %d: got sequence %d, want %d (FIFO or duplication violated)",
			pid, seq, next[pid])
	}
	next[pid]++
}
