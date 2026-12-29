package ring

import (
	"errors"
	"sync/atomic"
)

// Sentinel errors returned by NewShardedRing.
var (
	ErrNotPowerOfTwo = errors.New("numShards and totalCapacity must be powers of 2")
	ErrInvalidSize   = errors.New("totalCapacity must be greater than 0 and at least numShards")
)

// slot holds a value with its sequence number for safe concurrent access
type slot[T any] struct {
	seq   uint64 // Sequence number - matches position when data is ready
	value T
}

// shard is an independent lock-free ring buffer segment.
// Deliberately unexported (P6.4): every field is private, every method is
// private, and the only correct way to reach a shard is through Ring's
// producer/consumer methods — an exported Shard was API
// surface a user could hold but never meaningfully interact with.
type shard[T any] struct {
	buffer   []slot[T]
	size     uint64
	sizeMask uint64 // size-1: hot-path index masking instead of % (P3.1)
	writePos uint64 // Next position to claim for writing
	readPos  uint64 // Next position to read from

	// idx is this shard's index, set at construction; used only to
	// attribute metrics (s.rm → Metrics.shards[s.idx]).
	idx uint64
	// rm is the opt-in metrics container (nil unless EnableMetrics was
	// called; see metrics.go). Atomic so a contract-violating late enable
	// stays an undercount rather than a race: write failures batch in
	// locals and load rm once per call at exit (flushFailures), so the
	// un-failed success path never touches it (A4).
	rm atomic.Pointer[Metrics[T]]

	// Cache line sizing: padded to exactly 128 bytes so Go's 128-byte
	// size class places every shard allocation 64-byte aligned — the hot
	// header (writePos/readPos at offsets 40-56) can never straddle a
	// cache line. Measured neutral on hp5 (rotated A/B x10, benchstat):
	// a probe build with the pre-metrics write loop plus this padding
	// matched the baseline exactly, so alignment was exonerated as the
	// WriteContention regression's cause — that cost is the retry-loop
	// instrumentation itself (see write; same probe methodology as v1).
	// Kept as a defensive guarantee for future allocation patterns.
	_ [56]byte
}

// Ring is a sharded lock-free MPSC ring buffer storing values of type T.
// ShardedRing is the v1-compatible instantiation:
//
//	type ShardedRing = Ring[any]
//
// so every existing call site (NewShardedRing, Write, TryRead, ReadBatchInto,
// Writer, …) compiles and behaves identically; typed users instantiate
// Ring[MyType] directly (P6.3 decision record, documentation/api-decisions.md).
type Ring[T any] struct {
	shards         []*shard[T]
	numShards      uint64
	mask           uint64
	readStartShard uint64                     // Rotating start position for fair shard reading (single consumer, no atomic needed — see doc.go and reader.go)
	metrics        atomic.Pointer[Metrics[T]] // nil unless EnableMetrics (metrics.go)
}

// ShardedRing is the v1 API surface: the same generic ring instantiated
// with `any`. Being an alias (not a defined type), every v1 call site —
// NewShardedRing, Write, TryRead, ReadBatchInto, Writer — compiles and
// behaves identically against Ring[any].
type ShardedRing = Ring[any]

// NewRing creates a new sharded ring buffer storing values of type T.
// totalCapacity: total number of items the ring can hold across all shards;
// it must be a power of 2 (and at least numShards) — otherwise
// ErrNotPowerOfTwo/ErrInvalidSize. Requiring a power of 2 lets the hot paths
// index with pos & sizeMask instead of pos % size (P3.1; the divisibility
// contract from P1.4 is subsumed — a power-of-two totalCapacity with a
// power-of-two numShards is always divisible).
// numShards: number of shards (must be a power of 2)
func NewRing[T any](totalCapacity uint64, numShards uint64) (*Ring[T], error) {
	if !isPowerOfTwo(numShards) {
		return nil, ErrNotPowerOfTwo
	}

	if totalCapacity == 0 || totalCapacity < numShards {
		return nil, ErrInvalidSize
	}

	if !isPowerOfTwo(totalCapacity) {
		return nil, ErrNotPowerOfTwo
	}

	shardCapacity := totalCapacity / numShards

	shards := make([]*shard[T], numShards)
	for i := uint64(0); i < numShards; i++ {
		buffer := make([]slot[T], shardCapacity)
		// Initialize each slot's sequence to its index (marks as "empty/ready for write")
		for j := uint64(0); j < shardCapacity; j++ {
			buffer[j].seq = j
		}
		shards[i] = &shard[T]{
			buffer:   buffer,
			size:     shardCapacity,
			sizeMask: shardCapacity - 1,
			idx:      i,
		}
	}

	return &Ring[T]{
		shards:    shards,
		numShards: numShards,
		mask:      numShards - 1,
	}, nil
}

