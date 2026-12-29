package ring

import "sync/atomic"

// ShardMetricsSnapshot is a point-in-time copy of one shard's contention
// counters (see Metrics.Snapshot).
type ShardMetricsSnapshot struct {
	// CasFailures counts lost CompareAndSwap races on this shard's writePos:
	// another producer claimed the position between our load and our CAS.
	CasFailures uint64
	// SlotContended counts reload loops where the slot's sequence number no
	// longer matched the loaded position on a non-full shard (seq != pos):
	// another writer claimed and stored while we held a stale copy.
	SlotContended uint64
	// StaleSnapshots counts reload loops where the consumer had already read
	// past the loaded write position (pos < readPos).
	StaleSnapshots uint64
}

// MetricsSnapshot is a point-in-time copy of all ring counters, taken by
// Metrics.Snapshot.
//
// Writes is derived, not counted: every successful write is either consumed
// (Reads) or still in the ring (Len), so Writes = Reads + Len at snapshot
// time. That keeps the write success path free of any metrics work
// (amendment A4, STATUS-DIAGNOSTIC-INSTRUMENTATION.md): the derivation is
// exact once producers have quiesced; a Snapshot taken while producers are
// still running may overcount Writes by at most the number of in-flight
// slot claims.
//
// The consumer-side fields (Reads, DrainWakeups, DrainIdle) are atomic
// and safe to increment from multiple reader goroutines (the
// ShardedRingReader fan-out of PLAN-PERFORMANCE-NEXT Phase A); the
// increments are once per wake and once per drained batch, never once
// per item, so the atomic cost does not scale with the drain size.
// Snapshot is therefore race-free while consumers are still running —
// but the Writes derivation below remains exact only once producers
// and consumers have quiesced, which is when the harness snapshots.
type MetricsSnapshot struct {
	// Writes is the derived count of successful writes (see above).
	Writes uint64
	// FullRejected counts writes that returned false because the shard was
	// full. A false return from Write (single attempt) always increments it.
	FullRejected uint64
	// Reads counts items returned by TryRead and ReadBatchInto.
	Reads uint64
	// DrainWakeups counts ReadBatchInto calls (each consumer wake).
	DrainWakeups uint64
	// DrainIdle counts ReadBatchInto calls that returned no items — the
	// direct saturation signal: near zero while the consumer is the
	// bottleneck.
	DrainIdle uint64
	// Shards holds the per-shard contention counters, indexed by shard.
	Shards []ShardMetricsSnapshot
}

// ShardMetrics holds one shard's contention counters. The counters are
// written only on the shard's failure paths (lost CAS races and reload
// loops), never on the success path. The struct is padded to 64 bytes so
// counters of different shards do not share a cache line: they are written
// from different cores precisely when producers contend, and adjacent-line
// bouncing would perturb the contention being measured (the same reasoning
// that keeps these fields out of the shard struct itself — design §5.3,
// and the P3.3 measured-padding precedent).
type ShardMetrics struct {
	casFailures    atomic.Uint64
	slotContended  atomic.Uint64
	staleSnapshots atomic.Uint64
	_              [40]byte // pad to one 64-byte cache line
}

// Metrics is the opt-in metrics container returned by
// (*ShardedRing).Metrics(); it is nil unless EnableMetrics was called.
// All access is through Snapshot; the fields are unexported so the
// container can keep atomic and plain (single-consumer) representations
// where each is appropriate.
type Metrics struct {
	ring *ShardedRing

	shards []ShardMetrics

	// Producer-side (atomic: multi-producer).
	fullRejected atomic.Uint64

	// Consumer-side (atomic: multiple ShardedRingReaders may drain
	// concurrently; the ring-level methods still serve the classic
	// single-consumer shape). One increment per wake and one per drained
	// batch, never per item.
	reads        atomic.Uint64
	drainWakeups atomic.Uint64
	drainIdle    atomic.Uint64
}

// Snapshot returns a copy of all counters. Call it after producers and the
// consumer have quiesced (see MetricsSnapshot for the Writes derivation and
// the plain consumer-side fields).
func (m *Metrics) Snapshot() MetricsSnapshot {
	s := MetricsSnapshot{
		FullRejected: m.fullRejected.Load(),
		Reads:        m.reads.Load(),
		DrainWakeups: m.drainWakeups.Load(),
		DrainIdle:    m.drainIdle.Load(),
		Shards:       make([]ShardMetricsSnapshot, len(m.shards)),
	}
	for i := range m.shards {
		s.Shards[i] = ShardMetricsSnapshot{
			CasFailures:    m.shards[i].casFailures.Load(),
			SlotContended:  m.shards[i].slotContended.Load(),
			StaleSnapshots: m.shards[i].staleSnapshots.Load(),
		}
	}
	// Writes is derived (amendment A4): every successful write is either
	// consumed (Reads) or still in the ring. Len() sums claimed-but-unread
	// positions, so at quiesce this is exact.
	s.Writes = s.Reads + m.ring.Len()
	return s
}

// EnableMetrics turns on contention and drain counters for this ring.
// Call it once, immediately after construction and before any producer or
// consumer traffic (the harness call pattern; asserted by tests).
//
// Semantics (amendment A1, STATUS-DIAGNOSTIC-INSTRUMENTATION.md):
//
//   - Calling it twice panics — a loud, free misuse signal (the failed
//     CompareAndSwap on the nil metrics pointer).
//   - Calling it after traffic has started is safe but undercounts: the
//     failure paths skip a nil metrics pointer, so events before enabling
//     are missed and never double-counted. Detecting first use would
//     require a store on every successful write, which the success path
//     must not pay (design §5.2).
//
// Metrics are off by default; the failure-path cost when off is one nil
// check per retry iteration, and the success path carries no metrics work
// at all (A4).
func (r *ShardedRing) EnableMetrics() {
	m := &Metrics{
		ring:   r,
		shards: make([]ShardMetrics, r.numShards),
	}
	if !r.metrics.CompareAndSwap(nil, m) {
		panic("ring: EnableMetrics called twice on the same ring")
	}
	for _, s := range r.shards {
		s.rm.Store(m)
	}
}

// Metrics returns the metrics container, or nil if EnableMetrics was never
// called. The pointer is stable for the lifetime of the ring.
func (r *ShardedRing) Metrics() *Metrics {
	return r.metrics.Load()
}
