#!/bin/sh
# Reproduce routed client policy in disposable Linux namespaces only.
set -eu
cd "$(dirname "$0")/.."
out=${1:-build/routed-client-lab-result.txt}
mkdir -p "$(dirname "$out")"
{
    printf 'kind=isolated routed three-address client lab; no router mutation\n'
    printf 'script_sha256='
    sha256sum tools/routed-client-lab-inner.sh | awk '{print $1}'
    docker run --rm --privileged -v "$PWD/tools/routed-client-lab-inner.sh:/lab.sh:ro" alpine:3.20 sh /lab.sh
} > "$out"
cat "$out"
