# nix/tests/gofmt.nix
#
# Fails if any .go file in the filtered source needs `gofmt`. This is the
# only check that does not use lib/mkGoTest.nix: it neither compiles anything
# nor needs the vendored dependency tree, so it reads the source directly
# from the store.
#
{
  pkgs,
  go,
  goSource,
  # Distinct derivation name for the v2 module's instance of this check.
  name ? "gofmt",
}:
pkgs.runCommand "go-lock-free-ring-${name}"
  {
    nativeBuildInputs = [ go ]; # provides gofmt
  }
  ''
    unformatted=$(gofmt -l ${goSource} || true)
    if [ -n "$unformatted" ]; then
      echo "gofmt needed on:" >&2
      echo "$unformatted" >&2
      echo "Run: gofmt -w <files> (or: make fmt)" >&2
      exit 1
    fi
    mkdir -p $out
    echo "check gofmt OK" >&2
  ''
