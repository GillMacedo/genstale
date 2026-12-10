#!/bin/sh
# Builds genstale from the Go source in this repository (or installed plugin)
# and runs it with the given arguments from the caller's directory. It needs
# Go 1.22 or newer and nothing else: the dependencies (protocompile and the
# protobuf runtime) are vendored, and nothing is downloaded.
set -eu
dir=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/genstale.XXXXXX")
trap 'rm -rf "$tmp"' EXIT
(cd "$dir" && GOWORK=off GOFLAGS=-mod=vendor GOPROXY=off GOTOOLCHAIN=local go build -o "$tmp/genstale" .)
set +e
"$tmp/genstale" "$@"
code=$?
exit $code
