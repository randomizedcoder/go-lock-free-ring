# Testing Reference

What the test suite covers: test categories, the benchmark inventory, and
reference benchmark results. How to run everything (make targets, race
detector, Nix) is in the [README](../README.md#testing).

---

## Test Categories

| Test | Description |
|------|-------------|
| `TestNewShardedRing` | Constructor validation (valid/invalid parameters, power-of-2 check) |
| `TestBasicWriteRead` | Single producer write and sequential read |
| `TestMultipleProducers` | Multiple producers writing to different shards |
| `TestRingFull` | Behavior when a shard reaches capacity |
| `TestRingEmpty` | Behavior when reading from empty ring |
| `TestReadBatch` | Batch reading functionality |
| `TestReadBatchInto` | Zero-allocation batch reading with pre-allocated buffer |
| `TestConcurrentProducers` | Multiple goroutines writing concurrently |
| `TestConcurrentProducerConsumer` | Producers write while consumer reads (large ring) |
| `TestConcurrentProducerConsumerSmallRing` | Small ring with active draining (128 items) |
| `TestWriteWithBackoff` | Backoff mechanism when ring is full |
| `TestWriteWithBackoffConcurrent` | Concurrent producers with backoff |
| `TestDefaultWriteConfig` | Default configuration values |
| `TestRetryStrategyString` | Strategy enum string conversion |
| `TestNewWriter` | Writer creation and basic functionality |
| `TestWriterStrategies` | All 7 retry strategies under normal load |
| `TestHighThroughputConfig` | HighThroughputConfig preset validation |
| `TestAutoAdaptiveHighThroughput` | AutoAdaptive achieves high throughput |
| `TestAutoAdaptiveModeTransition` | Mode transitions between Yield and Sleep |
| `TestAutoAdaptiveConcurrent` | Concurrent writes with AutoAdaptive strategy |
| `TestNextShardFallback` | NextShard falls back when primary shard full |
| `TestWriterConcurrent` | Concurrent writes with different strategies |
| `TestWriterReset` | Writer state reset functionality |
| `TestShardDistribution` | Verify producer ID maps to correct shard |
| `TestWrapAround` | Ring buffer wrap-around over multiple fill/drain cycles |
| `TestCapAndLen` | Capacity and length reporting |
| `TestNilValues` | Storing and retrieving nil values |

## Benchmarks

| Benchmark | Description | Make Target |
|-----------|-------------|-------------|
| `BenchmarkWrite` | Single-threaded write throughput | `make bench` |
| `BenchmarkTryRead` | Single-threaded read throughput | `make bench` |
| `BenchmarkReadBatch` | Batch read (10, 100, 1000 items) | `make bench` |
| `BenchmarkReadBatchIntoPool` | Zero-allocation batch read with sync.Pool | `make bench` |
| `BenchmarkConcurrentWrite` | Parallel writes (1, 2, 4, 8 producers) | `make bench` |
| `BenchmarkProducerConsumer` | Write-then-read cycle | `make bench` |
| `BenchmarkWriteContention` | Maximum contention (single shard) | `make bench` |
| `BenchmarkWriteNoContention` | Minimal contention (many shards) | `make bench` |
| `BenchmarkShardCount` | Performance vs shard count (1-32 shards) | `make bench` |
| `BenchmarkThroughput` | Sustained parallel throughput | `make bench` |
| `BenchmarkWriterStrategy` | Compares all retry strategies | `make bench` |
| `BenchmarkWriterVsWriteWithBackoff` | Writer type vs WriteWithBackoff method | `make bench` |
| `BenchmarkFalseSharing` | Demonstrates cache line false sharing | `make bench-falsesharing` |
| `BenchmarkFalseSharingContention` | Two-counter false sharing demo | `make bench-falsesharing` |
| `BenchmarkShardPadding` | Tests optimal padding sizes (0-56 bytes) | `make bench-padding` |
| `BenchmarkTryReadRotation` | TryRead with rotating shard start | `make bench` |
| `BenchmarkTryReadRotationZeroAlloc` | TryRead with pointer types (zero-alloc) | `make bench` |

## Benchmark Results (Reference)

**Test Environment**: AMD Ryzen Threadripper PRO 3945WX 12-Cores, Go 1.21+, Linux

These results serve as a baseline for future comparisons. Run `make bench` to reproduce.

### Core Operations

| Benchmark | ns/op | B/op | allocs/op | Notes |
|-----------|-------|------|-----------|-------|
| `BenchmarkWrite` | 32.32 | 8 | 0 | Single-threaded write (CAS-based) |
| `BenchmarkTryRead` | 30.98 | 7 | 0 | Single-threaded read |
| `BenchmarkTryReadRotationZeroAlloc/4_shards` | 14.31 | 0 | 0 | With pointer types |
| `BenchmarkTryReadRotationZeroAlloc/8_shards` | 28.70 | 0 | 0 | With pointer types |

### Concurrent Write Scaling

| Producers | ns/op | Notes |
|-----------|-------|-------|
| 1 | 7.59 | Baseline |
| 2 | 7.45 | ~1.02x |
| 4 | 7.21 | ~1.05x |
| 8 | 7.43 | ~1.02x |

Excellent scaling - parallel writes amortize the CAS overhead.

### Contention Scenarios

| Benchmark | ns/op | Notes |
|-----------|-------|-------|
| `BenchmarkWriteNoContention` | 16.14 | Many shards, each producer to own shard |
| `BenchmarkWriteContention` | 208.4 | Single shard, all producers compete |
| `BenchmarkThroughput` | 7.91 | Parallel throughput with periodic draining |

**Key Insight**: Under normal operation (multiple shards), contention is minimal.
The 208 ns/op contention case is pathological (all writers to single shard) and
demonstrates the CAS retry overhead. Real workloads with proper sharding see ~7-16 ns/op.

### TryRead Rotation (Fair Shard Distribution)

| Shards | With int boxing (ns/op) | With pointers (ns/op) | Notes |
|--------|------------------------|----------------------|-------|
| 4 | 25.08 | 14.31 | 43% faster with pointers |
| 8 | 29.74 | 28.70 | ~3% faster with pointers |
| 16 | 32.09 | - | More shards = more iteration |

**Key Insight**: Using pointer types eliminates boxing allocations and improves performance.

