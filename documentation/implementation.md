# Implementation Deep Dive

How the `go-lock-free-ring` library works internally: data structures, the
per-slot CAS protocol, memory-management integration, synchronization
summary, design trade-offs, and the implementation challenge log. For the
user-facing API, strategies, and configuration guidance, see the
[README](../README.md); for the generics-vs-`any` evaluation that kept the
current API, see [api-decisions.md](api-decisions.md).

---

## Data Structures

### Slot Structure

Each slot holds a value with a sequence number for race-free concurrent access:

```go
type slot struct {
    seq   uint64  // Sequence number - signals when data is ready
    value any     // The stored value
}
```

The sequence number enables lock-free synchronization:
- **Initial state**: `seq = slotIndex` (slot is available for writing at position `slotIndex`)
- **After write**: `seq = writePos + 1` (signals data is ready for reading)
- **After read**: `seq = readPos + size` (marks slot available for next write cycle)

### Shard Structure

Each shard is an independent lock-free ring buffer (the type is unexported —
`ShardedRing` owns its shards; there is no legitimate user interaction with one —
P6.4):

```go
type shard struct {
    buffer   []slot   // circular buffer with per-slot sequence numbers
    size     uint64   // capacity of this shard (power of 2)
    sizeMask uint64   // size-1: hot-path index masking instead of % (P3.1)
    writePos uint64   // atomic: next position to claim for writing
    readPos  uint64   // atomic: next position to read from
    //_        [40]byte // cache line padding to prevent false sharing
}
```

**Cache Line Padding**: The padding field helps prevent false sharing between shards. The optimal padding size depends on:

1. **Cache line size**: Typically 64 bytes on modern x86/ARM CPUs
2. **Struct layout**: The shard fields before padding total 48 bytes:
   - `buffer []slot` = 24 bytes (slice header: pointer + len + cap)
   - `size uint64` = 8 bytes
   - `writePos uint64` = 8 bytes
   - `readPos uint64` = 8 bytes
3. **Allocation pattern**: Since `[]*shard` uses pointers, each shard is heap-allocated separately

**Determining optimal padding**: Run `go test -bench=ShardPadding` to benchmark different sizes. The current 40-byte padding results in 88-byte total struct size. Benchmarks show performance is relatively stable across padding sizes (0-56 bytes) because heap allocation naturally spreads shards across cache lines.

### ShardedRing Structure

The main ring structure manages multiple shards:

```go
type ShardedRing struct {
    shards         []*shard // array of shard pointers
    numShards      uint64   // number of shards (must be power of 2 — enforced)
    mask           uint64   // numShards - 1, for fast modulo via bitwise AND
    readStartShard uint64   // rotating start position for fair shard reading
                           // (single consumer, no atomic needed)
}
```

## Implementation Details

### Per-Slot Sequence Numbers (Race-Free Design)

The implementation uses per-slot sequence numbers to ensure race-free operation without global serialization. This design is inspired by the LMAX Disruptor pattern.

**Why per-slot sequences?** A naive implementation might use a global "committed" counter, but this creates a serialization bottleneck where producers must commit in order. Per-slot sequences allow independent commits:

| Approach | Concurrent Write Performance |
|----------|------------------------------|
| Global committed counter | 11,000,000+ ns/op (500,000x slower!) |
| Per-slot sequence (CAS-based) | ~32 ns/op ✓ |

*Note: An earlier Add-based implementation achieved ~24 ns/op but had a data race under
extreme contention. The current CAS-based approach trades ~8 ns for correctness.*

### Write Operation (Lock-Free with CAS)

```go
func (s *shard) write(value any) bool {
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
			continue
		}
		if pos-readPos >= s.size {
			return false
		}
		sl := &s.buffer[pos&s.sizeMask]

		// Check if slot is available for writing
		// Slot is available when seq == pos (initial or after consumer released it)
		seq := atomic.LoadUint64(&sl.seq)
		if seq != pos {
			// Not full (checked above) — another writer claimed pos while we
			// held a stale copy; reload and retry.
			continue
		}

		// Try to claim this position using CAS
		// This ensures only ONE writer can claim any given position
		if !atomic.CompareAndSwapUint64(&s.writePos, pos, pos+1) {
			// Another writer claimed this position, retry
			continue
		}

		// Successfully claimed - now we have exclusive access to this slot
		// Write the value
		sl.value = value

		// Signal that this slot is ready by setting seq to pos+1
		atomic.StoreUint64(&sl.seq, pos+1)

		return true
	}
}
```

**Key Points**:
- **CAS loop** ensures only one writer claims each position (race-free under high contention)
- Slot availability is checked via sequence number, not global counter
- Each producer can commit independently (no waiting for others)
- The sequence update signals to the consumer that data is ready

> **Design Note**: An earlier implementation used `atomic.AddUint64` to claim positions with
> decrement-on-failure for "unclaiming". This was ~25% faster in microbenchmarks but had a
> **data race** under extreme contention (16+ producers at high rates). The CAS approach
> trades ~8 ns/op for correctness. See benchmark results below.

