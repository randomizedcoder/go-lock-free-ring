#
# flake.nix — go-lock-free-ring
#
# Thin orchestrator. Every concern lives under ./nix/ and is wired up here.
# See ./nix/README.md for the target table and per-check details.
#
# Quick references:
#   nix develop                      # pinned dev shell (go, golangci-lint, staticcheck, benchstat)
#   nix build .#ring -L             # build the cmd/ring binary (pure Go, static)
#   nix build .#test-go-unit -L     # ring library unit tests
#   nix build .#test-go-race -L     # race-detector tests (CGO_ENABLED=1)
#   nix build .#test-integration-smoke -L   # 3s end-to-end smoke test
#   nix build .#test-integration-quick -L   # 4x5s quick matrix
#   nix flake check -L              # every registered check, cached
#   nix run .#bench                 # fresh library benchmarks (BENCHTIME=… to override)
#   nix fmt                         # format the Nix tree (nixfmt)
#
{
  description = "go-lock-free-ring — lock-free sharded MPSC ring buffer";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs =
    {
      self,
      nixpkgs,
      flake-utils,
    }:
    flake-utils.lib.eachSystem [ "x86_64-linux" ] (
      system:
      let
        pkgs = import nixpkgs { inherit system; };
        inherit (nixpkgs) lib;

        aggregator = import ./nix {
          inherit pkgs lib;
          src = self;
        };
      in
      {
        inherit (aggregator)
          packages
          checks
          apps
          devShells
          ;
        # A wrapper rather than plain pkgs.nixfmt: `nix fmt` with no path
        # arguments invokes the formatter bare, and nixfmt's bare mode reads
        # stdin (deprecated) — formatting nothing. The wrapper formats every
        # *.nix under the invocation directory instead, and passes explicit
        # paths (`nix fmt nix/default.nix`) straight through.
        formatter = pkgs.writeShellApplication {
          name = "nixfmt-all";
          runtimeInputs = [
            pkgs.nixfmt
            pkgs.findutils
          ];
          text = ''
            if [ $# -gt 0 ]; then
              exec nixfmt "$@"
            fi
            find . -type f -name '*.nix' -not -path './.git/*' -print0 | xargs -0 nixfmt
          '';
        };
      }
    );
}
