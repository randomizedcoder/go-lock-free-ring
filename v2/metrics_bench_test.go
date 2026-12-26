package ring

import (
	"runtime"
	"sync/atomic"
	"testing"
	"time"
)

// D1.7: on/off pairs for the overhead budget (design §8). MetricsOff is the
// shipped default (nil pointer on the failure paths); MetricsOn exercises
// the enabled state. The write success path carries no metrics work in
// either state (amendment A4: Writes is derived in Snapshot), so the
// single-producer pairs isolate the failure-path nil check — which never
// fires here — and the contention pair measures the enabled counters under
// real CAS losses.
//
// Drain pattern follows the ring_bench_test.go convention (1M capacity +
// periodic reads; see BenchmarkWrite) so results are comparable; the
// benchmark goroutine is the ring's single consumer.

// benchWriteMetrics writes b.N values through Write with metrics off or on,
// draining periodically so the ring never fills.
func benchWriteMetrics(b *testing.B, numShards uint64, enable bool) {
	r, err := NewRing[uint64](1<<20, numShards)
	if err != nil {
		b.Fatalf("NewShardedRing: %v", err)
	}
	if enable {
		r.EnableMetrics()
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		// Rotate across shards so multi-shard variants attribute metrics to
		// different ShardMetrics rows, like real producers do.
		if !r.Write(uint64(i), uint64(i)) {
			b.Fatalf("Write #%d failed on a non-full ring", i)
		}
		if i%100 == 99 {
			for j := 0; j < 100; j++ {
				r.TryRead()
			}
		}
	}
}

func BenchmarkWriteSingleShard(b *testing.B) {
	b.Run("MetricsOff", func(b *testing.B) { benchWriteMetrics(b, 1, false) })
	b.Run("MetricsOn", func(b *testing.B) { benchWriteMetrics(b, 1, true) })
}

func BenchmarkWrite4Shards(b *testing.B) {
	b.Run("MetricsOff", func(b *testing.B) { benchWriteMetrics(b, 4, false) })
	b.Run("MetricsOn", func(b *testing.B) { benchWriteMetrics(b, 4, true) })
}

func BenchmarkWrite32Shards(b *testing.B) {
	b.Run("MetricsOff", func(b *testing.B) { benchWriteMetrics(b, 32, false) })
	b.Run("MetricsOn", func(b *testing.B) { benchWriteMetrics(b, 32, true) })
}

// BenchmarkMetricsContention drives parallel writers at one shard so the
// CAS-retry loop — and, when enabled, its per-failure counters — is the
// measured path. A dedicated consumer goroutine keeps the ring from
// filling; it is the ring's only reader (single-consumer contract), so the
// enabled variant's plain consumer-side counters stay race-free.
func BenchmarkMetricsContention(b *testing.B) {
	for _, mode := range []struct {
		name   string
		enable bool
	}{{"MetricsOff", false}, {"MetricsOn", true}} {
		b.Run(mode.name, func(b *testing.B) {
			r, err := NewRing[uint64](1<<20, 1)
			if err != nil {
				b.Fatalf("NewShardedRing: %v", err)
			}
			if mode.enable {
				r.EnableMetrics()
			}
			stop := make(chan struct{})
			// Two drainers per GOMAXPROCS: a single drainer starves on
			// narrow machines (verified on a 2-core box — 2 RunParallel writers
			// crowd it below the write rate, the 1M ring legitimately fills,
			// and Write returns false mid-bench). One drainer per core only
			// matches the writers on a knife edge (drain-per-core is roughly
			// write-per-core, so a 50% share fills the ring at the margin —
			// also verified failing on the 2-core box). Two per core gives the
			// drain side clear headroom — the ring stays non-full on any
			// width, preserving the bench's shape (CAS contention, not the
			// full-reject path).
			for g := 0; g < 2*runtime.GOMAXPROCS(0); g++ {
				go func() {
					buf := make([]uint64, 0, 4096)
					for {
						select {
						case <-stop:
							return
						default:
						}
						if len(r.ReadBatchInto(buf, 4096)) == 0 {
							time.Sleep(50 * time.Microsecond)
						}
					}
				}()
			}
			var failed atomic.Bool
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				i := 0
				for pb.Next() {
					if !r.Write(0, uint64(i)) {
						failed.Store(true)
						return
					}
					i++
				}
			})
			b.StopTimer()
			close(stop)
			if failed.Load() {
				b.Fatal("Write failed on a non-full ring")
			}
		})
	}
}
