#!/bin/sh
# Build original GPL-3.0 userspace artifacts; platform drivers remain external.
set -eu
cd "$(dirname "$0")/.."
arch=${1:?usage: release-build.sh arm64|armv7|armv5|mips|mipsle|mips64|mips64le|amd64}
out=${2:-build/release}
case "$arch" in
 arm64|amd64) goarch=$arch ;;
 armv7) goarch=arm; export GOARM=7 ;;
 armv5) goarch=arm; export GOARM=5 ;;
 mips|mipsle) goarch=$arch; export GOMIPS=softfloat ;;
 mips64|mips64le) goarch=$arch; export GOMIPS64=softfloat ;;
 *) echo 'unsupported architecture' >&2; exit 1 ;;
esac
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT HUP INT TERM
mkdir -p "$out" "$stage/bin" "$stage/files/etc/init.d" "$stage/files/etc/config"
CGO_ENABLED=0 GOOS=linux GOARCH=$goarch go build -trimpath -buildvcs=true -ldflags='-s -w' -o "$stage/bin/wmeshd" ./cmd/wmeshd
cp LICENSE "$stage/LICENSE"
cp install/files/etc/init.d/wmeshd "$stage/files/etc/init.d/"
cp install/files/etc/config/wmesh "$stage/files/etc/config/"
printf 'product=WantasticMesh\narchitecture=%s\nsource=%s\ngo=%s\ndriver_policy=external-exact-firmware-match\n' "$arch" "$(git rev-parse HEAD)" "$(go version)" > "$stage/BUILD.txt"
tar -czf "$out/wmeshd-linux-$arch.tar.gz" -C "$stage" .