### Read Operation (Single Consumer)

```go
func (s *shard) tryRead() (any, bool) {
	readPos := atomic.LoadUint64(&s.readPos)
	sl := &s.buffer[readPos&s.sizeMask]

	// Check if the slot has data ready (seq should be readPos+1 when written)
	seq := atomic.LoadUint64(&sl.seq)
	if seq != readPos+1 {
		return nil, false // Slot not ready yet
	}

	// Read the value
	value := sl.value

	// Clear the value (helps GC for pointer types)
	sl.value = nil

	// Mark slot as available for the next write at position readPos + size
	// The next write to this slot will be at position readPos + size
	atomic.StoreUint64(&sl.seq, readPos+s.size)

	// Advance read position
	atomic.StoreUint64(&s.readPos, readPos+1)

	return value, true
}
```

**Key Points**:
- Sequence check ensures data is fully written before reading
- Clearing `sl.value = nil` helps the garbage collector
- Setting `seq = readPos + size` marks the slot available for the next write at that position
- All operations on shared state use atomics for race-free access

### Shard Selection

Producers are distributed across shards using a hash function:

```go
func (r *ShardedRing) selectShard(producerID uint64) *shard {
    // Fast modulo for power-of-2 shard counts
    shardIdx := producerID & r.mask
    return r.shards[shardIdx]
}
```

Alternative selection strategies:
- **Round-robin per producer**: Each producer maintains its own counter and cycles through shards
- **Random selection**: `nextRandom() & r.mask` — a crypto/rand-seeded splitmix64 stream (`random.go`), race-free and ~2ns/call — for load balancing
- **Thread affinity**: Use goroutine ID (if available) for cache locality

### Consumer Polling Loop

The consumer iterates through all shards — starting from a rotating start position, so
no shard is starved by a single busy one — to collect available data. This is the shipped
`ReadBatchInto`, which also reuses the caller's buffer (pair it with a `sync.Pool` on the
consumer side, as the benchmarks do):

```go
func (r *ShardedRing) ReadBatchInto(buf []any, maxItems int) []any {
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

    return result
}
```

`ReadBatch(maxItems)` is the same loop allocating its own slice; prefer `ReadBatchInto` on
hot paths. Note `readStartShard` is plain (non-atomic): the consumer methods must be called
from exactly one goroutine — the ring is MPSC.

## Memory Management Integration

The ring library is designed to work with `sync.Pool` for efficient memory reuse:

> **⚠️ Important: Use Pointer Types for Zero-Allocation**
>
> Always store **pointer types** (e.g., `*Packet`) in the ring, not value types (e.g., `int`, `string`).
> Storing value types in an `any` interface causes **boxing allocations** on every write.
> With pointer types, the ring achieves true zero-allocation steady-state operation.
>
> ```go
> // ❌ Bad: causes boxing allocation on every Write
> ring.Write(id, 42)
> ring.Write(id, "hello")
>
> // ✅ Good: no allocation (pointer already on heap)
> ring.Write(id, &myPacket)
> ring.Write(id, pooledBuffer)
> ```

### Producer Side

```go
// Get buffer from pool
buf := bufPool.Get().([]byte)

// Create packet with pooled buffer
pkt := &packet{
    sequence: nextSeq,
    data:     &buf,
}

// Write to ring
ring.Write(producerID, pkt)
```

### Consumer Side

```go
// Read from ring
items := ring.ReadBatch(1000)

for _, item := range items {
    pkt := item.(*packet)

    // Process packet...

    // Return buffer to pool when done
    bufPool.Put(*pkt.data)
}
```

## Synchronization Strategy Summary

| Operation | Synchronization | Reason |
|-----------|-----------------|--------|
| Write (claim slot) | `atomic.CompareAndSwapUint64` on shard `writePos` | Multiple producers compete for slots; the CAS winner owns the slot, the loser retries |
| Write (publish value) | plain store, then `atomic.StoreUint64` on slot `seq` | The value goes to the producer's own claimed slot; the `seq` store publishes it |
| Read (check availability) | `atomic.LoadUint64` on `writePos`/`readPos`/`seq` | See latest producer progress |
| Read (load value) | None | Single consumer, no competition |
| Read (advance readPos) | `atomic.StoreUint64` | Single consumer owns `readPos` |

## Design Trade-offs

### Advantages

1. **Lock-Free**: No mutex contention, predictable latency
2. **Sharded**: Reduces CAS contention among producers proportionally to shard count
3. **Cache-Friendly**: Padding prevents false sharing between shards
4. **Simple Consumer**: Single-threaded consumer requires no synchronization on reads
5. **Memory-Efficient**: Works with `sync.Pool` for zero-allocation steady-state operation

### Limitations

1. **Consumer Polling Overhead**: Consumer must check all shards, latency increases with shard count
2. **Uneven Load**: Some shards may fill faster than others depending on producer distribution
3. **Single Consumer Only**: Design does not extend to multiple consumers without additional synchronization
4. **Ordering**: Global ordering is not preserved; only per-shard ordering is maintained

## Implementation Challenges and Solutions

