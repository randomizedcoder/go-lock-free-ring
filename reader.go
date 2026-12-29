package ring

import "fmt"

// ShardedRingReader drains a contiguous block of shards of a ShardedRing,
// extending the single-consumer model to N consumers: the ring's shards
// are partitioned into `groups` contiguous blocks, and reader g of
// groups owns block g — [g·S/groups, (g+1)·S/groups). Because blocks are
// disjoint, each shard's readPos is advanced by exactly one reader
// goroutine, so the per-shard tryRead path stays lock-free and
// race-free without any change to it.
//
// Contract: each ShardedRingReader must be used from exactly one
// goroutine (the same single-consumer contract as the ring-level
// methods), and while readers are active the ring-level consumer
// methods (TryRead, ReadBatch, ReadBatchInto) must not be called — they
// walk every shard and would race the readers' blocks. Producers are
// unrestricted.
//
// Fairness: the ring-level methods rotate readStartShard across all
// shards; a reader rotates its walk start within its own block the same
// way (one plain rotation counter per reader — single goroutine).
type ShardedRingReader struct {
	r          *ShardedRing
	blockStart uint64
	blockSize  uint64
	blockMask  uint64
	wakeups    uint64 // rotation state; plain: one goroutine per reader
}

// NewReader returns the reader for `group` of `groups` — the contiguous
// shard block [group·S/groups, (group+1)·S/groups), where S is the
// ring's shard count. groups must divide S exactly (both are powers of
// two in practice, so blocks are even); group is in [0, groups).
//
// The typical fan-out shape is one reader per goroutine, all created
// with the same groups value:
//
//	r0, _ := ring.NewReader(0, 2)
//	r1, _ := ring.NewReader(1, 2)
//	// r0 owns the lower half of the shards, r1 the upper half.
func (r *ShardedRing) NewReader(group, groups int) (*ShardedRingReader, error) {
	if groups < 1 {
		return nil, fmt.Errorf("ring: NewReader groups must be >= 1, got %d", groups)
	}
	if group < 0 || group >= groups {
		return nil, fmt.Errorf("ring: NewReader group %d out of range [0, %d)", group, groups)
	}
	if uint64(groups) > r.numShards {
		return nil, fmt.Errorf("ring: NewReader groups %d exceeds shard count %d", groups, r.numShards)
	}
	if r.numShards%uint64(groups) != 0 {
		return nil, fmt.Errorf("ring: NewReader groups %d does not divide shard count %d evenly", groups, r.numShards)
	}
	blockSize := r.numShards / uint64(groups)
	return &ShardedRingReader{
		r:          r,
		blockStart: uint64(group) * blockSize,
		blockSize:  blockSize,
		blockMask:  blockSize - 1,
	}, nil
}

// ReadBatch reads up to maxItems from this reader's shard block.
// Returns a slice of items read (may be empty if the block is empty).
//
// Single-consumer contract: must be called from exactly one goroutine
// per ShardedRingReader (see doc.go).
func (rr *ShardedRingReader) ReadBatch(maxItems int) []any {
	result := make([]any, 0, maxItems)
	return rr.ReadBatchInto(result, maxItems)
}

// ReadBatchInto reads up to maxItems into the provided slice from this
// reader's shard block (for zero-alloc operation). The slice is reset
// to length 0, then items are appended up to maxItems. Returns the
// slice with items read (may be empty if the block is empty).
//
// The walk starts at a position that rotates within the block on every
// call, mirroring the ring-level ReadBatchInto rotation but confined to
// the reader's own shards.
//
// Single-consumer contract: must be called from exactly one goroutine
// per ShardedRingReader (see doc.go).
//
// Usage with sync.Pool:
//
//	buf := pool.Get().([]any)[:0]
//	buf = reader.ReadBatchInto(buf, 100)
//	// process buf...
//	pool.Put(buf)
func (rr *ShardedRingReader) ReadBatchInto(buf []any, maxItems int) []any {
	result := buf[:0]
	rel := rr.wakeups & rr.blockMask
	rr.wakeups++
	for i := uint64(0); i < rr.blockSize && len(result) < maxItems; i++ {
		idx := rr.blockStart + ((rel + i) & rr.blockMask)
		shard := rr.r.shards[idx]
		for len(result) < maxItems {
			if val, ok := shard.tryRead(); ok {
				result = append(result, val)
			} else {
				break
			}
		}
	}
	if m := rr.r.metrics.Load(); m != nil {
		m.drainWakeups.Add(1)
		m.reads.Add(uint64(len(result)))
		if len(result) == 0 {
			m.drainIdle.Add(1)
		}
	}
	return result
}
