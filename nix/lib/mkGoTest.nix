# nix/lib/mkGoTest.nix
#
# Shared sandbox runner for the checks under nix/tests/.
#
# Every check runs the same way: copy the vendored source into the build
# directory, set up a hermetic Go environment (vendor-only, no proxy, no
# toolchain downloads, writable GOCACHE), run the command with output captured
# to $out/test.log, and on failure replay the log to stderr so `-L` builds
# show the failure inline.
#
# `cgo` enables the C toolchain (needed for `go test -race`, which requires
# CGO_ENABLED=1 — runCommand does not put a compiler on PATH by default). The integration checks additionally need `go` on PATH at
# *test runtime* — their executor shells out to `go build` to produce bin/ring
# before running it; the environment exported here is inherited by that child.
#
# `goFlags` defaults to `-mod=vendor` (the root module runs from its vendored
# dependency tree). The stdlib-only v2 module passes "" — it has no
# dependencies to vendor (`go mod vendor` refuses), so its checks run from
# the plain filtered source with GOFLAGS cleared.
#
{
  pkgs,
  go,
  vendoredSource,
  goFlags ? "-mod=vendor",
}:

{
  name,
  command,
  cgo ? false,
  extraNativeBuildInputs ? [ ],
}:
pkgs.runCommand "go-lock-free-ring-${name}"
  {
    nativeBuildInputs = [ go ] ++ extraNativeBuildInputs ++ (if cgo then [ pkgs.stdenv.cc ] else [ ]);
    inherit vendoredSource;
  }
  ''
    mkdir -p $out
    cp -r $vendoredSource ./repo && chmod -R +w ./repo
    cd ./repo

    export HOME=$(mktemp -d)
    export GOCACHE=$(mktemp -d)/gocache
    export GOFLAGS=${goFlags}
    export GOPROXY=off
    export GOTOOLCHAIN=local
    export CGO_ENABLED=${if cgo then "1" else "0"}

    set +e
    ${command} > $out/test.log 2>&1
    rc=$?
    set -e

    if [ "$rc" -ne 0 ]; then
      echo "===== check ${name}: test.log =====" >&2
      cat $out/test.log >&2
      exit "$rc"
    fi
    echo "check ${name} OK" >&2
  ''
