# nix/versions.nix
#
# Pinned tool versions for the go-lock-free-ring Nix flake.
#
# Single source of truth — every other module reads from here. Changing a
# version here propagates to the dev shell, build derivations and checks.
#
{ pkgs }:

{
  # Go toolchain as nixpkgs packages it. nixpkgs has EOL'd go_1_25, so this is
  # the current release line; it must stay >= go.mod's `go` directive
  # (1.27.5 today — the floor was brought forward to match this pin; see
  # IMPROVEMENTS.md P4.5 for the decision record).
  #
  # The pinned nixpkgs still ships 1.27.4, which govulncheck flags for
  # GO-2026-7052 (excessive CPU in ReverseProxy http2 trailer forwarding;
  # fixed in 1.27.5). The finding is a static-dispatch over-approximation —
  # govulncheck resolves fmt.Fprintf(&strings.Builder{…}) in
  # integration-tests/strategy_runner.go:505 to every io.Writer.Write in the
  # stdlib, including net/http/internal/http2 chunkWriter — the binary never
  # serves HTTP — but the gate has no accepted set, so the toolchain moves:
  # nix/versions.nix pins 1.27.5 (the nixpkgs recipe is identical between the
  # two versions apart from version+hash) until the nixpkgs input carries
  # 1.27.5; then revert to `inherit (pkgs) go;`.
  #
  # Toolchain policy (see IMPROVEMENTS.md P4.5): build with the LATEST Go —
  # at minimum whatever nixpkgs unstable carries
  # (`nix eval --raw nixpkgs#go.version`; 1.27.4 at the time of writing) —
  # so 1.27.5 (upstream's latest stable, https://go.dev/dl/?mode=json) until
  # nixpkgs catches up.
  go = pkgs.go.overrideAttrs (_: {
    version = "1.27.5";
    src = pkgs.fetchurl {
      url = "https://go.dev/dl/go1.27.5.src.tar.gz";
      hash = "sha256-cri6xmlmaxpycG8HA7q/iTbzFhg6/UzcR5rbKlmzR3k=";
    };
  });

  # Static analysis
  inherit (pkgs) golangci-lint;

  # Deep static analysis: gosec (security), govulncheck (against the offline
  # database in lib/govulndb.nix), deadnix + statix (the Nix tree itself).
  inherit (pkgs)
    gosec
    govulncheck
    deadnix
    statix
    ;

  # Nix formatting (`nix fmt`)
  inherit (pkgs) nixfmt;

  # vendor/ tree hash for the module dependencies of cmd/ring and
  # integration-tests (btree, pkg/profile, x/time, …). The ring library
  # itself is dependency-free.
  #
  # Update after changing go.mod/go.sum:
  #   nix build .#ring -L
  # …and paste the `got: sha256-…` value from the hash-mismatch error here.
  goVendorHash = "sha256-/NEmQoeX7f2LmDVmjPecz9n7b+Uqxv5PoCU7uUeCN/o=";
}
