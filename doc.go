// Package ring implements a lock-free, sharded MPSC ring buffer: multiple
// producers write through per-shard Vyukov-style sequence/CAS slots, and a
// single consumer drains them with TryRead or ReadBatch.
//
// # Single-consumer contract
//
// This is an MPSC (multiple-producer, single-consumer) ring. Producers may
// call Write, WriteWithBackoff, WriteWithBackoffContext, or Writer.Write
// from any number of goroutines. All consumer methods — TryRead, ReadBatch,
// ReadBatchInto — must be called from exactly ONE goroutine. The consumer
// rotates readStartShard on every call without atomics: a second consumer
// goroutine races that rotation (lost or repeated shard starts), and no
// lock, race detector, or test in this package detects it. The race is a
// fairness bug, not a memory-safety bug, which is exactly why it is a
// contract rather than an implementation detail you can rely on the race
// detector for.
//
// Len, Cap, and NumShards are safe to call from any goroutine.
//
// # Reader fan-out (multiple consumers)
//
// ShardedRingReader (reader.go) extends this model to N consumers: the
// shards are partitioned into contiguous blocks, and each reader owns
// one block, so every shard still has exactly one draining goroutine.
// Each ShardedRingReader carries its own single-consumer contract (use
// it from exactly one goroutine), and ring-level consumer methods must
// not run while readers are active — they walk every shard. Consumer-side
// metrics are atomic (multiple readers may account concurrently); the
// producer-side contract is unchanged.
package ring
