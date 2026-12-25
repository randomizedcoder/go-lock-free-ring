# Nix builds, tests, and benchmarks

Run commands from the repository root. [flake.nix](../flake.nix) is a thin
orchestrator; everything it exposes is assembled here from the modules in this
directory. Tool versions are pinned in [versions.nix](versions.nix) and the
locked flake inputs. The flake currently exports `x86_64-linux` only.

## Choose a workflow

| Goal | Command from the repository root |
|---|---|
| Enter the pinned development environment | `nix develop` (then `ring-help`) |
| Build the example application | `nix build .#ring -L` |
| Run the library unit tests | `nix build .#test-go-unit -L` |
| Run the race-detector tests | `nix build .#test-go-race -L` |
| Run go vet / golangci-lint / gofmt | `nix build .#test-go-vet -L` (`.#test-lint`, `.#test-gofmt`) |
| Run the comprehensive lint tier | `nix build .#test-lint-comprehensive -L` |
| Security-scan (gosec) | `nix build .#test-sec -L` |
| Check reachable CVEs (offline vulndb) | `nix build .#test-govulncheck -L` |
| Fuzz every target (10s each) | `nix build .#test-fuzz-all -L` |
| Fuzz for real, from the checkout | `nix run .#fuzz-all` / `make fuzz` (`FUZZTIME=…`) |
| Lint / autofix the Nix tree | `nix build .#test-deadnix -L` (`.#test-statix`, `.#test-nix-fmt`) |
| Run the full data-generator suite | `nix build .#test-datagen -L` |
| Run the end-to-end smoke test | `nix build .#test-integration-smoke -L` |
| Run the quick integration matrix | `nix build .#test-integration-quick -L` |
| Run every registered check | `nix flake check -L` |
| Measure library benchmarks | `nix run .#bench` (`-- <pattern>`, `BENCHTIME=…`) |
| Format the Nix tree | `nix fmt` |

All checks are cached: a successful result is reused until its inputs change,
and a failing check replays its log to stderr (the `-L` flag), with the full
log also kept at `$out/test.log` on success.

## What each check does

| Check | Contents |
|---|---|
| `test-go-unit` | `go test -count=1 .` — the ring library (`make test` equivalent) |
| `test-go-unit-all` | `go test -short ./...` — every package; skips rate tests and integration matrices |
| `test-go-race` | `go test -race -short ./...` — race detector (needs `CGO_ENABLED=1`, provided) |
| `test-go-vet` | `go vet ./...` |
| `test-lint` | `golangci-lint run ./...` with the repo's `.golangci.yml` |
| `test-lint-comprehensive` | tier 2: `.golangci.yml` plus gocyclo, funlen, dupl, goconst, prealloc, unconvert, nakedret, misspell, gocritic, revive (`.golangci-comprehensive.yml`) |
| `test-sec` | gosec security scan, default rules, no path excludes: the integration harness reads and writes through `os.Root`, library/tool code guards its own conversions, and the one in-source `#nosec G204` marks the harness's `exec` of the system under test — gosec's taint analysis flags any config-derived argument, which is the harness's purpose ([tests/gosec.nix](tests/gosec.nix)) |
| `test-govulncheck` | govulncheck against a pinned offline copy of the Go vulndb ([lib/govulndb.nix](lib/govulndb.nix)); findings must be in the `accepted` set to pass (currently empty — [versions.nix](versions.nix) pins go 1.27.5, which fixed the one finding seen so far) |
| `test-fuzz-all` | every `Fuzz*` target discovered via `go test -list`, 10s each ([fuzz-all.nix](fuzz-all.nix)) |
| `test-deadnix` | deadnix — unused bindings/arguments in the Nix tree |
| `test-statix` | statix — Nix antipatterns (scope configured in [../statix.toml](../statix.toml)) |
| `test-nix-fmt` | `nixfmt --check` over every `*.nix` — the CI gate for `nix fmt` |
| `test-datagen` | full data-generator suite including the ~30s rate tests; the smoothness oracle is skipped in the sandbox (it needs a quiet machine — [tests/default.nix](tests/default.nix)) |
| `test-integration-smoke` | builds `bin/ring` inside the sandbox and runs the 3s smoke config |
| `test-integration-quick` | the quick matrix: 1–8 producers, 10–50 Mb/s, 4 × 5s tests |
| `test-gofmt` | fails if any `.go` file needs `gofmt` |

