#!/bin/sh
# Reproducible Linux namespace data-plane trial for the opt-in bridge selector.
set -eu
cd "$(dirname "$0")/.."
out=${1:-build/uplink-lab-result.txt}
mkdir -p "$(dirname "$out")"
docker_arch=$(docker info --format '{{.Architecture}}')
case "$docker_arch" in
	aarch64|arm64) goarch=arm64 ;;
	x86_64|amd64) goarch=amd64 ;;
	*) echo "unsupported Docker architecture: $docker_arch" >&2; exit 1 ;;
esac
CGO_ENABLED=0 GOOS=linux GOARCH=$goarch go build -trimpath -buildvcs=false -o build/uplink-lab ./tools/uplink-lab
{
	printf 'kind=isolated Linux veth and bridge forwarding lab; no Wi-Fi or T2 hardware\n'
	printf 'binary_sha256='
	python3 -c 'import hashlib,sys; print(hashlib.sha256(open(sys.argv[1], "rb").read()).hexdigest())' build/uplink-lab
	printf 'source_sha256='
	python3 -c 'import runpy; print(runpy.run_path("tools/mesh3-l2-validate.py")["source_digest"]())'
	printf 'script_sha256='
	python3 -c 'import hashlib,sys; print(hashlib.sha256(open(sys.argv[1], "rb").read()).hexdigest())' tools/uplink-lab-inner.sh
	docker run --rm --privileged -v "$PWD/build/uplink-lab:/uplink-lab:ro" -v "$PWD/tools/uplink-lab-inner.sh:/lab.sh:ro" alpine:3.20 sh /lab.sh
} > "$out"
cat "$out"
