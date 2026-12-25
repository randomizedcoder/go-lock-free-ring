# nix/tests/govulncheck.nix
#
# Known vulnerabilities reachable from this repository's code, by govulncheck
# against an offline snapshot of the Go vulnerability database
# (nix/lib/govulndb.nix), so the check is pure and its result changes only
# when the code, the Go toolchain or the snapshot does. A finding the code
# reaches fails the build unless it is in `accepted` below.
#
# The snapshot ages; `nix run .#govulncheck-fresh` checks the working tree
# against the live database, and moving the pin in nix/lib/govulndb.nix brings
# what it finds into this check.
{
  pkgs,
  vendoredSource,
  # "" for the stdlib-only v2 module (no vendor tree to use)
  goFlags ? "-mod=vendor",
}:

let
  versions = import ../versions.nix { inherit pkgs; };
  db = import ../lib/govulndb.nix { inherit pkgs; };

  # Reachable findings accepted for now, each with why and what removes it.
  # Keep this short: an entry is a known exposure, not a suppression.
  accepted = {
    # GO-2026-7052 (excessive CPU in ReverseProxy http2 trailer forwarding)
    # was reachable under the pinned go1.27.4 via a static-dispatch
    # over-approximation: fmt.Fprintf(&strings.Builder{…}) at
    # integration-tests/strategy_runner.go:505 resolves io.Writer to every
    # Write implementation, including net/http/internal/http2 chunkWriter —
    # the binary never serves HTTP. It was fixed by the 1.27.5 toolchain pin
    # (nix/versions.nix) instead of an accepted entry: keep the gate maximally
    # strict. Keep the shape of this set: the next reachable finding goes here
    # with why + what removes it.
  };
  acceptedJSON = builtins.toJSON (builtins.attrNames accepted);
in
pkgs.runCommand "go-lock-free-ring-govulncheck"
  {
    nativeBuildInputs = [
      versions.go
      versions.govulncheck
      pkgs.jq
    ];
    inherit vendoredSource;
  }
  ''
    cp -r $vendoredSource ./repo && chmod -R +w ./repo
    cd ./repo
    export HOME=$(mktemp -d)
    export CGO_ENABLED=0
    export GOFLAGS=${goFlags}
    export GOTOOLCHAIN=local
    mkdir -p $out
    # Text report for people, JSON stream for the gate. A finding is
    # reachable when its trace starts at a function.
    govulncheck -db file://${db} ./... > $out/govulncheck.txt 2>&1 || true
    govulncheck -db file://${db} -format json ./... > $out/govulncheck.json
    jq -r 'select(.finding and .finding.trace[0].function) | .finding.osv' \
      "$out/govulncheck.json" | sort -u > "$out/reachable"

    echo '${acceptedJSON}' | jq -r '.[]' | sort -u > accepted
    comm -23 $out/reachable accepted > $out/unaccepted
    comm -13 $out/reachable accepted > $out/stale

    cat $out/govulncheck.txt
    if [ -s $out/stale ]; then
      echo "accepted but no longer reachable, remove from nix/tests/govulncheck.nix:"
      cat $out/stale
    fi
    if [ -s $out/unaccepted ]; then
      echo "FAIL: reachable vulnerabilities not in the accepted list:"
      cat $out/unaccepted
      exit 1
    fi
  ''
