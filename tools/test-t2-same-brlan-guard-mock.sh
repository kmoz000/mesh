#!/bin/sh
# Execute the real guard actions against disposable files and command shims.
set -eu
here=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
guard=${1:-"$here/t2-same-brlan-dhcp-guard.sh"}
[ -f "$guard" ] || { echo "missing guard: $guard" >&2; exit 2; }
root_guard=${2:-"$(dirname "$guard")/t2-relay-dhcp-lab.sh"}
[ -f "$root_guard" ] || { echo "missing root guard: $root_guard" >&2; exit 2; }
sh -n "$guard" "$root_guard"
docker run --rm --network none \
    -v "$guard:/source/guard.sh:ro" \
    -v "$root_guard:/source/root-guard.sh:ro" \
    -v "$here/t2-same-brlan-guard-mock.py:/source/test.py:ro" \
    python:3.12-slim python /source/test.py
