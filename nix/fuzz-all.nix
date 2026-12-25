# nix/fuzz-all.nix
#
# Every Go fuzz target in the module, found by `go test -list`, in two forms:
#
#   script  `fuzz-all` on PATH: the dev shell, `nix run .#fuzz-all` and
#           `make fuzz` run it from a checkout, with FUZZTIME etc. set by the
#           caller. Crashers land in the checkout's testdata/fuzz/, ready to
#           commit as regression seeds.
#   check   the same script in the sandbox at a short budget per target, so
#           `nix flake check` fuzzes again whenever the source changes. A
#           cached derivation does not fuzz again for unchanged source; use
#           the app for long runs.
#
# Source: nix/scripts/fuzz-all.bash (the shebang is dropped because
# writeShellApplication adds its own).
{
  pkgs,
  vendoredSource ? null,
  # Per-target budget for the check. 7 targets × 10s plus the instrumented
  # build of each package ≈ 2–3 minutes.
  checkFuzztime ? "10s",
  # "" for the stdlib-only v2 module (no vendor tree), plus a distinct
  # derivation name so -L logs read unambiguously next to the root's.
  goFlags ? "-mod=vendor",
  name ? "test-fuzz-all",
}:

let
  versions = import ./versions.nix { inherit pkgs; };
  script = pkgs.writeShellApplication {
    name = "fuzz-all";
    runtimeInputs = [
      versions.go
      pkgs.coreutils
      pkgs.findutils
      pkgs.gawk
    ];
    text = pkgs.lib.removePrefix "#!/usr/bin/env bash\n" (builtins.readFile ./scripts/fuzz-all.bash);
  };
in
{
  inherit script;
  check =
    pkgs.runCommand "go-lock-free-ring-${name}"
      {
        # go too: the builder runs `go version` itself, and only the script's
        # own wrapper puts its runtimeInputs on PATH.
        nativeBuildInputs = [
          script
          versions.go
        ];
        inherit vendoredSource;
      }
      ''
        set -euo pipefail
        cp -r "$vendoredSource" ./repo
        chmod -R u+w ./repo
        cd ./repo
        export HOME="$TMPDIR/home" GOTOOLCHAIN=local GOFLAGS=${goFlags} CGO_ENABLED=0
        export GOCACHE="$TMPDIR/go-cache"
        mkdir -p "$HOME" "$out/logs"
        go version > "$out/go-version.txt"
        FUZZTIME=${checkFuzztime} FUZZ_LOG_DIR="$out/logs" fuzz-all > "$out/fuzz-all.log" 2>&1 || {
          rc=$?
          cat "$out/fuzz-all.log" >&2
          exit "$rc"
        }
        tail -n 1 "$out/fuzz-all.log"
      '';
}
