# nix/lib/goModules.nix
#
# Produces a derivation containing the go-lock-free-ring Go module dependencies
# as a vendor/ tree. Reused by every Nix check that needs Go deps inside the
# sandbox, so the (fixed-output) module download happens once.
#
# The `vendorHash` MUST be updated after dependency changes. On a fresh
# checkout:
#   nix build .#ring -L
# then paste the `got: sha256-…` value into versions.nix's goVendorHash slot.
#
{
  pkgs,
  src,
  vendorHash,
}:

let
  versions = import ../versions.nix { inherit pkgs; };

  # buildGoModule exposes `goModules` — a derivation containing the populated
  # vendor/ tree. No subPackages restriction: checks and lint need the full
  # module graph (cmd/ring and integration-tests included), not only what the
  # binary links.
  parent = (pkgs.buildGoModule.override { inherit (versions) go; }) {
    pname = "go-lock-free-ring";
    version = "vendored";
    inherit src vendorHash;
    env.CGO_ENABLED = "0";
    doCheck = false;
  };
in
{
  inherit (parent) goModules;

  # Convenience: a writable source tree with vendor/ already populated.
  vendoredSource = pkgs.runCommand "go-lock-free-ring-vendored-source" { } ''
    cp -r ${src}/. $out
    chmod -R +w $out
    cp -r ${parent.goModules} $out/vendor
  '';
}
