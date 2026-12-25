#!/usr/bin/env bash
set -euo pipefail

version=${1:?usage: build-release.sh VERSION OUTPUT_DIR}
output=${2:?usage: build-release.sh VERSION OUTPUT_DIR}
targets=(darwin/arm64 darwin/amd64 windows/amd64 windows/arm64 linux/amd64 linux/arm64)

mkdir -p "$output"
for target in "${targets[@]}"; do
  goos=${target%/*}
  goarch=${target#*/}
  name="herdr-link-$goos-$goarch"
  [[ $goos == windows ]] && name+=.exe
  CGO_ENABLED=0 GOOS=$goos GOARCH=$goarch go build -trimpath \
    -ldflags "-s -w -X main.version=$version" -o "$output/$name" ./cmd/herdr-link
done
for installer in install.sh install.ps1; do
  sed "s/@VERSION@/$version/g" "scripts/$installer" > "$output/$installer"
done
(cd "$output" && sha256sum herdr-link-* install.sh install.ps1 > checksums.txt)
