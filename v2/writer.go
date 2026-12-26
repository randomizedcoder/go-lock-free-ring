package ring

import (
	"context"
	"sync/atomic"
	"time"
)

// RetryStrategy determines how writers handle full shards
type RetryStrategy int

const (
	// SleepBackoff retries the same shard, then sleeps (the legacy default)
	SleepBackoff RetryStrategy = iota

	// NextShard tries all shards in round-robin before sleeping
	NextShard

	// RandomShard tries random shards before sleeping
	RandomShard

	// AdaptiveBackoff retries the same shard with exponential backoff and jitter
	AdaptiveBackoff

	// SpinThenYield yields the processor instead of sleeping (lowest latency, highest CPU)
	SpinThenYield

	// Hybrid combines NextShard traversal with AdaptiveBackoff
	Hybrid

	// AutoAdaptive starts with Yield (fast), relaxes to Sleep when idle
	// Best for high-throughput scenarios that also need CPU-friendliness when idle
	AutoAdaptive
)

// String returns the string representation of a RetryStrategy
func (s RetryStrategy) String() string {
	switch s {
	case SleepBackoff:
		return "SleepBackoff"
	case NextShard:
		return "NextShard"
	case RandomShard:
		return "RandomShard"
	case AdaptiveBackoff:
		return "AdaptiveBackoff"
	case SpinThenYield:
		return "SpinThenYield"
	case Hybrid:
		return "Hybrid"
	case AutoAdaptive:
		return "AutoAdaptive"
	default:
		return "Unknown"
	}
}

// WriteConfig configures the backoff behavior for WriteWithBackoff and Writer
type WriteConfig struct {
	// Strategy determines retry behavior (default: AutoAdaptive)
	Strategy RetryStrategy

	// MaxRetries is the number of write attempts per shard (default: 10)
	MaxRetries int

	// BackoffDuration is how long to sleep after MaxRetries failures (default: 100µs)
	BackoffDuration time.Duration

	// MaxBackoffs is the maximum number of backoff cycles before giving up (0 = unlimited)
	MaxBackoffs int

	// MaxBackoffDuration caps exponential backoff (default: 10ms)
	// Used by: AdaptiveBackoff, Hybrid
	MaxBackoffDuration time.Duration

	// BackoffMultiplier for exponential growth (default: 2.0)
	// Used by: AdaptiveBackoff, Hybrid
	BackoffMultiplier float64

	// --- AutoAdaptive Strategy Options ---
	// These control when the strategy switches between Yield (fast) and Sleep (CPU-friendly) modes.
	// The goal is to maximize throughput when active while minimizing CPU when truly idle.

	// AdaptiveIdleIterations is how many consecutive failed write cycles before
	// switching from Yield to Sleep mode. Higher = stays in fast mode longer when idle.
	// Used by: AutoAdaptive
	// Default: 100000 (conservative - stays fast for ~1-10ms of idle time)
	// Tune lower (e.g., 10000) if CPU usage when idle is a concern
	// Tune higher (e.g., 1000000) for extremely latency-sensitive applications
	AdaptiveIdleIterations int

	// AdaptiveWarmupIterations is how many iterations to skip idle counting after
	// a successful write. This prevents flapping between modes during bursty traffic.
	// Used by: AutoAdaptive
	// Default: 1000 (brief warmup period after each success)
	// Tune higher for very bursty workloads with gaps between bursts
	AdaptiveWarmupIterations int

	// AdaptiveSleepDuration is how long to sleep when in Sleep mode.
	// Lower = more responsive wake-up, higher CPU. Higher = slower wake-up, less CPU.
	// Used by: AutoAdaptive
	// Default: 100µs (good balance of responsiveness and CPU efficiency)
	AdaptiveSleepDuration time.Duration
}

