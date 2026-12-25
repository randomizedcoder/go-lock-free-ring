# nix/tests/statix.nix
#
# `statix check` over every *.nix in the repo — Nix antipatterns
# (manual inherit, useless parens, redundant `rec`, …).
#
# Lint scope is configured in the repo-root statix.toml. statix takes its
# ignore list as repeated `-i` flags; `-i vendor .git` is a usage error.
{
  pkgs,
  src,
}:

let
  versions = import ../versions.nix { inherit pkgs; };
in
pkgs.runCommand "go-lock-free-ring-statix"
  {
    nativeBuildInputs = [ versions.statix ];
    inherit src;
  }
  ''
    cp -r $src/. ./repo && chmod -R +w ./repo
    cd ./repo
    # `statix check` exits non-zero when it reports anything, so statix.toml's
    # `disabled` list is what decides pass/fail — no grep-filtering here.
    if ! statix check -i .git -o errfmt .; then
      echo "statix: Nix antipatterns found — rewrite the flagged expressions." >&2
      echo "        'statix fix <file>' applies the mechanical ones; re-run" >&2
      echo "        nix fmt afterwards. Do NOT add '# statix: ignore'; if a" >&2
      echo "        whole lint is wrong for this repo, disable it in" >&2
      echo "        statix.toml with a written reason." >&2
      exit 1
    fi
    echo "statix: no antipatterns" > $out
  ''
