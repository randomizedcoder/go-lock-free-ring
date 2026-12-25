# nix/binaries.nix
#
# The cmd/ring example application — the repository's single executable.
# Built with the pinned Go, CGO_ENABLED=0 (pure Go, static).
#
{
  pkgs,
  src,
  version ? "unstable",
}:
let
  versions = import ./versions.nix { inherit pkgs; };
in
{
  ring = (pkgs.buildGoModule.override { inherit (versions) go; }) {
    pname = "ring";
    inherit version;
    inherit src;
    vendorHash = versions.goVendorHash;
    subPackages = [ "cmd/ring" ];
    env.CGO_ENABLED = "0";
    doCheck = false;

    meta = with pkgs.lib; {
      description = "Producer/consumer example app for go-lock-free-ring";
      mainProgram = "ring";
      license = licenses.mit;
    };
  };
}