// DefaultWriteConfig returns the recommended default configuration.
// Uses AutoAdaptive strategy: high-performance Yield mode when active,
// automatically relaxes to Sleep mode only after sustained idle period.
//
// This is the recommended starting point for most applications.
// The defaults are tuned to stay in high-performance mode aggressively
// and only sleep when truly idle.
func DefaultWriteConfig() WriteConfig {
	return WriteConfig{
		Strategy:                 AutoAdaptive,
		MaxRetries:               10,
		BackoffDuration:          100 * time.Microsecond,
		MaxBackoffs:              0, // unlimited
		MaxBackoffDuration:       10 * time.Millisecond,
		BackoffMultiplier:        2.0,
		AdaptiveIdleIterations:   100000, // ~100k iterations before sleep (~1-10ms idle)
		AdaptiveWarmupIterations: 1000,   // Brief warmup after each success
		AdaptiveSleepDuration:    100 * time.Microsecond,
	}
}

// HighThroughputConfig returns config for maximum throughput scenarios.
// More aggressive than default: stays in Yield mode even longer before sleeping.
// Use when latency is critical and CPU usage is not a concern.
func HighThroughputConfig() WriteConfig {
	return WriteConfig{
		Strategy:                 AutoAdaptive,
		MaxRetries:               10,
		BackoffDuration:          100 * time.Microsecond,
		MaxBackoffs:              0, // unlimited
		MaxBackoffDuration:       10 * time.Millisecond,
		BackoffMultiplier:        2.0,
		AdaptiveIdleIterations:   500000, // Very slow to enter sleep mode
		AdaptiveWarmupIterations: 5000,   // Longer warmup for bursty traffic
		AdaptiveSleepDuration:    50 * time.Microsecond,
	}
}

// LowLatencyConfig returns config optimized for minimal latency.
// Uses pure SpinThenYield - never sleeps, burns CPU when idle.
// Only use when you have dedicated CPU cores and need absolute minimum latency.
func LowLatencyConfig() WriteConfig {
	return WriteConfig{
		Strategy:        SpinThenYield,
		MaxRetries:      10,
		BackoffDuration: 100 * time.Microsecond, // Not used by SpinThenYield
		MaxBackoffs:     0,
	}
}

// CPUFriendlyConfig returns config that minimizes CPU usage.
// Quickly switches to Sleep mode when idle. Good for battery-powered
// devices or shared environments where CPU efficiency matters.
func CPUFriendlyConfig() WriteConfig {
	return WriteConfig{
		Strategy:                 AutoAdaptive,
		MaxRetries:               10,
		BackoffDuration:          100 * time.Microsecond,
		MaxBackoffs:              0,
		MaxBackoffDuration:       10 * time.Millisecond,
		BackoffMultiplier:        2.0,
		AdaptiveIdleIterations:   10000, // Quick to enter sleep mode
		AdaptiveWarmupIterations: 100,   // Short warmup
		AdaptiveSleepDuration:    500 * time.Microsecond,
	}
}

// BurstyTrafficConfig returns config optimized for bursty workloads.
// Stays in high-performance mode longer between bursts to handle
// the next burst immediately without wake-up latency.
func BurstyTrafficConfig() WriteConfig {
	return WriteConfig{
		Strategy:                 AutoAdaptive,
		MaxRetries:               10,
		BackoffDuration:          100 * time.Microsecond,
		MaxBackoffs:              0,
		MaxBackoffDuration:       10 * time.Millisecond,
		BackoffMultiplier:        2.0,
		AdaptiveIdleIterations:   200000, // Moderate idle threshold
		AdaptiveWarmupIterations: 10000,  // Long warmup to handle gaps between bursts
		AdaptiveSleepDuration:    100 * time.Microsecond,
	}
}

// LegacySleepConfig returns config that always uses Sleep-based backoff.
// This was the original default behavior before AutoAdaptive was introduced.
// Use only if you specifically need the old behavior.
func LegacySleepConfig() WriteConfig {
	return WriteConfig{
		Strategy:        SleepBackoff,
		MaxRetries:      10,
		BackoffDuration: 100 * time.Microsecond,
		MaxBackoffs:     0,
	}
}

