# Improvement Plan — go-lock-free-ring

Status: complete 2026-12-25 · Source: full repository review (library, tests, benchmarks, docs, git state)
Scope: correctness fixes, documentation alignment, performance work, repository hygiene, and
Nix-based build/test support (Phase 5, implemented alongside this document). All 26 items are
fixed, measured-and-declined, or decided with recorded rationale; none remain open.

How to use this document: each item lists what/why/where and an acceptance criterion. Items are
ordered by priority *within* a phase; phases are ordered by risk-adjusted value. Check the box when
done and note the commit.

---

## Phase 1 — Library correctness fixes (highest priority)

### P1.1 `Writer` state leaks across successful writes — [x] **fixed (this change)**
Fixed via `state.onSuccess(config)` in the success path of all 7 strategies
(`backoffCount` is now an `atomic.Int32` so tests can assert on it); `FuzzWriterStrategies`
white-box asserts the reset (fails on the old code, mutation-tested).
**Where:** `strategies.go` (all strategy implementations), state carried in `writerState`.
**What:** `backoffCount` and `currentBackoff` are never reset when a write succeeds. Because a
`Writer` is long-lived:

- With `MaxBackoffs > 0` (the README's own example uses `1000`), `backoffCount` acts as a
  *lifetime* budget. After 1000 cumulative backoff cycles — possibly spread over days — every
  later `Write()` fails after `MaxRetries` attempts, permanently, until `Reset()` is called.
- In `writeWithAdaptiveBackoff`/`writeWithHybrid`, `currentBackoff` stays pinned at
  `MaxBackoffDuration` forever after one prolonged full period; all future backoffs start at
  10 ms instead of `BackoffDuration`.
- `writeWithAutoAdaptive` resets idle/warmup state on success but **not** `backoffCount`, so it has
  the same `MaxBackoffs` bug.

**Fix:** in every strategy's success path:
```go
if shard.write(value) {
    state.backoffCount = 0
    state.currentBackoff = config.BackoffDuration
    return true
}
```
**Accept:** a test that fills the ring, writes with bounded `MaxBackoffs` until failure, drains,
then verifies the *next* `Write()` still gets a full `MaxBackoffs` budget (fails today).
**Risk:** low — behavior only becomes more permissive.

### P1.2 `WriteWithBackoff` silently ignores `config.Strategy` — [x] **fixed (this change)**
Now dispatches through `resolveStrategy()`; `FuzzWriteWithBackoffStrategy` distinguishes
strategy behaviors via white-box state checks.
**Where:** `writer.go` `WriteWithBackoff`.
**What:** the method always behaves as `SleepBackoff`, yet the README's "Method 1" shows passing
`Strategy: ring.AdaptiveBackoff` to it. Users get a different strategy than they configured, with
no error.
**Fix (choose one):** dispatch through `resolveStrategy()` (it already exists and is exercised by
`Writer`), or drop the `Strategy` field from the method's contract and document that strategy
selection requires `NewWriter`.
**Accept:** `WriteWithBackoff` with a non-default `Strategy` either uses that strategy or returns
an error; README matches behavior.

### P1.3 Zero-value `WriteConfig` busy-sleeps forever — [x] **fixed (this change)**
`normalizeWriteConfig` (also called from `NewWriter`) clamps `MaxRetries`/backoff fields;
`FuzzWriteWithBackoffZeroConfig` writes a full ring from a zero-value config and drains it.

### P1.4 Capacity truncation contradicts the error text — [x] **fixed (this change)**
`NewShardedRing` now returns `ErrInvalidSize` when `totalCapacity % numShards != 0`
(`FuzzNewShardedRing` enforces the contract).

### P1.5 Size-1 shards silently overwrote unread data — [x] **fixed (this change, found by fuzzing)**
**Where:** `ring.go` `Shard.write`.
**What:** with `numShards == totalCapacity` (single-slot shards), a slot released by the consumer
has `seq == pos+1` — indistinguishable from "next position already written", so the write path
claimed it via CAS and overwrote unread data. Surfaced by `FuzzWriteDrain`
(crasher `887fbd70531ee986`, committed as a regression seed).
**Fix:** full-ness is now judged from `writePos-readPos` *before* consulting the slot seq
(`ring.go` `write`); the seq check only rejects genuinely-stale positions.

### P1.6 Stale `writePos` snapshots caused spurious write failures — [x] **fixed (this change, found by fuzzing)**
**Where:** `ring.go` `Shard.write` CAS loop.
**What:** after losing a CAS race, a writer's stale `writePos` copy made `seq != pos` look like a
full ring; `Write` returned `false` on a non-full shard. Surfaced by `FuzzConcurrentMPSC`.
**Fix:** re-load and retry (`continue`) instead of returning `false`; the full check is the
authoritative one.

### P1.7 `pos-readPos` uint64 underflow on a stale snapshot — [x] **fixed (this change, found by fuzzing)**
**Where:** `ring.go` `Shard.write`.
**What:** introduced while fixing P1.6 — if the consumer advances `readPos` past the writer's
snapshot, `pos-readPos` underflows and reports a phantom full ring. Caught by the fuzzer against
its own fix; guarded with a `pos < readPos` reload.

---

## Phase 2 — Documentation fixes (README accuracy)

### P2.1 Broken `NewWriter` example — [x] **fixed (this change)**
**Where:** README "Using Strategies", Method 2.
**What:** `writer := ring.NewWriter(ring, producerID, config)` — the first argument shadows the
package; should be the ring value `r` (as in Quick Start). Copy-pasting it fails to compile.
**Fix:** `ring.NewWriter(r, producerID, config)`; also fixed Method 3's five consecutive
`config :=` redeclarations (now one assignment plus commented alternatives) and Methods 3/4
reuse the earlier `config` binding.

### P2.2 Constructor signature mismatch — [x] **fixed (this change)**
**Where:** README "Constructor" section.
**What:** shows `func NewShardedRing(...) *ShardedRing`; actual signature returns
`(*ShardedRing, error)`.
**Fix:** signature updated, with the `ErrNotPowerOfTwo`/`ErrInvalidSize` conditions documented.

### P2.3 Stale synchronization table — [x] **fixed (this change)**
**Where:** README "Synchronization Strategy Summary".
**What:** the table claims write-claim uses `atomic.AddUint64`, but the code (correctly) uses
`CompareAndSwapUint64`; later README sections even describe the CAS migration. Update the table to
CAS so the doc is internally consistent.
**Fix:** write-claim row now says CAS (with retry semantics), publish row split into the plain
value store + the atomic `seq` publication store, read-advance row now shows the
`atomic.StoreUint64` the code performs. `AddUint64` remains only in the historical Design Note.

### P2.4 `ReadBatch` sample drift — [x] **fixed (this change)**
**Where:** README "Consumer Polling Loop".
**What:** the sample lacks the rotating start position and per-shard drain loop that the real
implementation has. Align the sample (or mark it as simplified).
**Fix:** the sample is now the shipped `ReadBatchInto` verbatim (rotating `readStartShard`, `&
r.mask`, buffer reuse), with a pointer to `ReadBatch` and a note on the single-consumer
contract; the adjacent `rand.Uint64() & r.mask` bullet was updated to the current
`nextRandom() & r.mask` (`random.go`). The `ShardedRing` struct listing now includes
`readStartShard` and "power of 2" as enforced rather than recommended.

**Accept (all of Phase 2):** every code block in the README compiles and matches the shipped API;
grep for `AddUint64`/`NewWriter(ring` returns nothing.
**Verified:** acceptance greps clean; the Quick Start block was extracted and compiled against
the module (`go vet` clean) in a scratch module.

---

## Phase 3 — Performance

### P3.1 Replace hot-path division with a mask — [x] **fixed (this change)**
**Where:** `ring.go` `write()`/`tryRead()` (`pos % s.size`).
**What:** integer division costs ~20–40 cycles vs ~1 for `&` on both the write and read hot
paths, at a ~30 ns/op baseline. `numShards` must already be a power of two; extend that to shard
capacity (require power-of-two `totalCapacity`, or per-shard capacity) and store `sizeMask`,
then `idx := pos & s.sizeMask`.
**Accept:** benchmarks show `BenchmarkWrite`/`BenchmarkTryRead` improvement; constructor rejects
non-qualifying sizes with a clear error; README "Configuration Recommendations" updated.
**Done (decision: power-of-two `totalCapacity`, not Lemire):** since `numShards` is already
power-of-two, requiring a power-of-two `totalCapacity` makes every per-shard capacity a
power-of-two and keeps the hot path a single AND — the conventional ring-buffer contract
(Disruptor, Vyukov MPMC) and the simplest to audit. Lemire multiply-shift would preserve
arbitrary sizes at the cost of a 128-bit multiply and extra state, for flexibility no known
caller used: `cmd/ring` already rounds `CalculateRingSize` up to a power of 2, and all in-tree
call sites used round decimal sizes for brevity, not intent. The P1.4 divisibility contract is
subsumed (a power of two divided by a power of two is exact). `ErrNotPowerOfTwo`'s message now
covers both arguments; `ErrInvalidSize` remains for zero/too-small capacity.
**Measured:** interleaved A/B (alternating before/after runs, 10 rounds each, `benchstat` — the
interleaving matters: sequential sessions drift by ~10% on this machine and can mask a 5%
signal in either direction): `BenchmarkWrite` 31.40n → 29.71n (**−5.35%, p=0.004**),
`BenchmarkTryRead` 30.27n → 28.86n (**−4.64%, p=0.000**).
**Call sites:** all test/bench capacities converted to power-of-two equivalents (400→512,
4000→4096, 10000→8192, 10⁶→2²⁰, 10⁷→2²³); `FuzzNewShardedRing`/`FuzzConcurrentMPSC`
oracles updated (new `validFuzzRing` derives power-of-two capacities — seeds now exercise MORE
aggressive size-1 shards, where the P1.5 bug lived); `-ringSize` flag doc notes the contract;
README constructor/config-table/implementation listings updated.
**Note:** pairs naturally with P1.4's divisibility decision — do them together.

### P3.2 `math/rand` → `math/rand/v2` — [x] **fixed (this change, made moot)**
**Where:** `strategies.go` (`writeWithRandomShard`, `writeWithAdaptiveBackoff`,
`writeWithHybrid`).
**What:** `rand.Int63()`/`rand.Float64()` predate the v2 package; v2 is faster, has no global
locking/seeding questions, and the toolchain already requires Go ≥ 1.25. Mechanical swap
(`rand.Int64()`, `rand.Float64()` from `math/rand/v2`).
**Resolution:** superseded — gosec's G404 pushed the code past both packages: `random.go` now
provides a crypto/rand-seeded splitmix64 stream (`nextRandom()`, `nextJitter()`), race-free,
~2 ns/call, with no global locking and no seeding questions; `math/rand` is gone from the
tree entirely.
**Accept:** `grep -rn '"math/rand"'` returns nothing; strategy tests still pass.

### P3.3 Slot-layout experiment (optional) — [x] **measured, declined (this change)**
**Where:** `ring.go` `slot`.
**What:** a slot is 24 bytes (`seq` + `any` header), so ~2.7 slots share a cache line and
producer/consumer touch adjacent slots. Padding a slot to 32/64 B isolates them at a 33–166 %
memory cost. Given the existing padding benchmarks found little impact for `[]*Shard`, treat as a
`bench-padding`-style experiment, not a committed change.
**Accept:** only land if `BenchmarkShardPadding`-style measurement shows a win on more than one
machine.
**Measured (interleaved A/B, 8 rounds, one machine — Threadripper 3945WX, go1.27.5):**
32 B padding: geomean −4.1 % but no comparison significant (Write p=0.083, TryRead p=0.368,
ProducerConsumer p=0.328, n=8); 64 B padding: geomean **+2.1 %** (all p≥0.33). The intra-shard
false-sharing theory also does not hold up: producer and consumer touch the *same* slot, not
adjacent ones — cross-shard isolation is already provided by heap allocation (as
`BenchmarkShardPadding` found for `[]*shard`). 33–166 % memory for an unproven ≤4 % trend fails
the acceptance bar (win on more than one machine); declined. Re-open only with a multi-machine
bench-padding-style study showing a consistent win.

---

## Phase 4 — Repository hygiene

### P4.0 `cmd/ring` was never committed — [x] **fixed (this change)**
**Where:** `.gitignore` line `ring`, files `cmd/ring/ring.go`, `cmd/ring/ring_test.go`.
**What:** the ignore pattern `ring` (meant for the root-level binary produced by
`go build ./...`) also matched the `cmd/ring/` *directory*, so the example app's
Go files were silently untracked — `cmd/ring/README.md` had been added before the
rule, masking the problem. A fresh clone could not build the example app, and
`make build-cmd`, `make run-cmd` and every integration test would fail.
**How it surfaced:** the first hermetic Nix build (`nix build .#ring`) failed with
"no Go files in …/cmd/ring" — the sandbox cannot see untracked files, which is
exactly what it is for. **Fix:** anchor the pattern (`/ring`) and track the
files. Lesson: anchor .gitignore patterns that collide with real directory names.

### P4.1 Untrack generated artifacts — [x] **fixed (this change)**
**Where:** `integration-tests/output/` (8 tracked files: 4 `logs/*.log`, 4 `report-*.html`).
**What:** the directory is in `.gitignore` but files were committed before the rule. Every test
run also dirties `report-latest.html`.
**Fix:** `git rm -r --cached integration-tests/output` and commit; keep the ignore rule.
**Done:** all 8 files untracked with `git rm -r --cached` (working-tree copies kept — the harness
recreates them on every run; the Nix sandbox checks were never affected since they build their
own tree).

### P4.2 Remove the committed ACM paper PDF — [x] **fixed (this change)**
**Where:** `documentation/2442516.2442527-Fast-Concurrent-Queues-for-x86-Processors.pdf` (928 KB).
**What:** a published ACM paper (DOI 10.1145/2442516.2442527). Committing it to a public repo is a
redistribution concern and bloats clones. Replace with the DOI link in `documentation/README` or
the Inspiration section of the README.
**Done:** `git rm`'d; the Inspiration section now cites the paper (Morrison & Afek, PPoPP '13)
with the DOI link.

