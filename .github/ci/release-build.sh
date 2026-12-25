#!/usr/bin/env bash
# Builds the archives of a release: one hataori per platform, and SHA256SUMS.
# usage: release-build.sh VERSION OUTPUT_DIR
#
# site/install.sh reads what this writes: the archives' names have no version,
# so releases/latest/download/<name> keeps working, and each holds `hataori`.
set -euo pipefail

version="$1"
out="$2"

# The version goes into the binary and names the release.
if ! [[ "$version" =~ ^v?[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$ ]]; then
  echo "not a release version: $version (expected vMAJOR.MINOR.PATCH, or that with -SUFFIX)" >&2
  exit 1
fi

cd "$(dirname "$0")/../.."
mkdir -p "$out"
out="$(cd "$out" && pwd)"
work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cp LICENSE "$work/"

for platform in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
  os="${platform%/*}" arch="${platform#*/}"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath \
    -ldflags "-X github.com/yousan/hataori/internal/version.Version=$version" \
    -o "$work/hataori" ./cmd/hataori
  tar -czf "$out/hataori_${os}_${arch}.tar.gz" -C "$work" hataori LICENSE
  echo "built $platform"
done

cd "$out"
sha256sum hataori_*.tar.gz > SHA256SUMS
cat SHA256SUMS
