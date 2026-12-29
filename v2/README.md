# go-lock-free-ring/v2 — the generic core

`Ring[T]` is the v2 API: the same sharded lock-free MPSC ring buffer as
[v1](../README.md), with the value type parameterized. The conversion is the
executed form of the [P6.3 decision record](../documentation/api-decisions.md)
— that document holds the experiment, the benchmark methodology and the data
that motivated every choice below.

## Why v2

- **Compile-time type safety** — `TryRead` returns `T`, not `any`; a
  `Ring[uint64]` cannot hold a string.
- **No boxing for value payloads** — `Ring[uint64]` stores the value in the
  slot, not a heap-allocated interface: 0 B/op, 0 allocs/op where the `any`
  core boxes every write (measured −43.5% on write+read pairs).
- **Typed pointers are faster, not slower** — `Ring[*packet]` skips the
  interface conversion on write and the type assertion on read (measured
  −11.0%).
- **`Ring[any]` costs nothing** — the v1 API is preserved *by alias*, and the
  parity was measured (+0.8%, n=30 paired medians): the generic core
  instantiated with `any` is the v1 core.

## Migrating from v1

Change the import path — that is the whole migration for the common case:

```diff
- import ring "github.com/randomizedcoder/go-lock-free-ring"
+ import ring "github.com/randomizedcoder/go-lock-free-ring/v2"
```

`NewShardedRing`, `Write`, `TryRead`, `ReadBatch`, `ReadBatchInto`, `Writer`,
`WriteWithBackoff`, `WriteWithBackoffContext` and every `WriteConfig` preset
keep their signatures against `Ring[any]`:

```go
type ShardedRing = Ring[any]                       // alias, not a new type
func NewShardedRing(total, shards uint64) (*Ring[any], error)
```

Because `ShardedRing` is an alias, a `*Ring[any]` you obtain from `NewRing`
works everywhere a v1 `*ShardedRing` was expected, and vice versa. The one
behavioral difference: values returned by `TryRead` on a `Ring[any]` still
need type assertions, exactly as in v1.

## New code: prefer `NewRing[T]`

```go
r, err := ring.NewRing[uint64](1024, 8)   // or *packet, or your own type
r.Write(1, 42)
v, ok := r.TryRead()                      // v is uint64 — no assertion
```

## What is identical

The CAS protocol, the sequence-number slot lifecycle, the power-of-two
shard/capacity contract (`pos & sizeMask` indexing), the single-consumer
contract for `TryRead`/`ReadBatch*` (see [doc.go](doc.go)), all seven retry
strategies, the splitmix64 stream, and every correctness fix from the v1
history (IMPROVEMENTS.md P1.1–P1.7) — the code is the v1 tree with the value
type parameterized; nothing else changed.

## Reader fan-out (multiple consumers)

`NewReader` partitions the shards into contiguous blocks; reader g of
`groups` owns block g, so every shard still has exactly one draining
goroutine and the lock-free per-shard read path is unchanged:

```go
r0, _ := r.NewReader(0, 2)   // owns shards [0, S/2)
r1, _ := r.NewReader(1, 2)   // owns shards [S/2, S)
items := r1.ReadBatch(1000)   // typed: []T
```

Each `Reader[T]` carries its own single-consumer contract (one
goroutine per reader); ring-level consumer methods must not run while
readers are active. Consumer-side metrics are atomic, so multiple
readers account into one container. Measured on the 24-thread class
(5 ms cadence, 1450-byte packets): sustained rate is
`min(offered, N × wakeRate × maxItems × packetBits)` through N=8 —
2,320 Mb/s per reader (see the v1 README's reader-fan-out section for
the map).

## Metrics (opt-in)

The v1 metrics API carries over, with a typed container:

```go
r.EnableMetrics()                  // once, immediately after construction
m := r.Metrics()                   // *Metrics[T]; nil until enabled
snap := m.Snapshot()               // MetricsSnapshot (typed derivation of Writes)
```

Per-shard CAS failures, slot contention, stale snapshots, full rejections,
reads and drain saturation — same semantics as v1 (success path untouched,
failure-path nil checks when disabled, double-enable panics, late enable
undercounts; see
[DESIGN-DIAGNOSTIC-INSTRUMENTATION.md](../documentation/DESIGN-DIAGNOSTIC-INSTRUMENTATION.md)).

## Gates

The module is held to the same bar as v1, wired through the same Nix flake
(`nix/tests/v2.nix`) and CI (`v2` job): unit, race, vet, gofmt, both
golangci-lint tiers, gosec and govulncheck. `nix flake check` runs all of
them (24 checks total across both modules). The full v1 fuzz suite was
re-run against the generic core as the acceptance gate (all seven targets
plus the seed corpus, clean under `-race`).

## Benchmarks

`make bench-v2` (or `go -C v2 test -bench=GenericRing -benchmem`) runs the
typed-vs-`any` comparison in one process. The rigorous multi-run numbers and
their methodology live in the
[decision record](../documentation/api-decisions.md).

## Status

v1 (the root module) remains the primary API and keeps receiving fixes; v2
is the forward direction decided in P6.3. When v2 graduates to the default,
this module moves to the repository root with a `v2.x` tag.
