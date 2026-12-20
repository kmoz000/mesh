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
archive_tmp="$out/.cameshd-linux-$arch.tar.gz.tmp.$$"
trap 'rm -rf "$stage"; rm -f "$archive_tmp"' EXIT HUP INT TERM
mkdir -p "$out" "$stage/bin" "$stage/files/etc/init.d" "$stage/files/etc/config" "$stage/files/usr/libexec"
CGO_ENABLED=0 GOOS=linux GOARCH=$goarch go build -trimpath -buildvcs=true -ldflags='-s -w' -o "$stage/bin/cameshd" ./cmd/wmeshd
CGO_ENABLED=0 GOOS=linux GOARCH=$goarch go build -trimpath -buildvcs=true -ldflags='-s -w' -o "$stage/bin/cameshd-guard-exec" ./cmd/cameshd-guard-exec
cp LICENSE "$stage/LICENSE"
cp install/files/etc/init.d/wmeshd "$stage/files/etc/init.d/"
cp install/files/etc/init.d/wmeshd-root-ap "$stage/files/etc/init.d/"
cp install/files/etc/config/wmesh "$stage/files/etc/config/"
cp install/files/usr/libexec/wmeshd-root-ap "$stage/files/usr/libexec/"
source_sha256=$(python3 -c 'import runpy; print(runpy.run_path("tools/mesh3-l2-validate.py")["source_digest"]())')
release_input_sha256=$(python3 tools/release-input-digest.py)
source_dirty=false
[ -z "$(git status --porcelain)" ] || source_dirty=true
if command -v sha256sum >/dev/null 2>&1; then
    binary_sha256=$(sha256sum "$stage/bin/cameshd" | awk '{print $1}')
    guard_exec_sha256=$(sha256sum "$stage/bin/cameshd-guard-exec" | awk '{print $1}')
else
    binary_sha256=$(shasum -a 256 "$stage/bin/cameshd" | awk '{print $1}')
    guard_exec_sha256=$(shasum -a 256 "$stage/bin/cameshd-guard-exec" | awk '{print $1}')
fi
printf 'product=WantasticMesh\nbinary_name=cameshd\narchitecture=%s\nsource_commit=%s\nsource_dirty=%s\nsource_sha256=%s\nrelease_input_sha256=%s\nbinary_sha256=%s\nguard_exec_sha256=%s\ngo=%s\ndriver_policy=external-exact-firmware-match\n' \
    "$arch" "$(git rev-parse HEAD)" "$source_dirty" "$source_sha256" "$release_input_sha256" "$binary_sha256" "$guard_exec_sha256" "$(go version)" > "$stage/BUILD.txt"
tar -czf "$archive_tmp" -C "$stage" .
mv "$archive_tmp" "$out/cameshd-linux-$arch.tar.gz"
