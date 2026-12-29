// external_api_test.go is the external-API suite from P6.4: it lives in
// package ring_test and exercises ONLY the exported surface, so it fails to
// compile if the package starts depending on internals in its public story,
// and it documents the intended usage shapes without white-box shortcuts.
package ring_test

import (
	"context"
	"sync"
	"testing"
	"time"

	ring "github.com/randomizedcoder/go-lock-free-ring"
)

// TestExternalAPICreation walks the constructor contract: valid powers of
// two succeed, invalid sizes fail with the documented errors.
func TestExternalAPICreation(t *testing.T) {
	r, err := ring.NewShardedRing(1024, 8)
	if err != nil {
		t.Fatalf("NewShardedRing(1024, 8) = %v, want nil", err)
	}
	if r.Cap() != 1024 {
		t.Errorf("Cap() = %d, want 1024", r.Cap())
	}
	if r.NumShards() != 8 {
		t.Errorf("NumShards() = %d, want 8", r.NumShards())
	}
	if got := r.Len(); got != 0 {
		t.Errorf("Len() on fresh ring = %d, want 0", got)
	}

	for _, tc := range []struct {
		total, shards uint64
		wantErr       error
	}{
		{24, 8, ring.ErrNotPowerOfTwo},   // totalCapacity not a power of two
		{1024, 6, ring.ErrNotPowerOfTwo}, // numShards not a power of two
		{0, 8, ring.ErrInvalidSize},      // zero capacity
		{4, 8, ring.ErrInvalidSize},      // capacity below numShards
	} {
		if _, err := ring.NewShardedRing(tc.total, tc.shards); err != tc.wantErr {
			t.Errorf("NewShardedRing(%d, %d) err = %v, want %v", tc.total, tc.shards, err, tc.wantErr)
		}
	}
}

// TestExternalAPIWriteRead exercises the producer/consumer pair end to end:
// writes from several goroutines, FIFO order per producer, batch drain.
func TestExternalAPIWriteRead(t *testing.T) {
	r, _ := ring.NewShardedRing(4096, 4)

	const producers = 8
	const perProducer = 100

	var wg sync.WaitGroup
	for p := 0; p < producers; p++ {
		wg.Add(1)
		go func(producerID uint64) {
			defer wg.Done()
			for i := 0; i < perProducer; i++ {
				// Non-blocking write; capacity is sized so it cannot fail,
				// and the drain below keeps up.
				if !r.Write(producerID, testItem{producer: producerID, seq: i}) {
					t.Errorf("Write(%d, %d) = false, want true", producerID, i)
					return
				}
			}
		}(uint64(p))
	}
	wg.Wait()

	if got := r.Len(); got != producers*perProducer {
		t.Errorf("Len() = %d, want %d", got, producers*perProducer)
	}

	// Drain: total must match; per-producer order must be preserved.
	seen := make(map[uint64][]int)
	buf := make([]any, 0, 256)
	for {
		buf = r.ReadBatchInto(buf[:0], 256)
		if len(buf) == 0 {
			break
		}
		for _, v := range buf {
			seen[v.(testItem).producer] = append(seen[v.(testItem).producer], v.(testItem).seq)
		}
	}
	if len(seen) != producers {
		t.Fatalf("drained from %d producers, want %d", len(seen), producers)
	}
	for producerID, seqs := range seen {
		if len(seqs) != perProducer {
			t.Errorf("producer %d: %d items, want %d", producerID, len(seqs), perProducer)
		}
		for i, seq := range seqs {
			if seq != i {
				t.Errorf("producer %d: out of order at %d: %d", producerID, i, seq)
			}
		}
	}
}

// testItem is the value shape the harness uses: a small struct with a
// producer ID and a sequence number.
type testItem struct {
	producer uint64
	seq      int
}

// TestExternalAPIBackoffAndContext covers the three write modes:
// non-blocking, blocking-with-budget, and context-bounded.
func TestExternalAPIBackoffAndContext(t *testing.T) {
	r, _ := ring.NewShardedRing(16, 1) // one 16-slot shard

	// Fill.
	for i := 0; i < 16; i++ {
		if !r.Write(0, i) {
			t.Fatalf("fill Write(%d) = false", i)
		}
	}

	// Non-blocking write on a full shard fails.
	if r.Write(0, "overflow") {
		t.Error("Write on full shard = true, want false")
	}

	// WriteWithBackoff gives up after its budget.
	cfg := ring.WriteConfig{
		MaxRetries:      2,
		BackoffDuration: 50 * time.Microsecond,
		MaxBackoffs:     4,
	}
	if r.WriteWithBackoff(0, "overflow", cfg) {
		t.Error("WriteWithBackoff on persistently full shard = true, want false")
	}

	// The context variant escapes an unlimited budget.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	start := time.Now()
	if r.WriteWithBackoffContext(ctx, 0, "overflow", ring.WriteConfig{MaxRetries: 2}) {
		t.Error("WriteWithBackoffContext on full shard with expiring ctx = true, want false")
	}
	if time.Since(start) > time.Second {
		t.Errorf("cancellation took %v, ctx budget was 20ms", time.Since(start))
	}

	// Drain, then every mode succeeds.
	n := 0
	for {
		if _, ok := r.TryRead(); !ok {
			break
		}
		n++
	}
	if n != 16 {
		t.Fatalf("drained %d, want 16", n)
	}
	if !r.WriteWithBackoffContext(context.Background(), 0, "ok", ring.WriteConfig{}) {
		t.Error("WriteWithBackoffContext after drain = false, want true")
	}
}

