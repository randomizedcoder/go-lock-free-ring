# nix/devshell.nix
#
# Developer environment. `nix develop` lands here.
#
# Goals:
#   - Every contributor tool already on PATH (go, gopls, staticcheck,
#     golangci-lint, delve, gosec, govulncheck, deadnix, statix, nixfmt)
#   - Helper entry point discoverable via `ring-help`
#   - No magic env vars — keep the shell predictable
#
{
  pkgs,
  lintTiers ? [ ],
  fuzz-all ? null,
}:
let
  packages = import ./packages.nix { inherit pkgs; };

  # Shell-entry banner. A writeShellApplication rather than a shellHook
  # function so its bash is shellcheck'd like everything else.
  ringHelp = pkgs.writeShellApplication {
    name = "ring-help";
    runtimeInputs = [ pkgs.coreutils ];
    text = ''
      cat <<'EOF'

      go-lock-free-ring dev shell
      ============================

      Tests (Makefile):
        make test                  Library unit tests
        make test-race             Race detector (library)
        make test-race-all         Race detector (all packages)
        make lint                  golangci-lint
        make check                 fmt, vet, test, short benches

      Tests and builds (Nix — hermetic, cached):
        nix build .#ring -L                     Build the cmd/ring binary
        nix build .#test-go-unit -L             Library unit tests
        nix build .#test-go-race -L              Race detector tests
        nix build .#test-integration-smoke -L   3s end-to-end smoke test
        nix build .#test-fuzz-all -L            Every fuzz target (10s each)
        nix flake check -L                      Every registered check

      Fuzzing:
        fuzz-all                   Every fuzz target (FUZZTIME=… to override)
        nix run .#fuzz-all         Same, without entering the shell
        make fuzz                  Same, via the Makefile

      Deep static analysis:
        lint                       Tier 1 lint (.golangci.yml)
        lint-comprehensive         Tier 2 lint (.golangci-comprehensive.yml)
        lint-fix                   Tier 1 with --fix
        lint-new                   Tier 1, new findings since HEAD~1
        nix run .#govulncheck-fresh  Live vulnerability database

      Benchmarks:
        make bench                 All library benchmarks
        nix run .#bench            Fresh benchmarks (BENCHTIME=… to override)
        go install golang.org/x/perf/cmd/benchstat@latest
                                   benchstat old.txt new.txt — compare runs

      Formatting:
        gofmt -l .                 List unformatted Go files
        nix fmt                    Format the Nix tree

      Full target list: nix/README.md and `make help`
      EOF
    '';
  };
in
pkgs.mkShell {
  packages =
    packages.devTools
    ++ [ ringHelp ]
    ++ lintTiers
    ++ (pkgs.lib.optionals (fuzz-all != null) [ fuzz-all ]);
  shellHook = ''
    echo "go $(go version | cut -d' ' -f3) — run ring-help for commands"
  '';
}