// AdaptiveMode represents the current mode for AutoAdaptive strategy
type AdaptiveMode int

const (
	// AdaptiveModeYield uses runtime.Gosched() - fast but uses CPU
	AdaptiveModeYield AdaptiveMode = iota
	// AdaptiveModeSleep uses time.Sleep() - slower but CPU-friendly
	AdaptiveModeSleep
)

// writerState holds per-writer mutable state for adaptive strategies.
// backoffCount is atomic: it is written on the writer's failure path and
// read by tests (the fuzz oracle) from other goroutines.
type writerState struct {
	currentBackoff time.Duration
	backoffCount   atomic.Int32

	// ctxDone, when non-nil, is the Done channel of the context passed to
	// WriteWithBackoffContext; strategies check it once per backoff cycle
	// and bail out with false when it is closed. nil on the WriteWithBackoff
	// and Writer paths. A context whose Done() is nil (Background, todo) is
	// indistinguishable from no context: it can never be canceled.
	ctxDone <-chan struct{}

	// AutoAdaptive state
	adaptiveMode    AdaptiveMode
	idleIterations  int // Counts consecutive failed write cycles
	warmupRemaining int // Iterations to skip idle counting after success (anti-flap)
}

// WriterFunc is the signature for all strategy implementations
type WriterFunc[T any] func(r *Ring[T], producerID uint64, value T, config *WriteConfig, state *writerState) bool

// Writer holds a pre-resolved strategy function for zero-overhead dispatch
type Writer[T any] struct {
	ring       *Ring[T]
	config     WriteConfig
	producerID uint64
	writeFunc  WriterFunc[T] // Strategy resolved at creation time
	state      *writerState  // Mutable state for adaptive strategies
}

// canceled reports whether a context-aware write should stop retrying.
// The plain (non-context) paths pay one predictable nil check per backoff
// cycle — never on the per-attempt hot path — and the context path adds
// one non-blocking channel receive.
func (state *writerState) canceled() bool {
	if state.ctxDone == nil {
		return false
	}
	select {
	case <-state.ctxDone:
		return true
	default:
		return false
	}
}

// normalizeWriteConfig fills in defaults for zero-valued fields so every
// strategy is safe to call with a zero-value WriteConfig (P1.3: MaxRetries
// <= 0 used to busy-sleep forever without ever attempting a single write —
// see IMPROVEMENTS.md and fuzz_test.go FuzzWriteWithBackoffZeroConfig).
func normalizeWriteConfig(config *WriteConfig) {
	if config.MaxRetries <= 0 {
		config.MaxRetries = 10
	}
	if config.BackoffDuration <= 0 {
		config.BackoffDuration = 100 * time.Microsecond
	}
	if config.BackoffMultiplier <= 0 {
		config.BackoffMultiplier = 2.0
	}
	if config.MaxBackoffDuration <= 0 {
		config.MaxBackoffDuration = 10 * time.Millisecond
	}
}

// NewWriter creates a writer with the strategy function resolved once
func NewWriter[T any](ring *Ring[T], producerID uint64, config WriteConfig) *Writer[T] {
	normalizeWriteConfig(&config)
	w := &Writer[T]{
		ring:       ring,
		config:     config,
		producerID: producerID,
		state:      &writerState{currentBackoff: config.BackoffDuration},
	}

	// Resolve strategy function ONCE at setup time
	w.writeFunc = resolveStrategy[T](config.Strategy)

	return w
}

// resolveStrategy maps strategy enum to function (called once at setup)
func resolveStrategy[T any](strategy RetryStrategy) WriterFunc[T] {
	switch strategy {
	case NextShard:
		return writeWithNextShard
	case RandomShard:
		return writeWithRandomShard
	case AdaptiveBackoff:
		return writeWithAdaptiveBackoff
	case SpinThenYield:
		return writeWithSpinYield
	case Hybrid:
		return writeWithHybrid
	case AutoAdaptive:
		return writeWithAutoAdaptive
	default:
		return writeWithSleepBackoff
	}
}