### Challenge 1: Concurrent Producer-Consumer Test Design

**Problem**: Tests with multiple producer goroutines and a consumer goroutine would fail or hang. Initial hypothesis was Go scheduler starvation, but investigation revealed the actual causes.

**What Wasn't The Problem - Go Scheduling**:

Initial suspicion was that Go's cooperative scheduling prevented the consumer from running. However, testing confirmed this is **not** the issue:
- Go 1.14+ has **asynchronous preemption** - tight loops ARE preempted via signals
- With GOMAXPROCS=24 and only 5 goroutines, there are plenty of OS threads
- A test with 4 spinning producers + 1 consumer confirmed the consumer runs fine

```
GOMAXPROCS: 24, NumCPU: 24
Consumer ran! Counter: 6612569  // Consumer ran while producers spun 6.6M times
```

**The Actual Problems**:

1. **Livelock Under Contention**: With a tiny ring (256 items) and aggressive producers, the system becomes contention-bound. All producers compete on atomic operations, and even though everyone is running, throughput collapses.

2. **Ineffective Backoff**: Empty busy-loops like `for j := 0; j < 100; j++ {}` get optimized away by the compiler, providing no actual delay.

3. **Test Parameter Mismatch**: 4 producers × 10,000 items = 40,000 items through a 256-item ring with batch reads of 100. The math doesn't work well.

**C++ vs Go - When It Does Matter**:

While not the issue here, Go vs C++ scheduling differences can matter in other scenarios:
- **Pre-Go 1.14**: No async preemption, tight loops could block forever
- **CGO calls**: CGO calls can block the OS thread
- **Very high goroutine counts**: Scheduling overhead with millions of goroutines

**Solution in Tests**:
1. **Large ring tests**: Ring large enough that it never fills, testing pure concurrency
2. **Small ring tests**: Single-goroutine alternating write/read pattern with timeout, avoiding multi-goroutine coordination complexity

**Production Recommendation**: The ring's `Write()` returns `false` when full (non-blocking). Don't spin-wait:
```go
if !ring.Write(id, value) {
    // Option A: Drop the packet (acceptable for some use cases)
    // Option B: Use a bounded retry with backoff
    // Option C: Signal backpressure to upstream
}
```

### Challenge 2: Memory Allocations in Batch Reading

**Problem**: The `ReadBatch()` method allocates a new slice on every call, and storing value types (like `int`) in `[]any` causes boxing allocations.

**Solution**:
1. Added `ReadBatchInto(buf []any, maxItems int)` method that accepts a pre-allocated slice, enabling zero-allocation batch reads when used with `sync.Pool`.
2. Users should store pointer types (e.g., `*Packet`) instead of value types to avoid boxing allocations.

**Benchmark Results**:
| Batch Size | Standard | With sync.Pool | Improvement |
|------------|----------|----------------|-------------|
| 100 items | 2,602 ns, 68 allocs | 1,011 ns, 1 alloc | 2.6x faster, 68x fewer allocs |
| 1000 items | 28,257 ns, 876 allocs | 9,426 ns, 1 alloc | 3x faster, 876x fewer allocs |

### Challenge 3: False Sharing Between Shards

**Problem**: When multiple CPU cores access adjacent memory locations, cache line invalidation can cause significant performance degradation (false sharing). Modern CPUs load memory in 64-byte cache lines. If two cores write to different variables on the same cache line, they constantly invalidate each other's cache.

**Investigation**: The `BenchmarkFalseSharing` tests demonstrate that false sharing CAN cause 1.8x to 4.4x slowdown when variables are adjacent:

| Configuration | ns/op | Impact |
|--------------|-------|--------|
| Adjacent counters (same cache line) | 8.81 | baseline |
| Separated counters (64-byte gap) | 4.88 | **1.8x faster** |

**However**, `BenchmarkShardPadding` shows that for our `[]*shard` design, **padding has minimal impact**:

| Padding Size | Total Struct Size | ns/op |
|--------------|------------------|-------|
| 0 bytes | 88 bytes | 1.17 |
| 16 bytes | 104 bytes | 1.12 |
| 32 bytes | 120 bytes | 1.07 |
| 40 bytes | 128 bytes | 1.10 |
| 56 bytes | 144 bytes | 1.04 |

**Why padding doesn't help much here:**
1. `[]*shard` uses pointers, so each shard is heap-allocated separately
2. Go's allocator naturally spreads allocations across memory
3. Producer/consumer access different slots within a shard, not adjacent shards

**Decision**: Padding is commented out by default to save memory. Uncomment the `_ [40]byte` field if:
- Using contiguous shard allocation
- Targeting platforms with different allocator behavior
- Running `make bench-padding` shows improvement on your hardware

### Challenge 4: Benchmark Test Naming

**Problem**: Using character arithmetic for benchmark names (e.g., `string(rune('0'+batchSize))`) produced garbled names for multi-digit numbers.

**Solution**: Use explicit sub-benchmark functions with clear string names:
```go
b.Run("batch_100", func(b *testing.B) { ... })
```

