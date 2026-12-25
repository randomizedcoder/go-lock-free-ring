# API Decision: Generics `Ring[T]` vs the `any` core (P6.3)

**Status: EXECUTED — shipped as the v2/ module (Ring[T]).** This record
holds the experiment, the data, and the migration path; v2/README.md documents
the result. The v1 tree at the repository root is unchanged and remains the
primary API.

The decision's acceptance gates were re-run on the shipped conversion:

- **Fuzz suite:** all seven v1 oracles (corpus + 30s fuzzing each) clean on
  the generic core, including under `-race` — the P1.1–P1.7 regression
  history is preserved by the port.
- **Parity re-verified:** interleaved A/B (8 rounds, BenchmarkWrite /
  TryRead / ProducerConsumer) of the v1 `any` core vs v2 `Ring[any]`:
  geomean −3.7%, every comparison insignificant (p ≥ 0.64) — parity, as
  predicted by the `Ring[any]` row below.
- **Gates:** v2 is wired into the Nix flake (`nix/tests/v2.nix`) and CI
  (`v2` job) with the same bar as the root module: unit, race, vet, gofmt,
  both lint tiers, gosec, govulncheck (empty accepted set).

## Question

The shipped `ShardedRing` stores `any` values. A `Ring[T]` would give
compile-time type safety and eliminate the "store pointers, not values"
boxing guidance. Would converting cost performance? Is it even compatible
with the current API?

## Experiment

A faithful generics port of `ring.go` was written (identical slot/seq/CAS
protocol, identical `sizeMask` hot path, identical rotating single consumer;
only the value type parameterized) and benchmarked against the shipped core
in one binary, so every variant shares build flags, CPU state and thermal
drift. Each process iteration measured all five variants; 30 iterations were
paired within-iteration (paired medians absorb machine noise). Payloads:

- `*packet` — pointer, the recommended usage today (no boxing in either core)
- `uint64` — value payload (boxes in the `any` core)

AMD Ryzen Threadripper PRO 3945WX (12C/24T), go1.27.5, ring 2²⁰/8 shards,
paired `Write`+`TryRead` per op.

## Results (paired medians, n=30 process iterations)

| Comparison | Median delta | Wins | Meaning |
|---|---|---|---|
| `Ring[*packet]` vs shipped+pointer | **−11.0%** | 24/30 | typed generics is *faster*: no iface conversion on write, no type assertion on read |
| `Ring[any]` vs shipped+pointer | **+0.8%** | 14/30 | **exact parity** — a generic core instantiated with `any` costs nothing |
| `Ring[uint64]` vs shipped+uint64 | **−43.5%** | 30/30 | value payloads stop boxing — the documented boxing guidance disappears |
| `Ring[uint64]` vs `Ring[*packet]` | −1.8% | 16/30 | value and pointer instantiations are interchangeable |

Pooled medians: shipped+ptr 28.8 ns, `Ring[*packet]` 25.5 ns, `Ring[any]`
29.9 ns, shipped+uint64 45.8 ns, `Ring[uint64]` 25.8 ns per write+read pair.

## Decision

1. **v1.x keeps the `any` core.** The shipped API is fast for its documented
   usage (pointer payloads) and `Ring[T]` cannot be added *alongside* it
   without duplicating the CAS protocol — two implementations of the same
   subtle memory-ordering code is a correctness-audit liability (every fuzz
   fix would have to land twice). **This is why v2 lives in v2/, a nested
   module, rather than the root tree: v1 stays intact, fixable, and
   independently releasable while v2 exists.**
2. **v2 converts the core to `Ring[T]` and preserves the v1 API by alias.**
   The parity result (`Ring[any]` ≈ shipped core) makes this free:

   ```go
   type ShardedRing = Ring[any]                       // identical method set
   func NewShardedRing(total, shards uint64) (*Ring[any], error)  // wrapper
   ```

   Every existing call site compiles unchanged (`Write`, `TryRead`,
   `ReadBatchInto`, `Writer`, configs all keep their signatures for `T=any`),
   and typed users opt into `Ring[MyType]` for the −11% (pointers) to −43%
   (values) wins. `Writer`/strategies parameterize the same way; the
   `WriterFunc` signature gains the type parameter.

3. **v2 must re-run the full fuzz suite against the generic core** — the
   port passes the roundtrip + concurrent-MPSC invariants under `-race`, but
   the shipped fuzz oracles (P1.1–P1.7 history) are the real acceptance gate.
   **Done on execution (see the status block above).**

## Reproducing the benchmark

The harness is ~150 lines and not vendored (it would be a second
implementation to maintain — exactly what the decision avoids): a scratch
module whose `genring` package is `ring.go` with the value type
parameterized, plus five benchmarks (`AnyPtr`, `GenPtr`, `GenAny`, `AnyVal`,
`GenVal`) doing paired `Write`+`TryRead` in a loop with `ReportAllocs`.
Interleave by running all five in one `go test` invocation per process
iteration (`-benchtime=1s`), ≥30 iterations, and compare paired medians —
pooled medians on this class of machine overstate certainty (session drift
hits variants unevenly; the paired form cancels it).

Results above: 2026-01, go1.27.5, commit state at P6.3 closure
(IMPROVEMENTS.md). Execution A/B re-verified 2026-12, same toolchain.

A slimmed, in-repo version of this harness ships with v2 as
`BenchmarkGenericRing` (v2/generics_bench_test.go): the four payloads in one
process, `make bench-v2`. The original multi-process harness stays
un-vendored — `BenchmarkGenericRing` is for trend-spotting within a run; the
cross-run paired-median protocol above is the evidence bar.
