# nix/lint-tiers.nix
#
# The golangci-lint tier helpers, as writeShellApplication packages (ported
# from the xtcp2 repo). Defined once here and consumed by both the dev shell
# and the flake apps, so the command cannot drift between the two.
#
# No --timeout on any invocation: each tier config sets its own `run.timeout`
# and a CLI --timeout silently OVERRIDES it.
{ pkgs }:

let
  versions = import ./versions.nix { inherit pkgs; };

  rootGuard = name: ''
    if [ ! -f go.mod ]; then
      echo "${name}: must be run from the go-lock-free-ring repo root" >&2
      exit 2
    fi
  '';

  # `exec` so the tier's exit status is the wrapper's exit status with no
  # intervening shell — a pre-commit hook or CI step reads golangci-lint's
  # code directly (1 = findings, >1 = the tool itself failed).
  mkTier =
    {
      name,
      config,
      extraArgs ? [ ],
      extraInputs ? [ ],
    }:
    pkgs.writeShellApplication {
      inherit name;
      runtimeInputs = [ versions.golangci-lint ] ++ extraInputs;
      text = ''
        ${rootGuard name}
        exec golangci-lint run --config ${config} ${pkgs.lib.concatStringsSep " " extraArgs} ./...
      '';
    };
in
rec {
  # Tier 1 — the gating tier (nix/tests/default.nix test-lint). Named `lint`
  # for the command the user types.
  lint = mkTier {
    name = "lint";
    config = ".golangci.yml";
  };

  # Tier 2 — comprehensive: everything in Tier 1 plus the deeper linters
  # (nix/tests/lint-comprehensive.nix gates it).
  lint-comprehensive = mkTier {
    name = "lint-comprehensive";
    config = ".golangci-comprehensive.yml";
  };

  # Tier 1 with --fix. Writes to the working tree, so it is deliberately the
  # gating config and not the comprehensive one: auto-fixes land only for
  # findings CI would have blocked on anyway.
  lint-fix = mkTier {
    name = "lint-fix";
    config = ".golangci.yml";
    extraArgs = [ "--fix" ];
  };

  # Tier 1 restricted to the diff since HEAD~1. golangci-lint shells out to
  # git to resolve --new-from-rev, hence git in runtimeInputs.
  lint-new = mkTier {
    name = "lint-new";
    config = ".golangci.yml";
    extraArgs = [ "--new-from-rev=HEAD~1" ];
    extraInputs = [ pkgs.git ];
  };

  all = [
    lint
    lint-comprehensive
    lint-fix
    lint-new
  ];
}
