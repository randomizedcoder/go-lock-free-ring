# nix/tests/lint-comprehensive.nix
#
# Tier 2 lint: everything in .golangci.yml plus the deeper linters
# (gocyclo, funlen, dupl, goconst, prealloc, unconvert, nakedret, misspell,
# gocritic, revive). Findings fail the build; the exclusions live in
# .golangci-comprehensive.yml, each with a reason.
#
#   nix build .#test-lint-comprehensive -L
{
  pkgs,
  vendoredSource,
  # "" for the stdlib-only v2 module (no vendor tree to use)
  goFlags ? "-mod=vendor",
}:

let
  versions = import ../versions.nix { inherit pkgs; };
in
pkgs.runCommand "go-lock-free-ring-lint-comprehensive"
  {
    nativeBuildInputs = [
      versions.go
      versions.golangci-lint
    ];
    inherit vendoredSource;
  }
  ''
    mkdir -p $out
    cp -r $vendoredSource ./repo && chmod -R +w ./repo
    cd ./repo
    export HOME=$(mktemp -d)
    export CGO_ENABLED=0
    export GOFLAGS=${goFlags}
    export GOTOOLCHAIN=local
    # Timeout comes from .golangci-comprehensive.yml (run.timeout); a CLI
    # --timeout would override it silently.
    golangci-lint run --config .golangci-comprehensive.yml ./... > $out/lint.txt 2>&1 \
      || (cat $out/lint.txt && exit 1)
    echo "lint-comprehensive: no findings" > $out/summary.txt
  ''
