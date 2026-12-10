#!/bin/sh
# Installs the pinned generators into a temporary directory and runs the
# oracle test, which regenerates the examples with them after each edit and
# checks that genstale reports stale exactly when a generated file changes.
# Needs network access (protoc from GitHub, the Go generators from the Go
# module proxy). Runs on Linux and macOS.
set -eu
dir=$(cd "$(dirname "$0")/.." && pwd)
tmp=$(mktemp -d "${TMPDIR:-/tmp}/genstale-oracle.XXXXXX")
trap 'rm -rf "$tmp"' EXIT

version=29.3
case "$(uname -s)-$(uname -m)" in
  Linux-x86_64) plat=linux-x86_64; sum=3e866620c5be27664f3d2fa2d656b5f3e09b5152b42f1bedbf427b333e90021a ;;
  Linux-aarch64|Linux-arm64) plat=linux-aarch_64; sum=6427349140e01f06e049e707a58709a4f221ae73ab9a0425bc4a00c8d0e1ab32 ;;
  Darwin-*) plat=osx-universal_binary; sum=57e0423af36b491ba4d043c4a5b5346ce73464c397911b9ecb7ddf9b573896da ;;
  *) echo "oracle.sh: no protoc build pinned for $(uname -s)-$(uname -m)" >&2; exit 2 ;;
esac
zip="$tmp/protoc.zip"
curl -fsSL -o "$zip" "https://github.com/protocolbuffers/protobuf/releases/download/v$version/protoc-$version-$plat.zip"
if command -v sha256sum > /dev/null; then
  got=$(sha256sum "$zip" | cut -d' ' -f1)
else
  got=$(shasum -a 256 "$zip" | cut -d' ' -f1)
fi
if [ "$got" != "$sum" ]; then
  echo "oracle.sh: protoc checksum mismatch: $got" >&2
  exit 2
fi
mkdir -p "$tmp/protoc"
(cd "$tmp/protoc" && unzip -q "$zip")
chmod +x "$tmp/protoc/bin/protoc"

# The versions the examples were generated with.
export GOBIN="$tmp/bin"
GOFLAGS= go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.6
GOFLAGS= go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1
GOFLAGS= go install golang.org/x/tools/cmd/stringer@v0.30.0
GOFLAGS= go install sigs.k8s.io/controller-tools/cmd/controller-gen@v0.16.5

cd "$dir"
set +e
PATH="$tmp/bin:$tmp/protoc/bin:$PATH" GENSTALE_ORACLE=1 go test -count=1 -run TestOracle -v ./tests/ > "$tmp/out" 2>&1
code=$?
grep -E '^(\s*--- |PASS|FAIL|ok)' "$tmp/out"
[ $code -eq 0 ] || cat "$tmp/out" >&2
exit $code