// NewShardedRing creates a ring storing `any` values — the v1 API surface.
// Every v1 call site compiles unchanged against this; prefer NewRing[T] in
// new code for compile-time type safety (see the P6.3 decision record).
func NewShardedRing(totalCapacity uint64, numShards uint64) (*Ring[any], error) {
	return NewRing[any](totalCapacity, numShards)
}

// isPowerOfTwo checks if n is a power of 2
func isPowerOfTwo(n uint64) bool {
	return n > 0 && (n&(n-1)) == 0
}

// selectShard returns the shard for a given producer ID
func (r *Ring[T]) selectShard(producerID uint64) *shard[T] {
	shardIdx := producerID & r.mask
	return r.shards[shardIdx]
}

// Write writes a value to the ring using the producer ID for shard selection
// Returns true on success, false if the selected shard is full (non-blocking)
func (r *Ring[T]) Write(producerID uint64, value T) bool {
	shard := r.selectShard(producerID)
	return shard.write(value)
}

// write writes a value to the shard (lock-free)
func (s *shard[T]) write(value T) bool {
	// Failure-path metrics are batched in locals and flushed once at exit
	// (flushFailures): with metrics off — the default — each failed attempt
	// costs one register increment instead of an atomic pointer load per
	// retry (see the v1 ring.go comment and design §8 row 1 for the
	// measured motivation; same fix, same contract).
	var stale, contended, casFail uint64
	for {
		// Full only when every claimed position is still unread. Checked BEFORE
		// the slot's seq: a stale writePos whose slot seq was already advanced by
		// the CAS winner used to be mistaken for a full ring (spurious false on a
		// non-full shard — FuzzConcurrentMPSC), and with a single-slot shard the
		// write's seq=pos+1 collides with the next position's availability token
		// (unread data silently overwritten — FuzzWriteDrain).
		pos := atomic.LoadUint64(&s.writePos)
		readPos := atomic.LoadUint64(&s.readPos)
		if pos < readPos {
			// Stale snapshot: the consumer already read past this pos — reload,
			// or pos-readPos would underflow and report a phantom full ring.
			stale++
			continue
		}
		if pos-readPos >= s.size {
			if stale|contended|casFail != 0 {
				s.flushFailures(stale, contended, casFail)
			}
			if m := s.rm.Load(); m != nil {
				m.fullRejected.Add(1)
			}
			return false
		}
		sl := &s.buffer[pos&s.sizeMask]

		// Check if slot is available for writing
		// Slot is available when seq == pos (initial or after consumer released it)
		seq := atomic.LoadUint64(&sl.seq)
		if seq != pos {
			// Not full (checked above) — another writer claimed pos while we
			// held a stale copy; reload and retry.
			contended++
			continue
		}

		// Try to claim this position using CAS
		// This ensures only ONE writer can claim any given position
		if !atomic.CompareAndSwapUint64(&s.writePos, pos, pos+1) {
			// Another writer claimed this position, retry
			casFail++
			continue
		}

		if stale|contended|casFail != 0 {
			s.flushFailures(stale, contended, casFail)
		}

		// Successfully claimed - now we have exclusive access to this slot
		// Write the value
		sl.value = value

		// Signal that this slot is ready by setting seq to pos+1
		atomic.StoreUint64(&sl.seq, pos+1)

		return true
	}
}

// flushFailures adds this call's batched failure counts to the shard's
// metrics — one atomic load per write call, and only when a failure
// actually occurred. Totals are exact at quiesce.
func (s *shard[T]) flushFailures(stale, contended, casFail uint64) {
	if stale == 0 && contended == 0 && casFail == 0 {
		return
	}
	if m := s.rm.Load(); m != nil {
		if stale > 0 {
			m.shards[s.idx].staleSnapshots.Add(stale)
		}
		if contended > 0 {
			m.shards[s.idx].slotContended.Add(contended)
		}
		if casFail > 0 {
			m.shards[s.idx].casFailures.Add(casFail)
		}
	}
}

