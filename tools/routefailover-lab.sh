#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
out=${1:-build/routefailover-lab-result.txt}
mkdir -p "$(dirname "$out")"
docker_arch=$(docker info --format '{{.Architecture}}')
case "$docker_arch" in
    aarch64|arm64) goarch=arm64 ;;
    x86_64|amd64) goarch=amd64 ;;
    *) echo "unsupported Docker architecture: $docker_arch" >&2; exit 1 ;;
esac
CGO_ENABLED=0 GOOS=linux GOARCH=$goarch go build -trimpath -buildvcs=false -o build/routefailover-lab ./tools/routefailover-lab
{
    printf 'kind=isolated Linux netns route and address handoff; no Wi-Fi or T2 hardware\n'
    printf 'binary_sha256='
    shasum -a 256 build/routefailover-lab | awk '{print $1}'
    printf 'source_sha256='
    python3 -c 'import runpy; print(runpy.run_path("tools/mesh3-l2-validate.py")["source_digest"]())'
    printf 'script_sha256='
    shasum -a 256 tools/routefailover-lab-inner.sh | awk '{print $1}'
    docker run --rm --privileged -v "$PWD/build/routefailover-lab:/routefailover-lab:ro" -v "$PWD/tools/routefailover-lab-inner.sh:/lab.sh:ro" -v "$PWD/tools/routefailover-service-host-lab.sh:/host-lab.sh:ro" alpine:3.20 sh /lab.sh
} > "$out"
cat "$out"
