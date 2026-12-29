# go-lock-free-ring

A high-performance, lock-free, sharded MPSC (Multi-Producer, Single-Consumer) ring buffer library written in Go.

> **v2 (generics) is available:** [`Ring[T]`](v2/) gives compile-time type
> safety and eliminates value boxing — the v1 `any` API is preserved by
> alias, so migrating is an import-path swap
> (`github.com/randomizedcoder/go-lock-free-ring/v2`). See
> [v2/README.md](v2/README.md) and the
> [decision record](documentation/api-decisions.md).

**Key Features:**
- Lock-free design using atomic operations (no mutexes)
- Sharded architecture to minimize producer contention
- **7 configurable retry strategies** for different load scenarios
- **AutoAdaptive mode**: automatically switches between high-throughput Yield and CPU-friendly Sleep
- Zero-allocation steady-state with `sync.Pool` integration
- Tested up to 2300+ Mb/s sustained throughput (AMD Ryzen Threadripper PRO 3945WX)
- Comprehensive benchmarks and profiling

<img src="./go-lock-free-ring.png" alt="go-lock-free-ring" width="80%" height="80%"/>

## Quick Start

### Installation

```bash
go get github.com/randomizedcoder/go-lock-free-ring
```

### Basic Usage

```go
package main

import (
    "fmt"
    ring "github.com/randomizedcoder/go-lock-free-ring"
)

func main() {
    // Create a ring with 1024 total capacity across 4 shards
    r, err := ring.NewShardedRing(1024, 4)
    if err != nil {
        panic(err)
    }

    // Producer writes (can be called from multiple goroutines)
    producerID := uint64(0)
    if r.Write(producerID, "hello") {
        fmt.Println("Write successful")
    }

    // Consumer reads (single goroutine)
    if value, ok := r.TryRead(); ok {
        fmt.Printf("Read: %v\n", value)
    }

    // Batch read for efficiency
    items := r.ReadBatch(100)
    fmt.Printf("Read %d items\n", len(items))
}
```

### Run the Example

```bash
# Clone and build
git clone https://github.com/randomizedcoder/go-lock-free-ring.git
cd go-lock-free-ring

# Run example with 4 producers at 10 Mb/s for 5 seconds
make run-cmd

# Run with custom configuration
make run-cmd-custom ARGS="-producers=8 -rate=50 -duration=10s"

# Run tests
make test

# Run benchmarks
make bench
```

### See It In Action: 1 Gbps Throughput Demo

Run a quick 1 Gbps integration test to see the ring buffer at high throughput:

```bash
# Quick 1 Gbps test (8 producers × 125 Mb/s = 1000 Mb/s)
make test-integration-1gbps
```

**Example output:**
```
=== RUN   TestIntegration/T001_8p_125Mb_1Gbps
    integration_test.go:98: Expected: 1000 Mb/s, Achieved: 1000.00 Mb/s, Deviation: +0.00%
    integration_test.go:102: Produced: 862121, Dropped: 0 (0.00%), Consumed: 862121
--- PASS: TestIntegration/T001_8p_125Mb_1Gbps (10.01s)
```

For detailed profiling at 1 Gbps with HTML report:
```bash
make test-integration-profile-1gbps
# Opens report: ./integration-tests/output/report-latest.html
```

### Performance at a Glance

Re-measured on the reference machine (AMD Ryzen Threadripper PRO 3945WX, 12 cores / 24 threads, go 1.27.5) after the v1.0.5 close-out; reproduce with `make test-integration-standard`, `make test-integration-1gbps` or `-testset=highrate`.

**End-to-end** (integration harness, 1450-byte packets):

