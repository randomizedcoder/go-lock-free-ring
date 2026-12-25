# nix/bench.nix
#
# `nix run .#bench` — fresh, uncached library benchmarks.
#
# Benchmarks must run OUTSIDE the Nix sandbox (they measure wall-clock time),
# so this is a script, not a check. It reproduces the sandbox environment
# (vendored deps, no proxy, local toolchain, private GOCACHE) so the numbers
# come from the pinned toolchain, then runs `go test -bench` on the library
# package.
#
# Usage:
#   nix run .#bench                    all benchmarks, 1s each
#   nix run .#bench -- Write           benchmark pattern "Write"
#   BENCHTIME=3s nix run .#bench      longer runs
#
{
  pkgs,
  vendoredSource,
}:
let
  versions = import ./versions.nix { inherit pkgs; };
in
pkgs.writeShellApplication {
  name = "bench";
  runtimeInputs = [ versions.go ];
  text = ''
    pattern="''${1:-.}"
    benchtime="''${BENCHTIME:-1s}"

    work=$(mktemp -d)
    trap 'rm -rf "$work"' EXIT

    cp -r ${vendoredSource}/. "$work/repo"
    chmod -R +w "$work/repo"
    cd "$work/repo"

    export HOME="$work/home"
    mkdir -p "$HOME"
    export GOCACHE="$work/gocache"
    export GOFLAGS=-mod=vendor
    export GOPROXY=off
    export GOTOOLCHAIN=local
    export CGO_ENABLED=0

    go test -bench="$pattern" -benchtime="$benchtime" -benchmem -run='^$' .
  '';
}
