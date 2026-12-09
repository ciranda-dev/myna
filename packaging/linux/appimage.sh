#!/usr/bin/env bash
# appimage.sh <out>: builds the AppImage of this checkout with the Wails task (linux:create:appimage) on Ubuntu 24.04,
# in Docker, for the machine's architecture, and writes it to <out> as Myna-<version>-linux-<arch>.AppImage.
# linuxdeploy is itself an AppImage and does not run under emulation, so each architecture is built on itself.
set -euo pipefail

out=$(mkdir -p "${1:?usage: appimage.sh <out>}" && cd "$1" && pwd)
here=$(cd "$(dirname "$0")" && pwd)
src=$(cd "$here/../.." && pwd)
v=$(sed -n 's/^  version: "\(.*\)".*/\1/p' "$src/build/config.yml" | head -1)
if [[ ! $v =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "no version like 1.2.3 under info in build/config.yml: '$v'" >&2
  exit 1
fi
go=$(sed -n 's/^toolchain go//p' "$src/go.mod")
go=${go:-$(sed -n 's/^go //p' "$src/go.mod")}
if [[ ! $go =~ ^[0-9]+\.[0-9]+(\.[0-9]+)?$ ]]; then
  echo "no Go version in the toolchain or go line of go.mod: '$go'" >&2
  exit 1
fi
case $(uname -m) in
  x86_64 | amd64) arch=x86_64 platform=linux/amd64 ;;
  aarch64 | arm64) arch=aarch64 platform=linux/arm64 ;;
  *) echo "no AppImage for $(uname -m)" >&2; exit 1 ;;
esac
f=Myna-$v-linux-$arch.AppImage
rm -f "$out/$f"

docker build --platform "$platform" -t myna-appimage --build-arg GO="$go" -f "$here/appimage.Dockerfile" "$here" >/dev/null
# a clean copy: no host build state (.task checksums, frontend/dist, bindings, a cached linuxdeploy) reaches the build
docker run --rm --platform "$platform" -v "$src:/in:ro" -v "$out:/out" -e F="$f" -e OWNER="$(id -u):$(id -g)" myna-appimage \
  bash -euo pipefail -c '
    mkdir /src
    tar -C /in --exclude=./.git --exclude=./.task --exclude=./bin --exclude=node_modules --exclude=./frontend/dist \
      --exclude=./frontend/bindings --exclude=./build/linux/appimage/build -cf - . | tar -C /src -xf -
    cd /src
    wv=$(go list -m -f "{{.Version}}" github.com/wailsapp/wails/v3)
    go install "github.com/wailsapp/wails/v3/cmd/wails3@$wv"
    wails3 task linux:create:appimage
    shopt -s nullglob
    a=(bin/*.AppImage)
    (( ${#a[@]} == 1 )) || { echo "expected one AppImage in bin, got: ${a[*]}" >&2; exit 1; }
    cp "${a[0]}" "/out/$F.tmp"
    chown "$OWNER" "/out/$F.tmp"
    mv -f "/out/$F.tmp" "/out/$F"'
echo "$out/$f"
