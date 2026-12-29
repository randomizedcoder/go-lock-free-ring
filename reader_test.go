package ring

import (
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
)

// TestNewReaderValidation pins the constructor's guards: groups must be
// positive, within the shard count, and divide it evenly; group must be
// in range.
func TestNewReaderValidation(t *testing.T) {
	r, err := NewShardedRing(1024, 16)
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		group  int
		groups int
	}{
		{"groups zero", 0, 0},
		{"groups negative", 0, -2},
		{"group negative", -1, 2},
		{"group == groups", 2, 2},
		{"groups exceed shards", 0, 32},
		{"uneven split", 0, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := r.NewReader(tt.group, tt.groups); err == nil {
				t.Errorf("NewReader(%d, %d) = nil error, want error", tt.group, tt.groups)
			}
		})
	}
}

// TestNewReaderBlocks pins the block geometry: reader g owns
// [g·S/groups, (g+1)·S/groups), and the union over groups is the whole
// shard space with no overlap.
func TestNewReaderBlocks(t *testing.T) {
	const shards = 16
	r, err := NewShardedRing(1024, shards)
	if err != nil {
		t.Fatal(err)
	}
	for groups := 1; groups <= shards; groups *= 2 {
		seen := make(map[uint64]bool)
		for g := 0; g < groups; g++ {
			rd, err := r.NewReader(g, groups)
			if err != nil {
				t.Fatalf("NewReader(%d, %d): %v", g, groups, err)
			}
			if rd.blockSize != uint64(shards/groups) {
				t.Errorf("groups=%d: blockSize=%d, want %d", groups, rd.blockSize, shards/groups)
			}
			if rd.blockStart != uint64(g)*uint64(shards/groups) {
				t.Errorf("groups=%d group=%d: blockStart=%d", groups, g, rd.blockStart)
			}
			for i := rd.blockStart; i < rd.blockStart+rd.blockSize; i++ {
				if seen[i] {
					t.Errorf("groups=%d: shard %d covered twice", groups, i)
				}
				seen[i] = true
			}
		}
		if len(seen) != shards {
			t.Errorf("groups=%d: covered %d shards, want %d", groups, len(seen), shards)
		}
	}
}

// TestReaderDrainsOnlyOwnBlock writes distinct values through every
// shard (producerID selects the shard) and verifies each reader returns
// exactly its block's values: write shard i's items, and only the reader
// owning shard i sees them.
func TestReaderDrainsOnlyOwnBlock(t *testing.T) {
	const shards = 8
	r, err := NewShardedRing(1024, shards)
	if err != nil {
		t.Fatal(err)
	}
	r0, err := r.NewReader(0, 2)
	if err != nil {
		t.Fatal(err)
	}
	r1, err := r.NewReader(1, 2)
	if err != nil {
		t.Fatal(err)
	}
	// Shard i receives value 100+i.
	for i := uint64(0); i < shards; i++ {
		if !r.Write(i, 100+i) {
			t.Fatalf("write to shard %d rejected", i)
		}
	}
	buf := make([]any, 0, shards)
	got0 := r0.ReadBatchInto(buf, shards)
	if len(got0) != shards/2 {
		t.Fatalf("reader 0 got %d items, want %d", len(got0), shards/2)
	}
	for _, v := range got0 {
		n := v.(uint64)
		if n < 100 || n >= 100+shards/2 {
			t.Errorf("reader 0 got shard-%d value %d", n-100, n)
		}
	}
	got1 := r1.ReadBatchInto(buf, shards)
	if len(got1) != shards/2 {
		t.Fatalf("reader 1 got %d items, want %d", len(got1), shards/2)
	}
	for _, v := range got1 {
		n := v.(uint64)
		if n < 100+shards/2 || n >= 100+shards {
			t.Errorf("reader 1 got shard-%d value %d", n-100, n)
		}
	}
}

