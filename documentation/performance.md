# Performance Testing and Profiling

Integration-test profiling under sustained load: how to run the profile
tests, profile-type comparisons (CPU, memory, allocations, block, mutex),
and the key findings that validate the lock-free design. The headline
numbers are in the [README](../README.md#performance-at-a-glance).

---

## Performance Testing

The integration test suite includes automated profiling to validate performance under sustained load. These tests demonstrate that the lock-free ring achieves excellent throughput with minimal resource usage.

## Running Profile Tests

```bash
# Quick smoke test with CPU profiling (4p×10Mb = 40 Mb/s)
make test-integration-profile

# All 6 profile types on smoke test
make test-integration-profile-all

# Profile 4 producers × 50 Mb/s (200 Mb/s total)
make test-integration-profile-200mbps

# Profile 8 producers × 50 Mb/s (400 Mb/s total)
make test-integration-profile-400mbps
```

## Profile Results Comparison

Testing was performed on a 12-core machine with standard 1450-byte packets. The ring uses auto-calculated sizing with `sync.Pool` for buffer management.

| Metric | 200 Mb/s (4×50) | 400 Mb/s (8×50) | Notes |
|--------|-----------------|-----------------|-------|
| **CPU Total** | 39.79s | 79.54s | ~2× as expected (rate-limiting dominates) |
| **Rate Limiting %** | 93.7% | 94.8% | Busy-wait pacing, actual ring ops negligible |
| **Memory Total** | 3.49MB | 2.29MB | Pool more efficient at higher throughput |
| **Allocations** | 4 objects | 7 objects | Nearly zero-allocation hot path |
| **Heap Live** | 9.59kB | 5.57kB | Excellent memory efficiency |
| **Mutex Contention** | 398.94µs | 11.13ms | Runtime internals only, not ring |
| **Blocking** | 100% selectgo | 100% selectgo | Consumer ticker wait, no ring contention |

## Profile Analysis

### CPU Profile

The dominant CPU consumer is `time.runtimeNow` (93-95%) which is the busy-wait rate limiting in producers. This is expected behavior - the ring operations themselves are so fast they barely register:

```
T004 - cpu (400 Mb/s):
  1. time.runtimeNow: 75.43s (94.8%)  ← Rate limiting busy-wait
  2. time.Now: 1.58s (2.0%)
  3. time.now: 1.43s (1.8%)
  4. time.(*Time).sec: 0.46s (0.6%)
  5. time.Time.UnixNano: 0.39s (0.5%)
```

### Memory Profile

Memory usage is dominated by the initial buffer pool allocation. Steady-state operation shows excellent memory reuse:

```
T004 - mem (400 Mb/s):
  1. main.main.func1: 2.09MB (91.1%)  ← Buffer pool init
  2. runtime.allocm: 0.04MB (1.9%)    ← Goroutine stacks
  3. NewShardedRing: 0.02MB (1.0%)    ← Ring structure
```

### Allocations Profile

The near-zero allocation count confirms the `sync.Pool` strategy is working:

```
T004 - allocs (400 Mb/s):
  Total objects allocated: 7
  1. main.main.func1: 4 (57.1%)       ← Pool initialization
  2. github.com/pkg/profile.Start: 1   ← Profiler setup
  3. runtime.allocm: 1                 ← Goroutine creation
  4. unicode.map.init.2: 1             ← Static init
```

### Block Profile

All blocking occurs in `runtime.selectgo` - the consumer's select statement waiting for its ticker. **No blocking on ring operations**, confirming the lock-free design:

```
T004 - block (400 Mb/s):
  1. runtime.selectgo: 39.88s (100.0%)  ← Consumer ticker wait
  2. main.consumer: 0 (0.0%)
  3. main.main: 0 (0.0%)
```

### Mutex Profile

The small mutex contention comes from Go runtime internals and `sync.Pool`, **not from the ring buffer**:

```
T004 - mutex (400 Mb/s):
  Total contention: 11.13ms
  1. runtime.unlock: 9.01ms (80.9%)    ← Runtime internals
  2. runtime._LostContendedRuntimeLock: 2.12ms (19.0%)
```

## Key Performance Findings

1. **Lock-free design validated**: Zero blocking on ring operations even at 400 Mb/s
2. **Linear scaling**: CPU usage scales linearly with producer count (expected for busy-wait pacing)
3. **Memory efficiency improves with load**: Higher throughput means better pool utilization
4. **Zero-allocation hot path**: Only 4-7 objects allocated for entire sustained workload
5. **No mutex contention in ring**: All measured contention is from Go runtime, not the ring

## HTML Reports

Profile tests generate detailed HTML reports with full analysis:

```bash
# After running profile tests, view the report:
xdg-open ./integration-tests/output/report-latest.html
```

The HTML report includes:
- Test summary with pass/fail status
- Detailed metrics table (rate, deviation, drops)
- Top 5 functions per profile type
- Auto-generated recommendations
- Failed test details with logs

