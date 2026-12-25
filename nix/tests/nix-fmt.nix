# nix/tests/nix-fmt.nix
#
# `nixfmt --check` over every *.nix in the repo — the CI-side gate for
# `nix fmt`.
{
  pkgs,
  src,
}:

let
  versions = import ../versions.nix { inherit pkgs; };
in
pkgs.runCommand "go-lock-free-ring-nix-fmt"
  {
    nativeBuildInputs = [
      versions.nixfmt
      pkgs.findutils
    ];
    inherit src;
  }
  ''
    cp -r $src/. ./repo && chmod -R +w ./repo
    cd ./repo
    bad=0
    while IFS= read -r f; do
      if ! nixfmt --check "$f" 2>/dev/null; then
        echo "nixfmt: not formatted: $f"
        bad=$((bad+1))
      fi
    done < <(find . -type f -name '*.nix' -not -path './.git/*')
    if [ "$bad" -gt 0 ]; then
      echo "nixfmt: $bad file(s) need formatting — run 'nix fmt'" >&2
      exit 1
    fi
    echo "nixfmt: all *.nix files formatted" > $out
  ''