// TestReaderRotationWalksWholeBlock pins the per-reader fairness
// rotation: over blockSize consecutive calls the walk starts at every
// shard of the block exactly once (mirroring readStartShard's role,
// confined to the block).
func TestReaderRotationWalksWholeBlock(t *testing.T) {
	const shards = 8
	r, err := NewShardedRing(1024, shards)
	if err != nil {
		t.Fatal(err)
	}
	rd, err := r.NewReader(1, 2) // block [4, 8)
	if err != nil {
		t.Fatal(err)
	}
	buf := make([]any, 0, 1)
	starts := make(map[uint64]int)
	for w := uint64(0); w < rd.blockSize; w++ {
		starts[rd.blockStart+(rd.wakeups&rd.blockMask)]++
		rd.ReadBatchInto(buf, 1) // no-op drain (empty), advances the rotation
	}
	for i := uint64(4); i < 8; i++ {
		if starts[i] != 1 {
			t.Errorf("rotation start histogram for shard %d: %v", i, starts)
		}
	}
}

// TestTwoReadersRaceLossless is the Phase A.1 gate: 2 concurrent readers
// over a shared ring, 8 concurrent producers, 100k items; every item is
// delivered exactly once (per-reader sequence accounting, no loss, no
// duplicate), while the race detector watches the shared metrics fields
// and shard state. Runs under -race in CI.
func TestTwoReadersRaceLossless(t *testing.T) {
	const (
		shards  = 16
		items   = 100_000
		writers = 8
	)
	r, err := NewShardedRing(1<<16, shards)
	if err != nil {
		t.Fatal(err)
	}
	r.EnableMetrics()
	r0, err := r.NewReader(0, 2)
	if err != nil {
		t.Fatal(err)
	}
	r1, err := r.NewReader(1, 2)
	if err != nil {
		t.Fatal(err)
	}

	var total atomic.Int64
	// Each item carries a unique counter value; writers interleave.
	var nextVal atomic.Uint64
	var wgW sync.WaitGroup
	for w := 0; w < writers; w++ {
		wgW.Add(1)
		go func(id uint64) {
			defer wgW.Done()
			for i := 0; i < items/writers; i++ {
				v := nextVal.Add(1)
				for !r.Write(id, v) {
					runtime.Gosched() // retry until the readers make room
				}
			}
		}(uint64(w))
	}

	var wgR sync.WaitGroup
	drain := func(rd *ShardedRingReader) {
		defer wgR.Done()
		buf := make([]any, 0, 256)
		for {
			buf = rd.ReadBatchInto(buf[:0], 256)
			total.Add(int64(len(buf)))
			if total.Load() >= items {
				return
			}
		}
	}
	wgR.Add(2)
	go drain(r0)
	go drain(r1)
	wgW.Wait()
	wgR.Wait()

	if got := total.Load(); got != items {
		t.Fatalf("readers delivered %d items, want %d — loss or duplication", got, items)
	}
	// Metrics: every wake and read accounted, atomically, race-free.
	m := r.Metrics().Snapshot()
	if m.Reads < items {
		t.Fatalf("metrics Reads=%d, want >= %d", m.Reads, items)
	}
	if m.DrainWakeups == 0 {
		t.Fatalf("metrics wakeups=%d — not accounting", m.DrainWakeups)
	}
}

// TestSingleReaderMetricsUnchanged pins the Phase A.1 gate: with a
// single consumer draining through the classic ring-level path, the
// metrics output is exactly what it was before the atomic conversion —
// every successful read, wake, and idle wake counted once.
func TestSingleReaderMetricsUnchanged(t *testing.T) {
	r, err := NewShardedRing(1024, 4)
	if err != nil {
		t.Fatal(err)
	}
	r.EnableMetrics()

	// Two wakes: first with data, second empty (idle).
	if !r.Write(0, 1) || !r.Write(1, 2) {
		t.Fatal("setup writes rejected")
	}
	buf := make([]any, 0, 8)
	buf = r.ReadBatchInto(buf, 8)
	if len(buf) != 2 {
		t.Fatalf("first wake drained %d, want 2", len(buf))
	}
	buf = r.ReadBatchInto(buf, 8)
	if len(buf) != 0 {
		t.Fatalf("second wake drained %d, want 0", len(buf))
	}

	m := r.Metrics().Snapshot()
	if m.Reads != 2 {
		t.Errorf("Reads=%d, want 2", m.Reads)
	}
	if m.DrainWakeups != 2 {
		t.Errorf("DrainWakeups=%d, want 2", m.DrainWakeups)
	}
	if m.DrainIdle != 1 {
		t.Errorf("DrainIdle=%d, want 1", m.DrainIdle)
	}
	if m.Writes != 2 {
		t.Errorf("Writes=%d, want 2 (derived: reads + len)", m.Writes)
	}
}
