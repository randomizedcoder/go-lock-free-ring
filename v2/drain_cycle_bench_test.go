package ring

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// D.1 paired drain benches — PLAN-PERFORMANCE-NEXT.md Phase D. This is
// the v2 mirror of the root module's drain_cycle_bench_test.go: identical
// shape, identical pacing, so the variants compare within one machine
// class and one process run (paired across runs; the same methodology
// note as generics_bench_test.go).
//
// Variants: Ring[any] is the v1-compatible instantiation (the generic
// core with interface boxing — the parity point), Ring[*drainBenchPacket]
// is the typed instantiation (no interface conversion on write, no type
// assertion on read — the deployment shape cmd/ring uses).
//
// ProduceDrainCycle (micro): per op, 1000 Writes spread over 16 shards
// plus one ReadBatchInto(1000) draining them; ns/op ÷ 1000 is the
// per-item produce+drain cost.
//
// ConsumerCell16p5ms (macro): the consumer suite's 5 ms cadence cell —
// 16 producers × 100 Mb/s (1600 Mb/s offered, packet interval 116000 ns),
// consumer wakes every 5 ms and drains up to 1000 items (capacity
// 2320 Mb/s). One iteration = one 10 s cell; run with -benchtime=1x.
// Producers use the data-generator's absolute-target busy-wait pacer
// (the sub-millisecond path of DataGenerator.waitHighRate,
// data-generator/data-generator.go in the v1 tree) replicated verbatim,
// and write through a minimal writeWithSleepBackoff replica (10 attempts,
// 10 ms sleeps, 100 rounds — see d1WriteBackoff), so both modules share
// identical pacing and identical full-ring behavior.

const (
	d1IntervalNanos = 116000 // 1e9 / (100e6 / (1450*8)) — 8620.69 pps
	d1PacketBits    = 1450 * 8
	d1Producers     = 16
	d1Shards        = 16
	d1RingSize      = 2048 // CalculateRingSize(16p,100Mb,5ms): total 2048, floor 128×16
	d1CellDuration  = 10 * time.Second
)

type drainBenchPacket struct{ seq uint64 }

func benchmarkProduceDrainCycle[T any](b *testing.B, r *Ring[T], mk func(int) T) {
	vals := make([]T, 1000)
	for j := range vals {
		vals[j] = mk(j)
	}
	buf := make([]T, 1000)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for j := range vals {
			if !r.Write(uint64(j), vals[j]) {
				b.Fatal("write rejected in cycle bench")
			}
		}
		buf = r.ReadBatchInto(buf, 1000)
	}
}

func BenchmarkProduceDrainCycle(b *testing.B) {
	b.Run("Ring-any", func(b *testing.B) {
		r, err := NewShardedRing(8192, d1Shards)
		if err != nil {
			b.Fatal(err)
		}
		benchmarkProduceDrainCycle(b, r, func(j int) any { return &drainBenchPacket{seq: uint64(j)} })
	})
	b.Run("Ring-ptr", func(b *testing.B) {
		r, err := NewRing[*drainBenchPacket](8192, d1Shards)
		if err != nil {
			b.Fatal(err)
		}
		benchmarkProduceDrainCycle(b, r, func(j int) *drainBenchPacket {
			return &drainBenchPacket{seq: uint64(j)}
		})
	})
}

// d1WriteBackoff replicates writeWithSleepBackoff (strategies.go in
// the v1 tree) via the public API: up to MaxRetries (10) immediate
// attempts, then Sleep(BackoffDuration = 10 ms, the cmd/ring default),
// for up to MaxBackoffs (100) rounds before dropping — the harness's
// pressure valve: a full ring makes writers sleep, not spin.
func d1WriteBackoff[T any](r *Ring[T], id uint64, pkt T,
	deadline time.Time, drops *atomic.Uint64) {
	for backoffs := 0; ; backoffs++ {
		for retry := 0; retry < 10; retry++ {
			if r.Write(id, pkt) {
				return
			}
		}
		if backoffs >= 100 || time.Now().After(deadline) {
			drops.Add(1)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// d1PaceProducer waits for packet n at start+n×intervalNanos (absolute
// target) using the sub-ms pure busy-wait from waitHighRate, then writes
// with the SleepBackoff replica. Cancellation is checked every 1000
// busy-wait iterations.
func d1PaceProducer[T any](r *Ring[T], id uint64, mk func() T,
	start, deadline time.Time, drops *atomic.Uint64, wg *sync.WaitGroup) {
	defer wg.Done()
	pkt := mk()
	count := int64(0)
	checks := 0
	for {
		target := start.UnixNano() + count*d1IntervalNanos
		count++
		for time.Now().UnixNano() < target {
			checks++
			if checks >= 1000 {
				checks = 0
				if time.Now().After(deadline) {
					return
				}
			}
		}
		if time.Now().After(deadline) {
			return
		}
		d1WriteBackoff(r, id, pkt, deadline, drops)
	}
}

// runConsumerCell runs one 10 s cell and returns the sustained drain
// rate and the producer drop count.
func runConsumerCell[T any](r *Ring[T], mk func() T) (mbps float64, drops uint64) {
	var dropCount atomic.Uint64
	var wg sync.WaitGroup
	start := time.Now()
	deadline := start.Add(d1CellDuration)
	for p := 0; p < d1Producers; p++ {
		wg.Add(1)
		go d1PaceProducer(r, uint64(p), mk, start, deadline, &dropCount, &wg)
	}
	buf := make([]T, 1000)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	var drained uint64
	for range ticker.C {
		buf = r.ReadBatchInto(buf, 1000)
		drained += uint64(len(buf))
		if time.Now().After(deadline) {
			break
		}
	}
	wg.Wait()
	mbps = float64(drained) * float64(d1PacketBits) / 1e6 / d1CellDuration.Seconds()
	return mbps, dropCount.Load()
}

func BenchmarkConsumerCell16p5ms(b *testing.B) {
	b.Run("Ring-any", func(b *testing.B) {
		r, err := NewShardedRing(d1RingSize, d1Shards)
		if err != nil {
			b.Fatal(err)
		}
		benchmarkCell(b, r, func() any { return &drainBenchPacket{} })
	})
	b.Run("Ring-ptr", func(b *testing.B) {
		r, err := NewRing[*drainBenchPacket](d1RingSize, d1Shards)
		if err != nil {
			b.Fatal(err)
		}
		benchmarkCell(b, r, func() *drainBenchPacket { return &drainBenchPacket{} })
	})
}

func benchmarkCell[T any](b *testing.B, r *Ring[T], mk func() T) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		mbps, drops := runConsumerCell(r, mk)
		b.ReportMetric(mbps, "Mb/s")
		b.ReportMetric(float64(drops), "drops")
	}
}