| Configuration | Offered | Achieved | Deviation | Dropped |
|---|---|---|---|---|
| 4×50 Mb/s | 200 Mb/s | 200.01 Mb/s | +0.00% | 0% |
| 8×50 Mb/s | 400 Mb/s | 399.99 Mb/s | −0.00% | 0% |
| 8×100 Mb/s | 800 Mb/s | 799.97 Mb/s | −0.00% | 0% |
| 16×100 Mb/s (default consumer) | 1600 Mb/s | 1159.87 Mb/s | −27.51% | 0–2% |
| 16×125 Mb/s (16 shards, 5ms consumer) | 2000 Mb/s | 2000.40 Mb/s | +0.02% | 0% |
| 16×200 Mb/s (16 shards, 5ms consumer) | 3200 Mb/s | ~2300 Mb/s | ~−28% | ~28% |

While the offered load stays under the consumer's drain rate, throughput is
exact and nothing drops. The consumer drains `ReadBatch(1000)` per wake, so
the sustained ceiling is 1,000 packets × wake frequency — ~1160 Mb/s at the
default 10ms cadence, ~2320 Mb/s at 5ms. Above it, producers back off and
finally drop as `maxBackoffs` is exhausted (the 16×200 row: 3200 offered
vs ~2320 drainable). The ceiling is strategy-independent: SleepBackoff /
SpinThenYield / Hybrid measured 2284 / 2319 / 2304 Mb/s at 16×200 — see
[Retry Strategies](#retry-strategies) and
[STRATEGY-TEST-ANALYSIS](documentation/STRATEGY-TEST-ANALYSIS.md).

**Per-operation** (v2 generic core — paired `Write`+`TryRead`, 1 MiB ring /
8 shards, `make bench-v2`; 10-run means, ±8–19% on this machine):

| Instantiation | ns/op | B/op | allocs/op |
|---|---|---|---|
| `Ring[uint64]` | 20 | 0 | 0 |
| `Ring[any]` with `uint64` | 36 | 9 | 0 |
| `Ring[*packet]` / `Ring[any]` with `*packet` | 79 | 17 | 1 (the payload) |

`Ring[any]` **is** the v1 core — measured at parity (+0.8%, all p ≥ 0.64).
Typed value payloads are the headline: no boxing, ~44% faster, zero
allocations. Full methodology (30-process interleaved paired medians, where
`Ring[*packet]` measures −11% vs `Ring[any]`):
[documentation/api-decisions.md](documentation/api-decisions.md).

See [documentation/performance.md](documentation/performance.md) for heap profiles (steady-state: 4–7 objects per sustained run) and detailed profiling results.

---

## Background

Lock-free data structures use atomic operations instead of mutexes to achieve thread safety. This eliminates lock contention and provides more predictable latency, making them ideal for high-performance systems like network packet processing, logging pipelines, and message queues.

For an excellent introduction to lock-free programming, see Herb Sutter's CppCon talk: [Lock-Free Programming (or, Juggling Razor Blades)](https://youtu.be/c1gO9aB9nbs).

---


---

## Ring Library Design

The design of the `ring.go` lock-free ring buffer library: architecture and API. The
internal walkthrough lives in [documentation/implementation.md](documentation/implementation.md).

### Architecture Overview

The library implements a **Sharded Lock-Free MPSC (Multi-Producer, Single-Consumer) Ring Buffer**. The design partitions a single large ring buffer into multiple independent shards, where each shard is itself a lock-free circular buffer. This approach dramatically reduces write contention among producers while maintaining simplicity for the single consumer.

```
┌─────────────────────────────────────────────────────────────────┐
│                      ShardedRing                                │
│  ┌─────────┐  ┌─────────┐  ┌─────────┐       ┌─────────┐       │
│  │ Shard 0 │  │ Shard 1 │  │ Shard 2 │  ...  │ Shard N │       │
│  │ ┌─────┐ │  │ ┌─────┐ │  │ ┌─────┐ │       │ ┌─────┐ │       │
│  │ │ buf │ │  │ │ buf │ │  │ │ buf │ │       │ │ buf │ │       │
│  │ │ [0] │ │  │ │ [0] │ │  │ │ [0] │ │       │ │ [0] │ │       │
│  │ │ [1] │ │  │ │ [1] │ │  │ │ [1] │ │       │ │ [1] │ │       │
│  │ │ ... │ │  │ │ ... │ │  │ │ ... │ │       │ │ ... │ │       │
│  │ │ [n] │ │  │ │ [n] │ │  │ │ [n] │ │       │ │ [n] │ │       │
│  │ └─────┘ │  │ └─────┘ │  │ └─────┘ │       │ └─────┘ │       │
│  │writePos │  │writePos │  │writePos │       │writePos │       │
│  │readPos  │  │readPos  │  │readPos  │       │readPos  │       │
│  └─────────┘  └─────────┘  └─────────┘       └─────────┘       │
└─────────────────────────────────────────────────────────────────┘
        ▲               ▲               ▲               ▲
        │               │               │               │
   Producer 0      Producer 1      Producer 2      Producer N
   (hash → 0)      (hash → 1)      (hash → 2)      (hash → N)

                              │
                              ▼
                    ┌─────────────────┐
                    │  Single Reader  │
                    │  (polls all     │
                    │   shards)       │
                    └─────────────────┘
```


Struct listings, the CAS protocol walkthrough, memory-management
integration, the synchronization summary, design trade-offs, and the
implementation challenge log live in
[documentation/implementation.md](documentation/implementation.md).

---

### API Design

#### Constructor

```go
func NewShardedRing(totalCapacity uint64, numShards uint64) (*ShardedRing, error)
```

- `totalCapacity`: Total number of items the ring can hold across all shards
- `numShards`: Number of shards to partition the ring into (must be power of 2)
- Each shard capacity = `totalCapacity / numShards`
- `totalCapacity` must also be a power of 2 (and at least `numShards`) — otherwise
  `ErrNotPowerOfTwo`/`ErrInvalidSize` — which keeps every per-shard capacity a power of 2 and
  lets the hot paths index with `& sizeMask` instead of `%` (P3.1)

#### Producer Interface

**Non-blocking write (immediate return):**

```go
func (r *ShardedRing) Write(producerID uint64, value any) bool
```

- `producerID`: Unique identifier for the producer (used for shard selection)
- `value`: The data to write into the ring
- Returns `true` on success, `false` if the selected shard is full

**Write with configurable backoff:**

```go
func (r *ShardedRing) WriteWithBackoff(producerID uint64, value any, config WriteConfig) bool
```

When the ring is full, this method retries with backoff instead of immediately returning false:

```go
type WriteConfig struct {
    MaxRetries      int           // Attempts before sleeping (default: 10)
    BackoffDuration time.Duration // Sleep duration after retries (default: 100µs)
    MaxBackoffs     int           // Max backoff cycles, 0 = unlimited (default: 0)
}

// Example usage:
config := ring.WriteConfig{
    MaxRetries:      10,                    // Try 10 times before sleeping
    BackoffDuration: 100 * time.Microsecond, // Sleep 100µs between batches
    MaxBackoffs:     1000,                  // Give up after 1000 cycles
}
if !ring.WriteWithBackoff(producerID, value, config) {
    // Ring persistently full - handle backpressure
}
```

This reduces CPU spinning when producers outpace the consumer, trading latency for efficiency.

**Write with a context (bounded blocking):**

```go
func (r *ShardedRing) WriteWithBackoffContext(ctx context.Context, producerID uint64, value any, config WriteConfig) bool
```

Same retry/backoff behavior as `WriteWithBackoff`, but checks `ctx` between
backoff cycles and returns `false` as soon as the context is done. This is the
escape hatch for `MaxBackoffs: 0` (unlimited), which otherwise blocks forever
by design:

```go
ctx, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
defer cancel()
if !ring.WriteWithBackoffContext(ctx, producerID, value, config) {
    // Timed out or canceled: drop, log, or apply backpressure upstream
}
```

**Advanced: Using the Writer type with retry strategies:**

```go
// Create a Writer with a specific retry strategy
writer := ring.NewWriter(r, producerID, ring.WriteConfig{
    Strategy:        ring.AdaptiveBackoff,
    MaxRetries:      10,
    BackoffDuration: 100 * time.Microsecond,
    MaxBackoffs:     1000,
})

// Write uses the pre-resolved strategy function (no switch on hot path)
if !writer.Write(value) {
    // Handle backpressure
}
```

See [Retry Strategies](#retry-strategies) for details on choosing the right strategy.

#### Consumer Interface

```go
func (r *ShardedRing) TryRead() (any, bool)
```

- Attempts to read one item from any shard
- Returns the value and `true` if an item was read
- Returns `nil` and `false` if all shards are empty

```go
func (r *ShardedRing) ReadBatch(maxItems int) []any
```

- Reads up to `maxItems` from all shards in a round-robin fashion
- Returns a slice of items read (may be empty if ring is empty)
- More efficient for batch processing scenarios

#### Parallel Consumers (Reader Fan-Out)

`NewReader(group, groups)` partitions the shards into contiguous blocks;
reader g of groups owns block g — every shard keeps exactly one draining
goroutine, so the lock-free per-shard read path is unchanged:

```go
r0, _ := ring.NewReader(0, 2)   // owns shards [0, S/2)
r1, _ := ring.NewReader(1, 2)   // owns shards [S/2, S)
items := r0.ReadBatch(1000)     // same semantics as ReadBatch
buf = r1.ReadBatchInto(buf, 1000)
```

Each `ShardedRingReader` carries its own single-consumer contract (one
goroutine per reader); the ring-level consumer methods must not run
while readers are active. `groups` must divide the shard count evenly.
Consumer-side metrics (`Reads`, `DrainWakeups`, `DrainIdle`) are atomic,
so multiple readers account into one container.

**When fan-out pays** (measured on a 24-thread class, 5 ms cadence, 1450-byte
packets, AdaptiveBackoff; the single-reader ceiling is `wakeRate × maxItems
× packetBits` = 2,320 Mb/s at 5 ms × 1000 × 1450 B):

| Offered | Readers | Sustained | Binding constraint |
|---|---|---|---|
| 3200 | 1 | 2320 | consumer ceiling |
| 3200 | 2 | 3200 (100% of offered) | offered |
| 6400 | 2 | 4640 | 2 × ceiling |
| 6400 | 4 | 6400 (100%) | offered |
| 12800 | 8 | 12800 (100%) | offered |

Sustained is `min(offered, N × 2320)` at every measured point; the
producer side sustained 64 producers × 200 Mb/s (~552k packets/s) on 24	hreads without becoming the wall. `cmd/ring -readers=N` runs the same
shape end to end (requires `-diag=false`; N must divide `-ringShards`).
```go
func (r *ShardedRing) EnableMetrics()
func (r *ShardedRing) Metrics() *Metrics
func (m *Metrics) Snapshot() MetricsSnapshot
```

- Opt-in contention and drain counters (`Metrics()` returns `nil` until
  `EnableMetrics` is called once, immediately after construction)
- `Snapshot()` reports per-shard CAS failures, slot contention, stale
  snapshots, full rejections, reads, and per-wake drain saturation
- `Writes` is derived at snapshot time (`Reads + Len`) so the write success
  path carries no metrics work; failure paths pay one nil check when
  disabled — see
  [documentation/DESIGN-DIAGNOSTIC-INSTRUMENTATION.md](documentation/DESIGN-DIAGNOSTIC-INSTRUMENTATION.md)

---

### Retry Strategies

When a shard is full, the ring buffer supports multiple retry strategies. Each strategy has different performance characteristics depending on load conditions.

#### Available Strategies

| Strategy | Description |
|----------|-------------|
| **SleepBackoff** (default) | Retry same shard, then sleep for a fixed duration. Simple, robust, low CPU. |
| **NextShard** | Try all shards in round-robin order before sleeping. Good when load is uneven. |
| **RandomShard** | Try random shards before sleeping. Spreads load across shards. |
| **AdaptiveBackoff** | Exponential backoff with jitter on same shard. Graceful degradation under load. |
| **SpinThenYield** | Yield processor (`runtime.Gosched()`) instead of sleeping. Lowest latency, highest CPU. |
| **Hybrid** | Combines NextShard traversal with AdaptiveBackoff. For complex scenarios. |
| **Auto** | *cmd/ring flag:* `producers ≤ 0.75 × GOMAXPROCS` → `SpinThenYield`, else `AdaptiveBackoff`. Logs the rule inputs. |
| **AutoAdaptive** ⭐ | **Starts in Yield mode for high throughput (~6M ops/sec), automatically relaxes to Sleep after idle threshold.** Best for high-throughput scenarios that also need CPU-friendliness when idle. |

#### Strategy Selection Guide

**`AutoAdaptive` is the default strategy** - it provides high performance when active and automatically reduces CPU usage when idle.

| Scenario | Recommended Config | Why |
|----------|-------------------|-----|
| **General purpose** | `DefaultWriteConfig()` | AutoAdaptive: fast by default, CPU-friendly when idle |
| **Maximum throughput** | `HighThroughputConfig()` | Stays in Yield mode longer, slower to enter sleep |
| **Minimum latency** | `LowLatencyConfig()` | Pure SpinThenYield, never sleeps |
| **Battery/shared CPU** | `CPUFriendlyConfig()` | Quick to enter sleep mode |
| **Bursty workloads** | `BurstyTrafficConfig()` | Long warmup period between bursts |
| **Legacy behavior** | `LegacySleepConfig()` | Original SleepBackoff strategy |

⚠️ **Avoid `SpinThenYield` above ~16 producers** - its spinning retry threads starve the producer goroutines once spinners compete with producers for cores (78–90% drops at 32 producers; see `documentation/STRATEGY-TEST-ANALYSIS.md`). The collapse tracks the producers/GOMAXPROCS ratio, not the absolute count — it held at 16 producers on 24 threads (0.67×) and collapsed at 16 on 8 (2.0×) and, on heterogeneous P+E cores, at 16 on 15 (1.07×).

💡 **cmd/ring's `strategy=Auto` encodes that guidance as one rule:** `producers ≤ 0.75 × GOMAXPROCS → SpinThenYield` (the machine is undersubscribed, take the latency win), `otherwise AdaptiveBackoff` (spinners compete with producers for cores; AdaptiveBackoff holds the ceiling). The choice and its inputs (producers, GOMAXPROCS, ratio) are logged at startup.

💡 **Why AutoAdaptive?** At high rates, `time.Sleep()` becomes a bottleneck (~1ms minimum granularity). `runtime.Gosched()` (Yield) achieves ~25M ops/sec. AutoAdaptive automatically uses Yield when active and only sleeps after sustained idle periods.

#### Performance Analysis

Based on testing at various throughput levels (see `documentation/STRATEGY-TEST-ANALYSIS.md`):

| Load | All Strategies |
|------|---------------|
| < 1600 Mb/s | Perform identically (SpinThenYield marginally below 100% from 8 producers) |
| > 1600 Mb/s | All hit the same consumer-drain ceiling (~2320 Mb/s at the 5ms consumer) with 0 drops — except `SpinThenYield`, which collapses above 16 producers |

**System ceiling**: On a 12-core Ryzen Threadripper, maximum sustainable throughput was ~2300 Mb/s regardless of strategy. That ceiling is the consumer's drain rate — `ReadBatch(1000)` per wake × 200 wakes/s at the 5ms cadence (see [Performance at a Glance](#performance-at-a-glance)) — not the retry strategy.

#### Using Strategies

```go
// Method 1: WriteWithBackoff (creates strategy state per call)
config := ring.WriteConfig{
    Strategy:        ring.AdaptiveBackoff,
    MaxRetries:      10,
    BackoffDuration: 100 * time.Microsecond,
    MaxBackoffs:     1000,
}
ring.WriteWithBackoff(producerID, value, config)

// Method 2: Writer type (recommended - resolves strategy once)
writer := ring.NewWriter(r, producerID, config)
for {
    writer.Write(value)  // No strategy switch on hot path
}

// Method 3: Use presets for common scenarios
config = ring.DefaultWriteConfig() // AutoAdaptive (recommended)
// Alternatives, one per use case:
//   ring.HighThroughputConfig() // More aggressive Yield mode
//   ring.LowLatencyConfig()     // Pure SpinThenYield (never sleeps)
//   ring.CPUFriendlyConfig()    // Quick to sleep when idle
//   ring.BurstyTrafficConfig()  // Long warmup for bursty loads
//   ring.LegacySleepConfig()    // Original SleepBackoff behavior

// Method 4: Custom AutoAdaptive configuration
config = ring.WriteConfig{
    Strategy:                 ring.AutoAdaptive,
    MaxRetries:               10,
    MaxBackoffs:              0,      // Unlimited
    AdaptiveIdleIterations:   50000,  // Iterations before sleep mode
    AdaptiveWarmupIterations: 2000,   // Stay fast after each success
    AdaptiveSleepDuration:    50 * time.Microsecond,
}
```

The `Writer` type resolves the strategy function at creation time, avoiding a switch statement on every write. This is the recommended approach for high-performance scenarios.

**The default (`DefaultWriteConfig()`) now uses AutoAdaptive** - high-performance by default, automatically CPU-friendly when idle. Use `HighThroughputConfig()` for even more aggressive performance tuning.

### Configuration Recommendations

| Parameter | Recommendation | Rationale |
|-----------|----------------|-----------|
| `numShards` | Number of producers or nearest power of 2 | Minimizes per-shard contention |
| `totalCapacity` | Expected burst size × 2, rounded up to a power of 2 | Headroom for bursty traffic (power-of-2 is required by the constructor, and lets the hot paths index with `& sizeMask` instead of `%` — P3.1) |
| `shardCapacity` | At least 64 items | Amortize cache line overhead |

**Shard count vs. depth (stay-on-shard strategies).** A
stay-on-shard producer (`SleepBackoff`, `AdaptiveBackoff`,
`SpinThenYield`) writes to one fixed home shard, so that shard alone must
absorb the producer's arrivals between consumer wakes. Sizing the *total*
capacity and dividing it across shards collapses per-shard depth, and a
full home shard sends the producer into its retry/backoff cycle — measured
sustained throughput falls to `liveShards × shardCapacity / backoffDuration`
(the 2-core 64-shard collapse: 18% of expected; see
[STRATEGY-TEST-ANALYSIS.md](documentation/STRATEGY-TEST-ANALYSIS.md)). Two
levers avoid it: keep `numShards` near the producer count (or ≤ ~2 ×
GOMAXPROCS on narrow machines), or use a shard-moving strategy
(`NextShard`, `RandomShard`, `Hybrid`), which tries other shards before
sleeping. The two terms of the collapse — live capacity and the backoff
duration — are both user levers: shrink the retry backoff (the `-backoff`
flag in `cmd/ring`) and the cycle shortens proportionally. `cmd/ring`'s
ring auto-size applies a per-shard depth floor for this reason.

### Error Handling

The ring library handles edge cases:

1. **Ring Full**: `Write()` returns `false`, caller decides retry/drop strategy
2. **Ring Empty**: `TryRead()` returns `false`, consumer continues polling other shards
3. **Overflow Detection**: Write position cannot overtake read position by more than buffer size


---

## Testing

The ring library includes comprehensive tests that verify correctness under various conditions
including concurrent access. All tests pass with Go's race detector enabled (`go test -race`).
The full test-category inventory, benchmark inventory, and reference results live in
[documentation/testing.md](documentation/testing.md).

### Running Tests

```bash
# Run all tests
make test

# Run tests with verbose output
make test-verbose

# Run tests with race detector
make test-race

# Run benchmarks
make bench

# Run benchmarks with profiling
make bench-cpu
make bench-mem

# Run specific benchmarks
make bench-padding       # Test cache line padding effectiveness
make bench-falsesharing  # Demonstrate false sharing impact
make bench-pattern PATTERN=ReadBatch  # Run specific benchmark pattern

# Run strategy comparison tests
make test-strategy-quick       # Quick comparison (~1 min)
make test-strategy-standard    # All strategies (~5 min)
make test-strategy-contention  # GOMAXPROCS variations (~15 min)
make test-strategy-throughput  # High-throughput stress (~20 min)
```

### Nix (hermetic builds, tests, and benchmarks)

The repository ships a Nix flake that wraps the same build, test and benchmark
workflows with pinned toolchains and cached results. Every check is
individually addressable and reruns only when its inputs change.

```bash
nix develop                        # pinned dev shell (go, golangci-lint, staticcheck, delve)
nix build .#ring -L               # build the cmd/ring binary
nix build .#test-go-unit -L       # library unit tests
nix build .#test-go-race -L       # race-detector tests
nix build .#test-integration-smoke -L   # 3s end-to-end smoke test
nix build .#test-integration-quick -L   # quick matrix (4 × 5s)
nix flake check -L                # every registered check
nix run .#bench                   # fresh library benchmarks (BENCHTIME=… to override)
nix fmt                           # format the Nix tree
```

Equivalent Makefile shortcuts: `make nix-shell`, `make nix-build`,
`make nix-check`, `make nix-smoke`, `make nix-bench`. See [nix/README.md](nix/README.md)
for the full target table, sandbox details and vendor-hash maintenance.


---

## Performance

Headline numbers are in [Performance at a Glance](#performance-at-a-glance) above.
Profiling methodology, per-profile-type results (CPU, memory, allocations,
block, mutex), and the findings that validate the lock-free design live in
[documentation/performance.md](documentation/performance.md).

---

## Repository Layout

```
go-lock-free-ring/
├── ring.go                    # Core types: ShardedRing, shard, slot
├── writer.go                  # Writer type, WriteConfig, WriteWithBackoff(Context)
├── v2/                        # Ring[T] generics module (see v2/README.md)
├── strategies.go              # Retry strategy implementations
├── random.go                  # splitmix64 stream for RandomShard (race-free)
├── doc.go                     # Package doc: MPSC single-consumer contract
├── ring_test.go               # Core functionality tests
├── writer_test.go             # Writer, strategy, and backoff-context tests
├── example_test.go            # pkg.go.dev examples (exported API only)
├── external_api_test.go       # External-API suite (package ring_test)
├── fuzz_test.go               # Fuzz oracles for every fixed bug
├── boxing_test.go             # Interface boxing investigation
├── ring_bench_test.go         # Performance benchmarks
├── falsesharing_bench_test.go # Cache line false sharing demos
├── .golangci.yml              # golangci-lint config (make lint / test-lint)
├── .golangci-comprehensive.yml# Comprehensive lint tier (nix: lint-comprehensive)
├── .github/workflows/ci.yml   # CI: go + nix jobs (see IMPROVEMENTS.md P4.4)
├── flake.nix                  # Thin Nix orchestrator (see nix/README.md)
├── nix/                       # Modular Nix build/test support
│   ├── default.nix            # Aggregator: packages, checks, apps, devShells
│   ├── versions.nix           # Pinned tools and vendor hash
│   ├── lib/                   # Source filter, shared vendor tree, test runner
│   ├── tests/                 # One file per Nix check
│   └── README.md              # Nix target table and workflow
├── IMPROVEMENTS.md            # Review-driven improvement plan (phased)
├── cmd/ring/                  # Example application
│   ├── ring.go                # Main: producers, consumer, B-tree
│   ├── ring_test.go           # Unit tests
│   └── README.md              # Detailed design document
├── data-generator/            # Rate-limiting utilities
├── integration-tests/         # End-to-end tests with profiling
│   ├── config.go              # Test matrix configuration
│   ├── executor.go            # Test execution
│   ├── strategy_runner.go     # Strategy comparison tests
│   ├── profiler.go            # Profile collection
│   ├── analyzer.go            # pprof analysis
│   ├── reporter.go            # HTML report generation
│   └── README.md              # Integration test design
├── documentation/             # Deep-dive documents
│   ├── implementation.md      # Data structures, CAS protocol, challenge log
│   ├── testing.md             # Test/benchmark inventory and reference results
│   ├── performance.md         # Profiling methodology and results
│   ├── api-decisions.md       # Decision record: generics vs `any` (P6.3)
│   ├── DESIGN-RETRY-STRATEGIES.md    # Retry strategies design
│   ├── STRATEGY-TEST-ANALYSIS.md     # Performance analysis results
│   └── retry-strategies-implementation.md  # Implementation notes
├── Makefile                   # Build, test, and benchmark targets
└── README.md                  # This file
```

### Components

| Component | Description |
|-----------|-------------|
| **ring.go** | Core types: `ShardedRing`, internal `shard`/`slot`, `Write`/`TryRead`/`ReadBatchInto` operations |
| **writer.go** | `Writer` type for optimized writes, `WriteConfig`, `WriteWithBackoff`/`WriteWithBackoffContext` |
| **strategies.go** | All 7 retry strategy implementations including AutoAdaptive |
| **doc.go** | Package documentation — the MPSC single-consumer contract |
| **cmd/ring/** | Example application: multiple producers generate packets at configurable rates, single consumer drains into a B-tree |
| **data-generator/** | Utilities for rate-limited data generation (packets/second) |
| **integration-tests/** | Automated testing with various configurations, strategy comparison, and profiling support |
| **documentation/** | Implementation deep-dive, testing/performance reference, design documents |

### Example Application

The `cmd/ring` example demonstrates a real-world use case: high-speed packet processing.

```bash
# Run with defaults (4 producers @ 10 Mb/s)
make run-cmd

# Custom configuration
./bin/ring -producers=8 -rate=50 -packetSize=1450 -frequency=10 -duration=30s
```

See `cmd/ring/README.md` for detailed CLI options and design documentation.

## Inspiration

This implementation was inspired by:

- **Herb Sutter's CppCon talk**: [Lock-Free Programming (or, Juggling Razor Blades)](https://youtu.be/c1gO9aB9nbs) - Excellent explanation of lock-free concepts
- **Blog post**: [Lock-Free Golang](https://congdong007.github.io/2025/08/16/Lock-Free-golang/) - Go-specific implementation ideas
- **Paper**: N. Morrison, A. Afek, *Fast Concurrent Queues for x86 Processors*, PPoPP '13
  ([ACM DOI 10.1145/2442516.2442527](https://doi.org/10.1145/2442516.2442527)) - the array-of-sequence-slots
  technique the per-shard Vyukov-style slots build on (the PDF is intentionally not vendored; use the DOI)

The key concepts implemented:
- **Ring Buffer**: Fixed-size circular queue with wrap-around pointers
- **MPSC**: Multiple producers can write concurrently; single consumer reads
- **Lock-Free**: Atomic operations (CAS) instead of mutexes
- **Sharding**: Partitioned ring reduces producer contention

## License

