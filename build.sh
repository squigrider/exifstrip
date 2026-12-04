#!/usr/bin/env sh
# Builds exifstrip for every common platform into ./dist
# Usage: ./build.sh [version]      (needs Go 1.21+; no other dependencies)
set -eu
VERSION="${1:-dev}"
mkdir -p dist
for target in windows/amd64 windows/arm64 windows/386 \
              linux/amd64 linux/arm64 linux/arm \
              darwin/amd64 darwin/arm64 \
              freebsd/amd64; do
  os="${target%/*}"; arch="${target#*/}"
  out="dist/exifstrip_${os}_${arch}"
  [ "$os" = "windows" ] && out="${out}.exe"
  echo "building $out"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" \
    go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o "$out" .
done
(cd dist && sha256sum exifstrip_* > SHA256SUMS 2>/dev/null || shasum -a 256 exifstrip_* > SHA256SUMS)
echo "done: see ./dist"
