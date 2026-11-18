#!/bin/sh
# wmeshd one-line installer — fetches and runs the canonical installer.
#
#   curl -fsSL https://wmesh.wantastic.app/install/get.sh | sh
#   # or, on firmware without curl:
#   wget -qO- https://wmesh.wantastic.app/install/get.sh | sh
#
# This shim exists for backward compatibility. The canonical installer lives at
# https://wmesh.wantastic.app/install/get.sh and handles architecture detection,
# service installation, and atomic upgrades.
set -e

URL="https://wmesh.wantastic.app/install/get.sh"

if command -v curl >/dev/null 2>&1; then
	exec curl -fsSL "$URL" | sh -s -- "$@"
elif command -v wget >/dev/null 2>&1; then
	exec wget -qO- "$URL" | sh -s -- "$@"
elif command -v uclient-fetch >/dev/null 2>&1; then
	TMP=$(mktemp /tmp/wmeshd-get.XXXXXX)
	trap 'rm -f "$TMP"' EXIT
	uclient-fetch -q -O "$TMP" "$URL"
	exec sh "$TMP" "$@"
else
	echo "wmeshd-install: need curl, wget or uclient-fetch" >&2
	exit 1
fi
