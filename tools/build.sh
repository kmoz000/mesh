#!/bin/sh
# Cross-build the Go-only cameshd userspace control plane for Linux/AArch64.
# No target sysroot, vendor SDK, C compiler, or device libraries are required.
set -eu

PROJECT_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$PROJECT_ROOT"

OUTPUT_PATH="${1:-build/cameshd-aarch64}"
GO_BIN="${GO_BIN:-go}"
mkdir -p "$(dirname "$OUTPUT_PATH")"

echo "building $OUTPUT_PATH (linux/arm64, pure Go)"
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 \
  "$GO_BIN" build -trimpath -buildvcs=false -ldflags "-s -w" \
  -o "$OUTPUT_PATH" ./cmd/wmeshd
echo "built: $OUTPUT_PATH"

if command -v file >/dev/null 2>&1; then
  file "$OUTPUT_PATH"
fi