// TestExternalAPIWriterAndConfigs covers the Writer (strategy resolved once,
// reusable, resettable) and that every documented config preset is usable.
func TestExternalAPIWriterAndConfigs(t *testing.T) {
	r, _ := ring.NewShardedRing(256, 4)

	configs := []struct {
		name   string
		config ring.WriteConfig
	}{
		{"DefaultWriteConfig", ring.DefaultWriteConfig()},
		{"HighThroughputConfig", ring.HighThroughputConfig()},
		{"LowLatencyConfig", ring.LowLatencyConfig()},
		{"CPUFriendlyConfig", ring.CPUFriendlyConfig()},
		{"BurstyTrafficConfig", ring.BurstyTrafficConfig()},
		{"LegacySleepConfig", ring.LegacySleepConfig()},
	}
	for _, tc := range configs {
		if tc.config.Strategy.String() == "Unknown" {
			t.Errorf("%s: Strategy %d has no String()", tc.name, tc.config.Strategy)
		}
	}

	w := ring.NewWriter(r, 42, ring.DefaultWriteConfig())
	if !w.Write("one") || !w.Write("two") {
		t.Error("Writer.Write = false on a ring with space")
	}
	w.Reset() // state reset must not lose data already in the ring
	if got := r.Len(); got != 2 {
		t.Errorf("Len() after Reset = %d, want 2", got)
	}

	var drained []any
	for {
		v, ok := r.TryRead()
		if !ok {
			break
		}
		drained = append(drained, v)
	}
	if len(drained) != 2 || drained[0] != "one" || drained[1] != "two" {
		t.Errorf("drained %v, want [one two]", drained)
	}
}

// TestExternalAPIReadBatchEmpty verifies the documented empty-ring behavior:
// ReadBatch returns an empty (non-nil) slice, ReadBatchInto the buffer reset.
func TestExternalAPIReadBatchEmpty(t *testing.T) {
	r, _ := ring.NewShardedRing(64, 4)

	got := r.ReadBatch(8)
	if got == nil || len(got) != 0 {
		t.Errorf("ReadBatch on empty ring = %v (len %d), want empty non-nil", got, len(got))
	}

	buf := make([]any, 0, 4)
	buf = r.ReadBatchInto(buf, 4)
	if len(buf) != 0 {
		t.Errorf("ReadBatchInto on empty ring len = %d, want 0", len(buf))
	}
}

// TestExternalAPIReaderFanout covers the ShardedRingReader fan-out from
// its public surface only: constructor validation, disjoint contiguous
// blocks, and a two-reader drain that delivers every item exactly once.
func TestExternalAPIReaderFanout(t *testing.T) {
	r, err := ring.NewShardedRing(1024, 8)
	if err != nil {
		t.Fatalf("NewShardedRing(1024, 8) = %v, want nil", err)
	}
	if _, err := r.NewReader(0, 3); err == nil {
		t.Error("NewReader(0, 3) = nil error, want uneven-split error (3 does not divide 8)")
	}
	if _, err := r.NewReader(2, 2); err == nil {
		t.Error("NewReader(2, 2) = nil error, want out-of-range error")
	}
	r0, err := r.NewReader(0, 2)
	if err != nil {
		t.Fatalf("NewReader(0, 2) = %v, want nil", err)
	}
	r1, err := r.NewReader(1, 2)
	if err != nil {
		t.Fatalf("NewReader(1, 2) = %v, want nil", err)
	}

	// Shard i (producerID i mod 8) receives value i; the lower four
	// shards belong to r0, the upper four to r1.
	for i := uint64(0); i < 8; i++ {
		if !r.Write(i, i) {
			t.Fatalf("Write(%d, %d) = false, want true", i, i)
		}
	}
	got0 := r0.ReadBatch(8)
	if len(got0) != 4 {
		t.Fatalf("reader 0 ReadBatch = %d items, want 4", len(got0))
	}
	for _, v := range got0 {
		if n := v.(uint64); n >= 4 {
			t.Errorf("reader 0 got value %d from shard %d, want a lower-half shard", n, n)
		}
	}
	got1 := r1.ReadBatch(8)
	if len(got1) != 4 {
		t.Fatalf("reader 1 ReadBatch = %d items, want 4", len(got1))
	}
	for _, v := range got1 {
		if n := v.(uint64); n < 4 {
			t.Errorf("reader 1 got value %d from shard %d, want an upper-half shard", n, n)
		}
	}
	// Both blocks now empty: an idle wake is a valid, observable state.
	if items := r0.ReadBatch(8); len(items) != 0 {
		t.Errorf("reader 0 idle ReadBatch = %d items, want 0", len(items))
	}
}
