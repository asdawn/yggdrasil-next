#!/usr/bin/env bash
# Produce a self-contained Next server directory with no account data.
set -euo pipefail
root=$(cd "$(dirname "$0")/../.." && pwd)
platform=${1:-linux/amd64}
case "$platform" in
  linux/amd64|linux/arm64) binary=next-server ;;
  windows/amd64) binary=next-server.exe ;;
  *) echo "Usage: $0 [linux/amd64|linux/arm64|windows/amd64] [new output directory]" >&2; exit 2 ;;
esac
out=${2:-"$root/../builds/next-server-${platform//\//-}"}
if [[ -e "$out" ]]; then
  echo "Choose an unused output directory: $out" >&2
  exit 1
fi
mkdir -p "$(dirname "$out")"
work=$(mktemp -d "$(dirname "$out")/.next-package.XXXXXXXX")
trap 'rm -rf -- "$work"' EXIT
stage=$(cd "$work" && pwd)
go_bin=${GO_BIN:-go}
if [[ "$go_bin" == go ]] && ! command -v go >/dev/null && [[ -x $HOME/.local/opt/go/bin/go ]]; then
  go_bin="$HOME/.local/opt/go/bin/go"
fi
(
  cd "$root/src/server"
  CGO_ENABLED=0 GOOS=${platform%/*} GOARCH=${platform#*/} "$go_bin" build \
    -trimpath -buildvcs=false -mod=readonly -ldflags="-s -w" -o "$stage/$binary" ./cmd/next-server
)
mkdir -p "$stage/settings/terrain3d"
cp "$root/.next-root" "$stage/"
cp -R "$root/settings/dataspec_next" "$stage/settings/"
cp "$root/settings/terrain3d/royalia.json" "$stage/settings/terrain3d/"
if [[ "$platform" == linux/* ]]; then
  mkdir "$stage/empty"
  touch "$stage/empty/.keep"
  cp "$root/src/deploy/Dockerfile" "$stage/"
fi
chmod -R a+rX "$stage"
mv -T -- "$stage" "$out"
trap - EXIT
printf 'Built %s in %s\n' "$platform" "$out"
