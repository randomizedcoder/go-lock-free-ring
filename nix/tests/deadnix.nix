# nix/tests/deadnix.nix
#
# `deadnix` over every *.nix in the repo — unused lambda arguments, unused
# `let` bindings, dead `with` scopes. deadnix finds what is unused; statix
# (nix/tests/statix.nix) finds what is written the long way round.
#
# Not auto-fixable in CI on purpose: `deadnix --edit` rewrites the lambda
# pattern but not the call sites. Fix findings by hand, or mark a
# genuinely-required-but-unused argument with a leading underscore — deadnix
# treats that as intentional.
{
  pkgs,
  src,
}:

let
  versions = import ../versions.nix { inherit pkgs; };
in
pkgs.runCommand "go-lock-free-ring-deadnix"
  {
    nativeBuildInputs = [
      versions.deadnix
      pkgs.findutils
    ];
    inherit src;
  }
  ''
    cp -r $src/. ./repo && chmod -R +w ./repo
    cd ./repo
    mapfile -t files < <(find . -type f -name '*.nix' \
      -not -path './.git/*' | sort)
    # --fail turns findings into a non-zero exit; without it deadnix reports
    # and still succeeds, which would make this check permanently green.
    if ! deadnix --fail "''${files[@]}"; then
      echo "deadnix: dead Nix code found — remove the binding, or rename it" >&2
      echo "         with a leading underscore if it must stay in the pattern." >&2
      exit 1
    fi
    echo "deadnix: no dead code in ''${#files[@]} *.nix file(s)" > $out
  ''