### P4.3 Broaden `make clean` — [x] **fixed (this change)**
**Where:** `Makefile` `clean`.
**What:** `mem.out`, `go-lock-free-ring.test`, `*.prof`, `coverage.*` accumulate in the working
tree (ignored but never cleaned). Add them to `clean`.
**Done:** `clean` now removes `*.test *.prof *.pprof coverage.out coverage.html mem.out` (plus
the original `bin/` + `go clean`); verified with all five artifact types present.

### P4.4 Add CI — [x] **fixed (this change)**
**Where:** new `.github/workflows/ci.yml`.
**What:** the Makefile already provides `test`, `test-race`, `vet`, `lint` (and now the Nix checks
below). Wire them into a GitHub Actions workflow: `go vet`, `go test -race ./...`, golangci-lint,
`go test -short ./integration-tests/`, plus `nix flake check` on one runner for the Nix path.
**Accept:** PRs get the same gates as `make check` locally.
**Done:** two jobs, actionlint-clean. **go** job: gofmt check, `go vet`, `go test -race -short
./...` (rate-accuracy tests skip in -short: 3% tolerance is machine-timing sensitive, which is
why the repo's local pattern is `-short`), both golangci configs (v2.16.0, matching nix), gosec
(v2.30.0, matching nix). Uses `go-version-file: go.mod` — since the floor was brought forward to
1.27.5 (P4.5), the go and Nix jobs build with the same toolchain: floor == hermetic build == CI.
**nix** job: `nix flake check -L`
(all checks — 16 at P4.4, 24 after the P6.3 v2 wiring, the full `make nix-check` gate) plus a
guard that `integration-tests/output/` and PDFs never get re-committed (P4.1/P4.2 regression
protection). P6.3 additionally added the **v2** job (vet, race, both lint tiers, gosec for the
v2/ module, mirroring the Go job).

### P4.5 `go.mod` version policy — [x] **fixed (this change: floor = 1.27.5)**
**Where:** `go.mod` (`go 1.25.4`).
**What:** nothing in the code needs 1.25.4; a lower floor (e.g. `go 1.23`) widens the adopter
pool. Note that the Nix build uses nixpkgs' current Go (see `nix/versions.nix`), which must stay
≥ the `go.mod` directive. Decide the floor once, document it here.
**Decided (user directive: “bring go.mod forward”):** the floor now matches the toolchain pin —
`go 1.27.5` (was 1.25.4). One version everywhere: go.mod floor == nix toolchain (1.27.5) == CI
(`go-version-file: go.mod`). Adopter impact, accepted deliberately: toolchains older than 1.27.5
auto-download it under the default `GOTOOLCHAIN=auto` (verified: local 1.27.4 builds the module by
auto-switching); `GOTOOLCHAIN=local` users must install 1.27.5. A `toolchain go1.27.5` directive
is still rejected — it would force a download even when the installed toolchain already
satisfies the floor. go.sum is unchanged (no dependency changes), and the vendor hash held
(`nix build .#ring` passed without a hash mismatch), so nothing else moved.
**Historical (toolchain half, decided earlier, same change):** the Nix build pins the LATEST Go —
at minimum whatever nixpkgs unstable carries (`nix eval --raw nixpkgs#go.version`; 1.27.4 at
the time of writing). Currently `nix/versions.nix` pins **1.27.5** — upstream's latest stable
(`https://go.dev/dl/?mode=json`), one patch ahead of unstable. That patch is load-bearing, A/B-verified:
building `.#test-govulncheck` with nixpkgs' 1.27.4 **fails** — GO-2026-7052 is "reachable" via a
static-dispatch over-approximation (`fmt.Fprintf(&strings.Builder{…})` at
`integration-tests/strategy_runner.go:505` resolves `io.Writer` to every `Write` implementation,
including `net/http/internal/http2 chunkWriter` — the binary never serves HTTP), while 1.27.5
builds the same gate clean with an empty accepted set. Revert to `inherit (pkgs) go;` once the
nixpkgs input carries 1.27.5 (see the versions.nix comment for the full history).

---

## Phase 5 — Nix build & test support — [x] **implemented (this change)**

Goal: hermetic, cached, reproducible builds and test runs — the same environment on every
machine — structured like the `xtcp2` flake: a thin `flake.nix` orchestrator with every concern in
a modular `./nix/` tree.

### Design decisions
- **Inputs:** `nixpkgs` (nixos-unstable) + `flake-utils`; systems: `x86_64-linux` (aarch64-linux
  is a one-line addition once it can be verified).
- **Go toolchain:** nixpkgs `go` (1.27.x at time of writing — nixpkgs has EOL'd `go_1_25`), which
  satisfies the `go 1.27.5` directive. Pinned in `nix/versions.nix` as the single source of truth.
- **Vendoring:** one fixed-output `goModules` derivation shared by every check (`nix/lib/goModules.nix`),
  so `cmd/ring` + `integration-tests` dependencies (btree, pkg/profile, x/time, …) are fetched once
  and reused; the ring library itself is dependency-free.
- **Source filtering:** `nix/lib/goSource.nix` keeps only `.go`/`go.mod`/`go.sum`/`LICENSE` —
  docs, the PDF, `integration-tests/output/` and `bin/` stay out of the sandbox, and Go
  derivations remain cached across docs-only changes.
- **Sandbox specifics discovered during design:** `-race` requires `CGO_ENABLED=1` (stdenv's cc
  is used); the integration executor shells out to `go build` itself, so integration checks run
  with `go` on PATH, `GOFLAGS=-mod=vendor`, `GOPROXY=off`, `GOTOOLCHAIN=local` and a writable
  `GOCACHE`; `FindProjectRoot()` walks up to `go.mod`, which the copied tree provides.
- **Prerequisites landed with this phase:** the tree is now gofmt-clean, `make lint`
  (golangci-lint) passes for the first time (`.golangci.yml` added; 13 tooling findings fixed),
  and `go vet ./...` is clean. A later pass removed all lint exclusions and suppressions:
  test code now satisfies errcheck/unused directly (checked `Read`/`Wait` calls, blank-underscore
  padding fields), the false-sharing and writer benchmarks share extracted skeleton helpers
  (measured loops unchanged — verified by re-running them), and `.golangci.yml` /
  `.golangci-comprehensive.yml` carry **no** exclusion rules.

### Delivered structure
```
flake.nix              thin orchestrator — imports ./nix, exports outputs (+ nixfmt formatter)
nix/
├── default.nix        aggregator: packages, checks, apps, devShells
├── versions.nix       pinned tools + goVendorHash (single source of truth)
├── packages.nix       build inputs / dev tools
├── devshell.nix       `nix develop` environment (+ ring-help)
├── binaries.nix       the cmd/ring binary (buildGoModule, CGO_ENABLED=0)
├── bench.nix          `nix run .#bench` — fresh, uncached library benchmarks
├── fuzz-all.nix       fuzz-all script + sandbox check (`make fuzz`, `nix run .#fuzz-all`)
├── lint-tiers.nix     lint shell helpers (lint / lint-comprehensive / lint-fix / lint-new)
├── govulncheck-fresh.nix  `nix run .#govulncheck-fresh` — live vulndb between pin bumps
├── lib/
│   ├── goSource.nix   source filter (Go files only)
│   ├── goModules.nix  shared vendor/ tree
│   ├── govulndb.nix   pinned offline Go vulnerability-database snapshot
│   └── mkGoTest.nix   shared sandbox runner for all checks
├── scripts/
│   └── fuzz-all.bash  discover-and-fuzz every Fuzz* target
├── tests/             one file per check (imported into checks + packages)
└── README.md          target table, caching notes, workflow
```

### Targets
| Command | What it does |
|---|---|
| `nix develop` | pinned dev shell (go, gopls, staticcheck, golangci-lint, delve, nixfmt) |
| `nix build .#ring -L` | build `cmd/ring` hermetically (pure Go, static) |
| `nix build .#test-go-unit -L` | ring library tests (`make test` equivalent) |
| `nix build .#test-go-unit-all -L` | `go test -short ./...` across all packages |
| `nix build .#test-go-race -L` | race-detector tests (CGO_ENABLED=1, short mode) |
| `nix build .#test-go-vet -L` | `go vet ./...` |
| `nix build .#test-lint -L` | `golangci-lint run ./...` (sandboxed, vendored) |
| `nix build .#test-lint-comprehensive -L` | tier-2 linters (`.golangci-comprehensive.yml`) |
| `nix build .#test-sec -L` | gosec, two-pass (see below) |
| `nix build .#test-govulncheck -L` | govulncheck vs a pinned offline vulndb |
| `nix build .#test-fuzz-all -L` | every Fuzz* target, 10 s each in the sandbox |
| `nix build .#test-deadnix -L` | deadnix over the Nix tree (also `.#test-statix`, `.#test-nix-fmt`) |
| `nix build .#test-gofmt -L` | fails if any file needs `gofmt` |
| `nix build .#test-datagen -L` | full data-generator suite incl. rate tests (~30 s) |
| `nix build .#test-integration-smoke -L` | 3 s end-to-end smoke test (builds + runs cmd/ring) |
| `nix build .#test-integration-quick -L` | 4×5 s quick matrix (1–8 producers, 10–50 Mb/s) |
| `nix flake check -L` | everything above, cached |
| `make fuzz` / `nix run .#fuzz-all` | fuzz every target from the checkout (`FUZZTIME=…`) |
| `nix run .#govulncheck-fresh` | govulncheck vs the *live* vulndb (pin-bump alerting) |
| `nix run .#bench` | fresh library benchmarks (`-- <pattern>`, `BENCHTIME=…` env) |
| `nix fmt` | format the Nix tree (nixfmt) |

**Accept (met):** `nix flake check` passes from a clean store; every check is individually
addressable via `nix build .#<name> -L`; vendor hash updates are a one-line change in
`nix/versions.nix` after dependency bumps.

### Deep static analysis & fuzzing (this change)
Ported the xtcp2 deep-analysis layer on top of the build/checks above:

- **`fuzz_test.go`** — 7 contract-encoding fuzz targets (construction, write/drain,
  `ReadBatchInto`, every writer strategy, `WriteWithBackoff` dispatch, zero-value config,
  concurrent MPSC). Crashers are committed under `testdata/fuzz/` as regression seeds; the
  library bugs they found are P1.5–P1.7 above. `nix/scripts/fuzz-all.bash` discovers targets
  via `go test -list`, so new `Fuzz*` functions are picked up without editing a list.
- **Lint tier 2** — `.golangci-comprehensive.yml` (gocyclo, funlen, dupl, goconst, prealloc,
  unconvert, nakedret, misspell, gocritic, revive); 41 findings fixed, incl. a real
  `exitAfterDefer` bug in `cmd/ring`. Shell helpers via `nix run .#lint{,-comprehensive,-fix,-new}`.
- **gosec, full rules, no path excludes** — every finding fixed in code: `math/rand` replaced by a
  crypto/rand-seeded splitmix64 stream (`random.go`, ~2 ns/call, race-free), integer conversions
  behind a `positiveUint64` guard (which also fixed a real latent bug: `-ringSize=-100` used to
  wrap to ~2⁶⁴), and the integration harness confined to `os.Root` (0750 dirs, 0600 files, root
  -relative paths) so G301/G304/G306/G703 no longer apply. The single in-source `#nosec G204`
  marks the harness's `exec` of the system under test — gosec's taint analysis flags any
  config-derived argument (verified against gosec 2.30.0), which is the harness's purpose.
  The pprof analyzer no longer shells out at all: it parses profiles with the vendored
  `github.com/google/pprof/profile` (output verified to match `go tool pprof -top`).
- **govulncheck, offline-pinned** — `nix/lib/govulndb.nix` snapshots the Go vulndb at a fixed
  commit, so the check is pure. The one finding seen (GO-2026-7052, stdlib http2 trailer CPU
  issue) was fixed by pinning go 1.27.5 in `nix/versions.nix` (upstream dist hash; nixpkgs'
  recipe is identical between 1.27.4/1.27.5 apart from version+hash); the `accepted` set is
  empty. `nix run .#govulncheck-fresh` alerts between pin bumps.
- **Nix hygiene** — deadnix (unused bindings), statix (antipatterns; scope in `statix.toml`),
  `nixfmt --check` — plus `nix fmt` via a wrapper that formats the tree rather than stdin.
  The sandbox surfaced real flake bugs while building this layer (missing `src = self`, a
  `runCommand` writing to `$out` after `mkdir -p $out`, bare-nixfmt stdin reads).

### Maintenance notes
- After changing `go.mod`/`go.sum`: rebuild once, copy the `got: sha256-…` hash from the error
  into `versions.nix` `goVendorHash`.
- Checks print their log to stderr on failure (`-L`), and succeed into `$out/test.log` for
  inspection.

### Data-generator pacing fix (found by the P4.4 CI work — 10 Mbps measured 9.4–9.6 Mb/s under parallel-build load)
`TestDataGeneratorRateAccuracy/10Mbps_5sec` (3% tolerance) was green on a quiet machine but red
under the flake check's all-core derivation load. Root cause in `data-generator.go`, not the
environment: the limiter path (`rate.Limiter.Wait`) is budget-neutral in its token math but its
timers fire late by the OS timer quantum, and the consumer's wait grows to interval+quantum
each cycle — a systematic deficit of quantum/interval that grows with load. At 10 Mbps (859
pkt/s, 1.16 ms interval) that measured 4–6%; the 2 Mbps case (171 pkt/s, 5.8 ms) stays <1%.
The generator's own time-based pacing path (absolute target times) is drift-free by
construction — but its 1000 pkt/s threshold accidentally excluded exactly the 859 pkt/s case.
Fix: lower the pacing threshold to 500 pkt/s (a rate where the limiter's quantum deficit stays
< 3%). The 10 Mbps case now measures **10.00 Mb/s, 0.00% deviation**, idle or under all-core
compile load (3 modules × 300 packages built in parallel as the pressure repro). This is the
exact class of bug CI exists to catch: it only appeared when the machine was loaded.

---

## Phase 6 — API nice-to-haves (post-1.0 direction) — [x] **implemented (this change)**
(P6.3 was decided here and then *executed* as the `v2/` module in the same change set —
see its entry below and `documentation/api-decisions.md`.)

### P6.1 Document the single-consumer contract loudly — [x] **fixed (this change)**
`TryRead`/`ReadBatchInto` mutate `readStartShard` non-atomically; a second consumer goroutine is
a data race nothing detects. Add a package-level `doc.go` stating the MPSC contract, and doc
comments on every consumer method ("must be called from exactly one goroutine"). Optionally add a
debug-only atomic tripwire guard.
**Done:** `doc.go` added (owns the package comment now) with a dedicated "Single-consumer
contract" section — why the race is undetectable (fairness bug, not memory-safety, so the race
detector stays silent) and the full producer/consumer method list; every consumer method
(`TryRead`, `ReadBatch`, `ReadBatchInto`) carries the one-goroutine note pointing at doc.go.
The tripwire guard was skipped: an atomic per consumer call costs real hot-path nanoseconds in
release builds, and behind a build tag it would guard only the binaries that opt in — doc +
contract tests of the exported API (P6.4) cover the same ground without the cost.

### P6.2 Context-aware blocking write — [x] **fixed (this change)**
`WriteWithBackoff` with `MaxBackoffs: 0` can block forever with no bail-out. Add
`WriteWithBackoffContext(ctx, …)` checking `ctx.Done()` between backoff cycles.
**Done:** `WriteWithBackoffContext(ctx, producerID, value, config)` added. The ctx's Done
channel rides in `writerState` (`ctxDone <-chan struct{}`); all seven strategies check
`state.canceled()` at the top of each backoff cycle — one predictable nil-check per cycle on
the plain paths (never per attempt), one non-blocking receive on the context path. An
already-done ctx fails fast without attempting; nil ctx is treated as `context.Background()`
(a ctx whose `Done()` is nil is indistinguishable from no ctx — correct, since it can never
be canceled). Tests: fail-fast, all-strategies bail-out (each strategy in a subtest — the
check cannot silently go missing from a new strategy), unblock-under-cancel (SpinThenYield,
MaxBackoffs 0), nil/Background parity, timeout-budget shape. `BenchmarkWriterVsWriteWithBackoff`
gained a context sub-benchmark: ~parity with plain `WriteWithBackoff` (the delta is the single
`ctx.Done()` call per invocation). **Oracle hardening found during verification:** the fuzz
smoke surfaced a pre-existing false-FAIL in `FuzzWriterStrategies`' final episode — it raced a
drain goroutine against the writer's 6 × 50µs budget, and the fuzz engine's 24-worker scheduler
load can starve the drainer past the budget (the failing input passes standalone). Rewritten
deterministically: a full-ring write must burn *exactly* 6 backoffs (a lifetime-budget leak
would bail earlier — the actual P1.1 regression signature), then a drained-ring write must
succeed and reset the budget to 0. Strictly stronger invariant, no goroutine race; 4 × 25s
fuzz runs clean after the rewrite.

### P6.3 Generics API (v2 candidate) — [x] **decided (v2 direction, this change) — EXECUTED as v2/ (this change)**
`Ring[T]` would eliminate the `any` boxing guidance entirely and give compile-time type safety.
Could coexist with the current API; benchmarks would need a generics variant to compare against.
**Decided — evidence in [documentation/api-decisions.md](documentation/api-decisions.md).** A
faithful generics port of `ring.go` was benchmarked interleaved against the shipped core
(30 process iterations, paired medians, one binary for all variants):
`Ring[*packet]` −11.0% (24/30 wins); `Ring[any]` **+0.8% = exact parity** with the shipped
any core; `Ring[uint64]` −43.5% vs shipped+uint64 (30/30 — boxing eliminated). Conclusions:
(1) v1.x keeps the `any` core — `Ring[T]` cannot be added alongside without duplicating the
CAS protocol, and two implementations of the same memory-ordering code double the fuzz-fix
surface; (2) v2 converts the core to `Ring[T]` and preserves the v1 API free of charge via
`type ShardedRing = Ring[any]` + a `NewShardedRing` wrapper (parity proven above); typed users
opt into `Ring[MyType]` for −11%…−43%; (3) v2 re-runs the full fuzz suite as its acceptance
gate. The benchmark harness is ~150 lines, documented in the decision record rather than
vendored (vendoring it would re-create the two-implementations problem).
**Executed (this change):** `v2/` — a nested Go module
(`github.com/randomizedcoder/go-lock-free-ring/v2`, stdlib-only, so no vendor tree) holding
`Ring[T]` + `type ShardedRing = Ring[any]` + `NewShardedRing` wrapper + `NewRing[T]`, with the
full v1 test/fuzz/bench/example suites carried over (the code is the v1 tree with the value type
parameterized — nothing else changed; every P1.x fix is in the port). Acceptance gates re-run on
the shipped conversion: all 7 fuzz oracles clean (corpus + 30s each, `-race`); parity re-verified
interleaved A/B vs the v1 core (geomean −3.7%, all p≥0.64); a slim in-repo harness ships as v2's
`BenchmarkGenericRing` (`make bench-v2`). Gates: `nix/tests/v2.nix` adds 9 checks (unit, race,
vet, gofmt, both lint tiers, gosec, govulncheck with an empty accepted set, fuzz-all) — `nix
flake check` now runs 25 — and CI grows a `v2` job mirroring the Go job. See v2/README.md for the
migration path (an import-path swap; zero code change via the alias).

### P6.4 API surface trim + discoverability — [x] **fixed (this change)**
Unexport `Shard` (exported but fully unexported methods; no legitimate user interaction). Add
`example_test.go` (`Example*` functions) so pkg.go.dev shows the Quick Start. Consider an external
`package ring_test` suite that exercises only the exported API.
**Done:** `Shard` → `shard` (17 references across ring.go + white-box tests; no external
package referenced it — `cmd/ring` only uses `*ShardedRing`; the type comment records the
rationale). New `example_test.go` (package `ring_test`, named-import convention per
goimports): `ExampleNewShardedRing`, `ExampleShardedRing_TryRead`, `ExampleShardedRing_ReadBatchInto`
(the sync.Pool shape), `ExampleNewWriter`, `ExampleShardedRing_WriteWithBackoffContext` — all with
`// Output:` so they run as tests. New `external_api_test.go` (package `ring_test`): compiles
against the exported surface only — creation contract incl. power-of-two errors, MPSC end-to-end
with per-producer FIFO check, all three write modes, Writer + all six config presets,
empty-ring behavior. By construction it cannot reference internals, so it also guards the
unexport. Repository Layout in README.md updated (doc.go, example/external tests, fuzz,
random.go, CI, both lint configs, documentation/ tree).

### P6.5 README split — [x] **fixed (this change)**
1054 lines on the front page. Move "Implementation Challenges", "Performance Testing" profile
deep-dives and the benchmark tables into `documentation/`, keeping the front page scannable.
**Done:** README 1105 → 563 lines. Moved: data structures + CAS walkthrough + memory-management
integration + sync summary + design trade-offs + the implementation challenge log →
`documentation/implementation.md` (write/tryRead listings now the verbatim shipped code, P6.4
`shard` naming applied); test-category inventory + benchmark inventory + reference results →
`documentation/testing.md`; the whole Performance Testing section → `documentation/performance.md`.
Front page keeps: Quick Start, Background, Architecture Overview, API Design (now including
`WriteWithBackoffContext`), Retry Strategies + config guidance, Running Tests + Nix how-to,
Repository Layout, Inspiration, License — each moved section replaced by a two-line pointer.
All internal + cross-file anchors verified (`#retry-strategies`, `#testing`,
`#performance-at-a-glance`, `../README.md#…` back-links).

---

## Sequencing recommendation

Executed in this order; every step (plus the optional P3.3 experiment, measured and declined)
completed as of 2026-12-25. Kept as a record, not a plan:

1. P1.1 → P1.4 (correctness; P1.4 pairs with P3.1's power-of-two decision)
2. P2.1–P2.4 (docs accuracy; mechanical)
3. P4.1–P4.4 (hygiene + CI; CI can reuse the Nix checks)
4. P3.1 → P3.2 (perf; benchmarks before/after via `nix run .#bench`)
5. Phase 6 items as capacity allows.
