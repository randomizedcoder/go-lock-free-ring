# nix/default.nix
#
# Aggregator. Returns the per-system attribute set consumed by flake.nix.
#
# Every check derivation lands in both `checks` (nix flake check) and
# `packages` (nix build .#<name> -L), matching the xtcp2 convention.
#
{
  pkgs,
  lib,
  src,
}:

let
  versions = import ./versions.nix { inherit pkgs; };

  # The repository filtered to what Go builds and lint reads.
  goSource = import ./lib/goSource.nix { inherit lib src; };

  # Vendored dependency tree shared by every check; also exposes a writable
  # source+vendor copy the checks run against.
  goModules = import ./lib/goModules.nix {
    inherit pkgs;
    src = goSource;
    vendorHash = versions.goVendorHash;
  };
  inherit (goModules) vendoredSource;

  binaries = import ./binaries.nix {
    inherit pkgs;
    src = goSource;
  };

  tests = import ./tests {
    inherit pkgs lib;
    inherit vendoredSource;
    inherit goSource;
    inherit src;
  };

  bench = import ./bench.nix { inherit pkgs vendoredSource; };

  lintTiers = import ./lint-tiers.nix { inherit pkgs; };

  fuzzAll = import ./fuzz-all.nix { inherit pkgs; };

  govulncheckFresh = import ./govulncheck-fresh.nix { inherit pkgs; };

  devshell = import ./devshell.nix {
    inherit pkgs;
    lintTiers = lintTiers.all;
    fuzz-all = fuzzAll.script;
  };
in
{
  packages = {
    inherit (binaries) ring;
    default = binaries.ring;
  }
  // tests;

  checks = tests;

  apps = {
    bench = {
      type = "app";
      program = lib.getExe bench;
    };
    fuzz-all = {
      type = "app";
      program = lib.getExe fuzzAll.script;
    };
    lint = {
      type = "app";
      program = lib.getExe lintTiers.lint;
    };
    lint-comprehensive = {
      type = "app";
      program = lib.getExe lintTiers.lint-comprehensive;
    };
    lint-fix = {
      type = "app";
      program = lib.getExe lintTiers.lint-fix;
    };
    lint-new = {
      type = "app";
      program = lib.getExe lintTiers.lint-new;
    };
    govulncheck-fresh = {
      type = "app";
      program = lib.getExe govulncheckFresh;
    };
  };

  devShells.default = devshell;
}
