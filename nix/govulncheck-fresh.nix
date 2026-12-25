# nix/govulncheck-fresh.nix
#
# Networked half of the vulnerability check: govulncheck on the working tree
# against the live Go vulnerability database, plus `go mod verify`. The flake
# check (nix/tests/govulncheck.nix) is pure, so it only knows the pinned
# snapshot in nix/lib/govulndb.nix; this runner says what the snapshot does
# not know yet. A RUNNER, not a check: the check sandbox has no network.
#
#   nix run .#govulncheck-fresh     # report, exit 1 on any finding
{
  pkgs,
}:

let
  versions = import ./versions.nix { inherit pkgs; };
in
pkgs.writeShellApplication {
  name = "govulncheck-fresh";
  runtimeInputs = [
    versions.go
    versions.govulncheck
  ];
  text = ''
    if [[ ! -f go.mod ]]; then
      echo "run from the go-lock-free-ring repository root" >&2
      exit 2
    fi
    export GOTOOLCHAIN=local
    rc=0
    echo "==> go mod verify"
    go mod verify || rc=1
    echo "==> govulncheck"
    govulncheck ./... || rc=1
    exit "''${rc}"
  '';
}
