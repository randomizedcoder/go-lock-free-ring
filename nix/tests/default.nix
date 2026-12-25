# nix/tests/default.nix
#
# Aggregator for all flake checks. Every derivation here lands in BOTH
# `checks` (so `nix flake check` runs it) and `packages` (so it is
# individually addressable as `nix build .#<name> -L`).
#
{
  pkgs,
  lib,
  vendoredSource,
  goSource,
  src,
}:
let
  versions = import ../versions.nix { inherit pkgs; };

  mkGoTest = import ../lib/mkGoTest.nix {
    inherit pkgs vendoredSource;
    inherit (versions) go;
  };

  fuzzAll = import ../fuzz-all.nix { inherit pkgs vendoredSource; };

  # The v2 module (v2/, Ring[T]) carries its own gate set — same bar as the
  # root module (see v2.nix for why it is a separate source tree).
  v2 = import ./v2.nix { inherit pkgs lib src; };
in
{
  # Ring library unit tests — `make test` equivalent.
  test-go-unit = mkGoTest {
    name = "go-unit";
    command = "go test -v -count=1 .";
  };

  # All packages in short mode: skips the long-running data-generator rate
  # tests and the full integration matrices (they get their own checks).
  test-go-unit-all = mkGoTest {
    name = "go-unit-all";
    command = "go test -v -short -count=1 ./...";
  };

  # Race detector across all packages (short mode for the same reason).
  # Requires CGO_ENABLED=1 — the race runtime needs the C toolchain.
  test-go-race = mkGoTest {
    name = "go-race";
    command = "go test -v -race -short -count=1 ./...";
    cgo = true;
  };

  # Static analysis.
  test-go-vet = mkGoTest {
    name = "go-vet";
    command = "go vet ./...";
  };

  # golangci-lint with the repo's .golangci.yml (kept by goSource).
  test-lint = mkGoTest {
    name = "lint";
    command = "golangci-lint run ./...";
    extraNativeBuildInputs = [ versions.golangci-lint ];
  };

  # Tier 2: everything in .golangci.yml plus gocyclo, funlen, dupl, goconst,
  # prealloc, unconvert, nakedret, misspell, gocritic, revive
  # (.golangci-comprehensive.yml).
  test-lint-comprehensive = import ./lint-comprehensive.nix {
    inherit pkgs vendoredSource;
  };

  # Security scan via gosec; exclusions justified in nix/tests/gosec.nix.
  test-sec = import ./gosec.nix {
    inherit pkgs vendoredSource;
  };

  # Reachable known vulnerabilities, against a pinned offline database
  # (nix/lib/govulndb.nix). `nix run .#govulncheck-fresh` checks the live
  # database between snapshot bumps.
  test-govulncheck = import ./govulncheck.nix {
    inherit pkgs vendoredSource;
  };

  # Every Go fuzz target (nix/fuzz-all.nix), 10s each in the sandbox.
  # `nix run .#fuzz-all` / `make fuzz` for long runs from a checkout.
  test-fuzz-all = fuzzAll.check;

  # Nix static analysis: content of the Nix tree, not just its layout
  # (nix-fmt below). deadnix = unused bindings/arguments.
  test-deadnix = import ./deadnix.nix {
    inherit pkgs src;
  };
  # statix = Nix antipatterns; scope configured in statix.toml.
  test-statix = import ./statix.nix {
    inherit pkgs src;
  };
  # Layout: `nixfmt --check` — the CI gate for `nix fmt`.
  test-nix-fmt = import ./nix-fmt.nix {
    inherit pkgs src;
  };

  # Full data-generator suite including the rate tests (~30s; the slowest
  # unit suite, so it caches on its own). DATAGEN_SKIP_SMOOTHNESS: the
  # interval-variance oracle needs a quiet machine, which this sandbox is
  # not (the other checks build in parallel on the same runner); the
  # aggregate-rate contract still runs. See the test's comment for the
  # observed failure mode.
  test-datagen = mkGoTest {
    name = "datagen";
    command = "DATAGEN_SKIP_SMOOTHNESS=1 go test -v -count=1 ./data-generator/";
  };

  # End-to-end: builds bin/ring inside the sandbox (the executor shells out
  # to `go build`) and runs the 3s smoke configuration.
  test-integration-smoke = mkGoTest {
    name = "integration-smoke";
    command = "go test -v -count=1 -run '^TestIntegrationSmoke$' ./integration-tests/";
  };

  # The quick matrix: 1–8 producers, 10–50 Mb/s, 4 × 5s tests.
  test-integration-quick = mkGoTest {
    name = "integration-quick";
    command = "go test -v -count=1 -run '^TestIntegration$' ./integration-tests/ -args -testset=quick";
  };

  # gofmt cleanliness — fails listing any file that needs formatting.
  # Runs against the filtered Go source; needs no vendoring or compilation.
  test-gofmt = import ./gofmt.nix {
    inherit pkgs goSource;
    inherit (versions) go;
  };
}
// v2