// Write calls the pre-resolved strategy function (no switch on hot path)
func (w *Writer[T]) Write(value T) bool {
	return w.writeFunc(w.ring, w.producerID, value, &w.config, w.state)
}

// Reset resets the writer state (useful for reusing writers)
func (w *Writer[T]) Reset() {
	w.state.currentBackoff = w.config.BackoffDuration
	w.state.backoffCount.Store(0)
	w.state.adaptiveMode = AdaptiveModeYield
	w.state.idleIterations = 0
	w.state.warmupRemaining = 0
}

// Backoffs returns the number of backoff cycles this writer has performed
// since the last successful write or Reset — the per-episode budget P1.1
// established (backoffCount is reset by onSuccess, so it never accumulates
// across successful writes). It is atomic because the writer's failure
// path writes it and other goroutines (tests, monitoring) may read it.
func (w *Writer[T]) Backoffs() int32 {
	return w.state.backoffCount.Load()
}

// WriteWithBackoff writes a value with configurable retry and backoff behavior
// according to config.Strategy (defaulting to SleepBackoff for the zero value).
// It tries MaxRetries times, sleeps for BackoffDuration, and repeats.
// Returns true on success, false if MaxBackoffs is reached (when MaxBackoffs > 0).
// Zero-valued fields of config are normalized to the documented defaults.
//
// Example usage:
//
//	config := ring.WriteConfig{
//	    MaxRetries:      10,              // Try 10 times before sleeping
//	    BackoffDuration: 100 * time.Microsecond, // Sleep 100µs between retry batches
//	    MaxBackoffs:     1000,            // Give up after 1000 backoff cycles
//	}
//	if !ring.WriteWithBackoff(producerID, value, config) {
//	    // Handle: ring is persistently full, consider dropping or signaling backpressure
//	}
func (r *Ring[T]) WriteWithBackoff(producerID uint64, value T, config WriteConfig) bool {
	normalizeWriteConfig(&config)
	// P1.2: this used to ignore config.Strategy and always run the SleepBackoff
	// loop, so a NextShard config would sleep on a full home shard while every
	// other shard had space (fuzz_test.go FuzzWriteWithBackoffStrategy). The
	// state is per-call: MaxBackoffs is a per-call budget here, matching the
	// doc comment.
	state := &writerState{currentBackoff: config.BackoffDuration}
	return resolveStrategy[T](config.Strategy)(r, producerID, value, &config, state)
}

// WriteWithBackoffContext is WriteWithBackoff with a cancellation escape
// hatch: it checks ctx between backoff cycles — never mid-retry-batch, never
// mid-spin — and returns false as soon as ctx is done, in addition to the
// MaxBackoffs bail-out. Use it to bound how long a persistently full ring
// can stall a producer: WriteWithBackoff with MaxBackoffs: 0 blocks forever
// by design.
//
// A context that is already done fails fast: the write returns false
// without attempting. A nil ctx is treated as context.Background()
// (never canceled).
//
// Example usage:
//
//	ctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
//	defer cancel()
//	if !ring.WriteWithBackoffContext(ctx, producerID, value, config) {
//		// Timed out or context canceled: drop, log, or apply backpressure upstream
//	}
func (r *Ring[T]) WriteWithBackoffContext(ctx context.Context, producerID uint64, value T, config WriteConfig) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	normalizeWriteConfig(&config)
	// Per-call state like WriteWithBackoff (same P1.1/P1.2 rationale);
	// ctxDone is the only addition.
	state := &writerState{
		currentBackoff: config.BackoffDuration,
		ctxDone:        ctx.Done(),
	}
	return resolveStrategy[T](config.Strategy)(r, producerID, value, &config, state)
}
