#!/usr/bin/env bash
# Builds both services for the common platforms into an output directory and
# writes SHA256SUMS. Usage: scripts/build-release.sh <version> [outdir]
set -euo pipefail

version=${1:?usage: build-release.sh <version> [outdir]}
out=${2:-dist}
module=github.com/EvgenEng/ewm-go
mkdir -p "$out"
out=$(cd "$out" && pwd)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

for target in linux/amd64 linux/arm64 darwin/arm64 windows/amd64; do
  os=${target%/*}
  arch=${target#*/}
  ext=""
  [ "$os" = windows ] && ext=".exe"
  name="ewm-go_${version}_${os}_${arch}"
  dir="$work/$name"
  mkdir -p "$dir"
  for service in stats-service main-service; do
    CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath \
      -ldflags "-s -w -X $module/internal/version.Version=$version" \
      -o "$dir/$service$ext" "./cmd/$service"
  done
  cp LICENSE README.md "$dir/"
  if [ "$os" = windows ]; then
    (cd "$work" && zip -qr "$out/$name.zip" "$name")
  else
    tar -C "$work" -czf "$out/$name.tar.gz" "$name"
  fi
done

(cd "$out" && sha256sum -- * > SHA256SUMS)
ls -l "$out"
