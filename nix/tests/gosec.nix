# nix/tests/gosec.nix
#
# Security scan via gosec, full default rules, no exclusions: every finding
# is fixed in code (os.Root-contained paths, 0750/0600 permissions, guarded
# int→uint64 conversions, crypto/rand-seeded randomness). The only #nosec
# marker in the tree is the single harness exec that must run the system
# under test (integration-tests/executor.go), marked in source with the
# reason and why no code shape can satisfy the rule (G204 accepts literal
# arguments only).
#
# `mkdir -p $out` at the top makes $out a directory — write files under
# it, never to $out itself.
#
#   nix build .#test-sec -L
{
  pkgs,
  vendoredSource,
  # "" for the stdlib-only v2 module (no vendor tree to use)
  goFlags ? "-mod=vendor",
}:

let
  versions = import ../versions.nix { inherit pkgs; };
in
pkgs.runCommand "go-lock-free-ring-sec"
  {
    nativeBuildInputs = [
      versions.go
      versions.gosec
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

    gosec -fmt=text ./... > $out/gosec.txt 2>&1 || {
      rc=$?
      cat $out/gosec.txt
      exit "$rc"
    }
    grep "^  Issues" $out/gosec.txt > $out/summary.txt
    cat $out/summary.txt
  ''