// TryRead attempts to read one item from any shard
// Returns the value and true if an item was read, nil and false if all shards are empty
// Uses a rotating start position to ensure fair distribution across shards
//
// Single-consumer contract: must be called from exactly one goroutine (see doc.go).
func (r *Ring[T]) TryRead() (T, bool) {
	start := r.readStartShard
	r.readStartShard++
	for i := uint64(0); i < r.numShards; i++ {
		idx := (start + i) & r.mask
		if val, ok := r.shards[idx].tryRead(); ok {
			if m := r.metrics.Load(); m != nil {
				m.reads.Add(1)
			}
			return val, true
		}
	}
	var zero T
	return zero, false
}

// tryRead attempts to read one item from the shard
func (s *shard[T]) tryRead() (T, bool) {
	readPos := atomic.LoadUint64(&s.readPos)
	sl := &s.buffer[readPos&s.sizeMask]

	// Check if the slot has data ready (seq should be readPos+1 when written)
	seq := atomic.LoadUint64(&sl.seq)
	if seq != readPos+1 {
		var zero T
		return zero, false // Slot not ready yet
	}

	// Read the value
	value := sl.value

	// Clear the value (helps GC for pointer types)
	var zero T
	sl.value = zero

	// Mark slot as available for the next write at position readPos + size
	// The next write to this slot will be at position readPos + size
	atomic.StoreUint64(&sl.seq, readPos+s.size)

	// Advance read position
	atomic.StoreUint64(&s.readPos, readPos+1)

	return value, true
}

// ReadBatch reads up to maxItems from all shards in a round-robin fashion
// Returns a slice of items read (may be empty if ring is empty)
//
// Single-consumer contract: must be called from exactly one goroutine (see doc.go).
func (r *Ring[T]) ReadBatch(maxItems int) []T {
	result := make([]T, 0, maxItems)
	return r.ReadBatchInto(result, maxItems)
}

// ReadBatchInto reads up to maxItems into the provided slice (for zero-alloc operation)
// The slice is reset to length 0, then items are appended up to maxItems
// Returns the slice with items read (may be empty if ring is empty)
// Uses a rotating start position to ensure fair distribution across shards
//
// Single-consumer contract: must be called from exactly one goroutine (see doc.go).
//
// Usage with sync.Pool:
//
//	buf := pool.Get().([]any)[:0]
//	buf = ring.ReadBatchInto(buf, 100)
//	// process buf...
//	pool.Put(buf)
func (r *Ring[T]) ReadBatchInto(buf []T, maxItems int) []T {
	result := buf[:0]
	start := r.readStartShard
	r.readStartShard++

	// Round-robin through all shards starting from rotating position
	for i := uint64(0); i < r.numShards && len(result) < maxItems; i++ {
		idx := (start + i) & r.mask
		shard := r.shards[idx]
		for len(result) < maxItems {
			if val, ok := shard.tryRead(); ok {
				result = append(result, val)
			} else {
				break
			}
		}
	}

	if m := r.metrics.Load(); m != nil {
		m.drainWakeups.Add(1)
		m.reads.Add(uint64(len(result)))
		if len(result) == 0 {
			m.drainIdle.Add(1)
		}
	}
	return result
}

// Len returns the approximate total number of items in the ring
// Note: this is a snapshot and may not be perfectly accurate under concurrent access
// It counts claimed positions minus read positions (some may still be in-flight writes)
func (r *Ring[T]) Len() uint64 {
	var total uint64
	for _, shard := range r.shards {
		writePos := atomic.LoadUint64(&shard.writePos)
		readPos := atomic.LoadUint64(&shard.readPos)
		if writePos > readPos {
			total += writePos - readPos
		}
	}
	return total
}

// Cap returns the total capacity of the ring
func (r *Ring[T]) Cap() uint64 {
	if len(r.shards) == 0 {
		return 0
	}
	return r.shards[0].size * r.numShards
}

// NumShards returns the number of shards in the ring
func (r *Ring[T]) NumShards() uint64 {
	return r.numShards
}
