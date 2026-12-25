# nix/packages.nix
#
# Tool lists for the go-lock-free-ring Nix flake.
#
# Three categories:
#   - nativeBuildInputs: build-time tools (used inside derivations)
#   - buildInputs: link/runtime libraries (the tree is pure Go, so empty)
#   - devTools: extras for the developer shell only
#
{ pkgs }:
let
  versions = import ./versions.nix { inherit pkgs; };
in
{
  nativeBuildInputs = [
    versions.go
    pkgs.git
    pkgs.cacert
  ];

  buildInputs = [ ];

  # Developer shell only. Goal: every contributor command works out of the box.
  devTools = with pkgs; [
    # Go ecosystem
    versions.go
    gopls
    go-tools # staticcheck
    versions.golangci-lint
    delve

    # Deep static analysis / security
    versions.gosec
    versions.govulncheck

    # Nix tooling
    versions.nixfmt
    versions.deadnix
    versions.statix
  ];
}
