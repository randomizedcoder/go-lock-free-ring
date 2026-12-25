package ring

import "testing"

// The generic-core showcase (P6.3 decision record, documentation/api-decisions.md
// in the v1 tree): the same paired Write+TryRead loop against Ring[any]
// (the v1-compatible instantiation — parity is the claim) and against typed
// instantiations. Ring[*packet] removes the iface conversion on write and the
// type assertion on read; Ring[uint64] additionally removes boxing entirely.
//
// Methodology note: compare these only against each other within one process
// run (they share flags, CPU state and thermal drift); across runs use the
// interleaved paired-median protocol from the decision record.

type packet struct {
	_ [16]byte // size only: measures pointer-payload cost, contents unused
}

func benchmarkPair[T any](b *testing.B, r *Ring[T], mk func(int) T) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		r.Write(uint64(i), mk(i))
		r.TryRead()
	}
}

func BenchmarkGenericRing(b *testing.B) {
	b.Run("Ring[any]_ptr", func(b *testing.B) {
		r, err := NewShardedRing(1<<20, 8)
		if err != nil {
			b.Fatal(err)
		}
		benchmarkPair(b, r, func(_ int) any { return &packet{} })
	})
	b.Run("Ring[*packet]", func(b *testing.B) {
		r, err := NewRing[*packet](1<<20, 8)
		if err != nil {
			b.Fatal(err)
		}
		benchmarkPair(b, r, func(_ int) *packet { return &packet{} })
	})
	b.Run("Ring[any]_uint64", func(b *testing.B) {
		r, err := NewShardedRing(1<<20, 8)
		if err != nil {
			b.Fatal(err)
		}
		benchmarkPair(b, r, func(i int) any { return uint64(i) })
	})
	b.Run("Ring[uint64]", func(b *testing.B) {
		r, err := NewRing[uint64](1<<20, 8)
		if err != nil {
			b.Fatal(err)
		}
		benchmarkPair(b, r, func(i int) uint64 { return uint64(i) })
	})
}
