# nix/lib/goSource.nix
#
# The repository without the files no Go build or lint reads: Markdown, the
# design documents and PDF under documentation/, the Nix tree, the flake
# lock, committed test-output artifacts, images and build results.
# Derivations built from it — the ring binary, the vendored source and every
# check — stay cached across a docs- or Nix-only change.
#
# Kept: every .go file (including all _test.go), go.mod, go.sum, LICENSE and
# the lint configurations the lint checks read from the repo root
# (.golangci.yml, .golangci-comprehensive.yml) plus statix.toml (the Nix
# lint check's scope configuration).
#
{ lib, src }:
let
  root = toString src;

  # Directories no Go tool or check descends into for source.
  dropDirs = [
    ".git"
    ".github"
    "bin"
    "documentation"
    "integration-tests/output"
    "nix"
  ];

  keepFiles = [
    ".golangci.yml"
    ".golangci-comprehensive.yml"
    "go.mod"
    "go.sum"
    "LICENSE"
    "statix.toml"
  ];

  keep =
    path: type:
    let
      rel = lib.removePrefix "${root}/" (toString path);
      base = baseNameOf rel;
    in
    if type == "directory" then
      !(builtins.elem rel dropDirs)
    else
      builtins.elem base keepFiles || lib.hasSuffix ".go" base;
in
lib.cleanSourceWith {
  inherit src;
  filter = keep;
  name = "go-lock-free-ring-go-source";
}