### v2 module checks (`nix/tests/v2.nix`)

The `v2/` module (the `Ring[T]` generics conversion) is a nested Go module —
the root checks do not compile it — so it carries its own set with the same
bar ([tests/v2.nix](tests/v2.nix)). It is stdlib-only (`go mod vendor`
refuses: "no dependencies to vendor"), so its checks run from the filtered
source with `GOFLAGS` cleared instead of a vendor tree:

| Check | Contents |
|---|---|
| `test-v2-unit` | `go test -count=1 ./...` — the full v2 suite |
| `test-v2-race` | the same under `-race` (CGO provided) |
| `test-v2-vet` | `go vet ./...` |
| `test-v2-lint` / `test-v2-lint-comprehensive` | both golangci tiers, reading v2's own config copies |
| `test-v2-gosec` | gosec over the v2 tree |
| `test-v2-govulncheck` | the offline-vulndb gate for v2's call graph (same empty `accepted` set) |
| `test-v2-gofmt` | `gofmt -l` over the v2 source |
| `test-v2-fuzz-all` | every Fuzz target in the v2 module, 10s each (same discovery script as the root) |

That makes 25 checks across both modules (`nix flake check`).

## Module map

| Module | Purpose |
|---|---|
| [default.nix](default.nix) | aggregator: `packages`, `checks`, `apps`, `devShells` |
| [versions.nix](versions.nix) | pinned tools and the Go vendor hash |
| [packages.nix](packages.nix) | build inputs and dev-shell tool lists |
| [devshell.nix](devshell.nix) | `nix develop` environment |
| [binaries.nix](binaries.nix) | the `ring` binary (`buildGoModule`, `CGO_ENABLED=0`) |
| [bench.nix](bench.nix) | the `nix run .#bench` script |
| [fuzz-all.nix](fuzz-all.nix) | the fuzz-all script + sandbox check (`nix run .#fuzz-all`, `make fuzz`) |
| [lint-tiers.nix](lint-tiers.nix) | lint shell helpers (`nix run .#lint`, `.#lint-comprehensive`, `.#lint-fix`, `.#lint-new`) |
| [govulncheck-fresh.nix](govulncheck-fresh.nix) | `nix run .#govulncheck-fresh` — checks the live vulndb between snapshot bumps |
| [lib/goSource.nix](lib/goSource.nix) | source filter — keeps Go-relevant files only |
| [lib/goModules.nix](lib/goModules.nix) | shared vendor/ tree (one fixed-output download) |
| [lib/mkGoTest.nix](lib/mkGoTest.nix) | shared sandbox runner for all checks |
| [tests/](tests/) | one file per concern, aggregated in [tests/default.nix](tests/default.nix) |

## Maintenance

**After changing go.mod / go.sum** the vendor hash must be updated:

```console
$ nix build .#ring -L
… error: hash mismatch in fixed-output derivation …
… specified: sha256-AAAA…
         got:    sha256-XXXX…
```

Paste the `got:` value into [versions.nix](versions.nix) `goVendorHash` and
rebuild.

Note the vendor tree follows the *import closure*, not just go.mod: adding the
first import of an already-required module (this happened when `cmd/ring` was
newly tracked — btree/pkg/profile were listed in go.mod all along) also changes
the hash. Same recovery: build, read `got:`, paste.

**Sandbox notes**, for when a new check misbehaves:

- Checks run with `GOFLAGS=-mod=vendor`, `GOPROXY=off`, `GOTOOLCHAIN=local`,
  a writable `GOCACHE` and `HOME`, and (except for the race check)
  `CGO_ENABLED=0`.
- The integration executor builds `bin/ring` itself via `go build`, which is
  why those checks keep the whole vendored tree and inherit the environment
  above.
- `nix build .#<check>` uses the Git source view: stage new files
  (`git add`) before building, or use `nix build path:.#<check>` during
  development to include untracked files.
- Benchmarks deliberately run outside the sandbox (they measure wall-clock
  time); `nix run .#bench` reproduces the pinned toolchain but not a fixed
  CPU frequency — use `benchstat` over repeated runs for comparisons.

**Adding a check**: add a file under `tests/`, wire it into
`tests/default.nix` via `mkGoTest` (or a custom derivation, like `gofmt`),
and it appears in both `checks` and `packages` automatically.
