# nix/tests/v2.nix
#
# Checks for the v2 module (v2/): the Ring[T] generics conversion of the
# library (P6.3 decision record — documentation/api-decisions.md in the
# v1 tree). v2/ is a nested Go module with its own go.mod, so the root
# checks do not compile it; this file gives it the same gate bar as the
# root module: unit, race, vet, gofmt, both lint tiers, gosec and
# govulncheck.
#
# The module is stdlib-only — `go mod vendor` refuses with "no dependencies
# to vendor" — so there is no vendor tree: every check runs from the
# filtered source with GOFLAGS cleared and GOPROXY=off (nothing to fetch,
# still hermetic).
#
# The source filter (nix/lib/goSource.nix) is reused as-is: v2/ carries
# the same per-file set the root keeps (the two golangci configs, go.mod,
# LICENSE and every .go file).
#
{
  pkgs,
  lib,
  src, # the repository root; the checks read the v2/ subtree
}:

let
  versions = import ../versions.nix { inherit pkgs; };

  v2Source = import ../lib/goSource.nix {
    inherit lib;
    src = src + "/v2";
  };

  mkGoTest = import ../lib/mkGoTest.nix {
    inherit pkgs;
    vendoredSource = v2Source;
    inherit (versions) go;
    goFlags = "";
  };
in
{
  # Full unit suite (the v2 module is one package; no -short matrix needed —
  # its tests run in seconds even under -race).
  test-v2-unit = mkGoTest {
    name = "v2-unit";
    command = "go test -v -count=1 ./...";
  };

  # Race detector over the whole v2 suite.
  test-v2-race = mkGoTest {
    name = "v2-race";
    command = "go test -v -race -count=1 ./...";
    cgo = true;
  };

  test-v2-vet = mkGoTest {
    name = "v2-vet";
    command = "go vet ./...";
  };

  # Both lint tiers read v2's own copies of .golangci.yml /
  # .golangci-comprehensive.yml (kept by the source filter).
  test-v2-lint = mkGoTest {
    name = "v2-lint";
    command = "golangci-lint run ./...";
    extraNativeBuildInputs = [ versions.golangci-lint ];
  };

  test-v2-lint-comprehensive = import ./lint-comprehensive.nix {
    inherit pkgs;
    vendoredSource = v2Source;
    goFlags = "";
  };

  test-v2-gosec = import ./gosec.nix {
    inherit pkgs;
    vendoredSource = v2Source;
    goFlags = "";
  };

  # Reachable-vulnerability gate. v2 has no third-party dependencies, so the
  # only source is the pinned stdlib — but reachability is decided per call
  # graph, and v2's is not the root's. Same offline snapshot, same empty
  # accepted set: keep the gate maximally strict (P4.5 policy).
  test-v2-govulncheck = import ./govulncheck.nix {
    inherit pkgs;
    vendoredSource = v2Source;
    goFlags = "";
  };

  test-v2-gofmt = import ./gofmt.nix {
    inherit pkgs;
    goSource = v2Source;
    inherit (versions) go;
    name = "v2-gofmt";
  };

  # Every Fuzz target in the v2 module (same seven oracles as the root —
  # the decision record's acceptance gate for the generic core), short
  # budget in the sandbox; `nix run .#fuzz-all` from v2/ for long runs.
  test-v2-fuzz-all =
    (import ../fuzz-all.nix {
      inherit pkgs;
      vendoredSource = v2Source;
      goFlags = "";
      name = "v2-fuzz-all";
    }).check;
}
