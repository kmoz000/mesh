#!/bin/sh
# Stale watchdog must not clean a later fixture with the same state path.
set -eu
base=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT HUP INT TERM
mkdir "$tmp/state" "$tmp/bin"
printf '#!/bin/sh\nexit 0\n' > "$tmp/bin/sleep"
chmod 700 "$tmp/bin/sleep"
printf '%s\n' first-owner > "$tmp/state/owner"
WMESH_NATIVE4_STATE_DIR="$tmp/state" sh "$base/t2-native4-relay.sh" lease-check first-owner
printf '%s\n' second-owner > "$tmp/state/owner"
if WMESH_NATIVE4_STATE_DIR="$tmp/state" sh "$base/t2-native4-relay.sh" lease-check first-owner; then
 echo stale_owner_accepted >&2
 exit 1
fi
WMESH_NATIVE4_STATE_DIR="$tmp/state" PATH="$tmp/bin:$PATH" sh "$base/t2-native4-relay.sh" watch first-owner
[ "$(cat "$tmp/state/owner")" = second-owner ]
WMESH_NATIVE4_STATE_DIR="$tmp/state" sh "$base/t2-native4-relay.sh" lease-check second-owner
echo stale_watchdog_fenced
