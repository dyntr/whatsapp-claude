#!/bin/sh
# Builds the release files into dist/. Usage: ./release.sh 1.0.0
set -eu
v=${1:?version, for example 1.0.0}
rm -rf dist && mkdir dist
for t in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64 windows/amd64; do
  os=${t%/*} arch=${t#*/} ext=
  [ "$os" != windows ] || ext=.exe
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags="-s -w -X main.version=$v" -o "dist/whatsapp-claude_${os}_$arch$ext" .
done
cd dist && shasum -a 256 whatsapp-claude_* > SHA256SUMS && cat SHA256SUMS
