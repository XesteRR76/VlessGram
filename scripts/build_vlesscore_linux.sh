#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CORE_DIR="${ROOT_DIR}/core"
OUT_DIR="${1:-${CORE_DIR}/prebuilt/linux-x64}"
mkdir -p "${OUT_DIR}"
OUT_DIR="$(cd "${OUT_DIR}" && pwd)"
OUT_SO="${OUT_DIR}/libvlesscore.so"

echo "==> Building libvlesscore.so for Linux x86_64"
pushd "${CORE_DIR}" >/dev/null
env \
    CGO_ENABLED=1 \
    GOOS=linux \
    GOARCH=amd64 \
    CGO_CFLAGS="-O2 -fPIC" \
    go build \
        -trimpath \
        -buildmode=c-shared \
        -ldflags="-checklinkname=0 -s -w -extldflags=-Wl,-soname,libvlesscore.so" \
        -o "${OUT_SO}" \
        ./bridge
rm -f "${OUT_DIR}/libvlesscore.h"
popd >/dev/null

if command -v readelf >/dev/null 2>&1; then
    echo "--- ELF verification for ${OUT_SO} ---"
    readelf -d "${OUT_SO}" | grep -E "SONAME|NEEDED" || true
fi

echo "Linux libvlesscore.so built at ${OUT_SO}"
