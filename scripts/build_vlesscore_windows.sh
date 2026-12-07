#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CORE_DIR="${ROOT_DIR}/core"
OUT_DIR="${1:-${CORE_DIR}/prebuilt/windows-x64}"
mkdir -p "${OUT_DIR}"
OUT_DIR="$(cd "${OUT_DIR}" && pwd)"
OUT_DLL="${OUT_DIR}/vlesscore.dll"
OUT_DEF="${OUT_DIR}/vlesscore.def"
OUT_LIB="${OUT_DIR}/vlesscore.lib"

if ! command -v x86_64-w64-mingw32-gcc >/dev/null 2>&1; then
    echo "ERROR: x86_64-w64-mingw32-gcc not found for cross-compiling Windows DLL" >&2
    exit 1
fi

echo "==> Cross-compiling vlesscore.dll for Windows x86_64"
pushd "${CORE_DIR}" >/dev/null
env \
    CGO_ENABLED=1 \
    GOOS=windows \
    GOARCH=amd64 \
    CC=x86_64-w64-mingw32-gcc \
    CXX=x86_64-w64-mingw32-g++ \
    CGO_CFLAGS="-O2" \
    go build \
        -trimpath \
        -buildmode=c-shared \
        -ldflags="-checklinkname=0 -s -w" \
        -o "${OUT_DLL}" \
        ./bridge
rm -f "${OUT_DIR}/vlesscore.h"
popd >/dev/null

cat >"${OUT_DEF}" <<'EOF'
LIBRARY vlesscore.dll
EXPORTS
    vless_core_init
    vless_core_create
    vless_core_validate_config
    vless_core_parse_link
    vless_core_build_link
    vless_core_apply_config
    vless_core_set_dns_servers
    vless_core_connect
    vless_core_set_event_callback
    vless_core_read
    vless_core_write
    vless_core_shutdown
    vless_core_close
    vless_core_destroy
    vless_core_probe
    vless_core_get_stats
    vless_core_get_logs
    vless_core_get_last_error
    vless_core_get_version
EOF

if command -v x86_64-w64-mingw32-dlltool >/dev/null 2>&1; then
    x86_64-w64-mingw32-dlltool -d "${OUT_DEF}" -l "${OUT_LIB}"
elif command -v llvm-dlltool >/dev/null 2>&1; then
    llvm-dlltool -m i386:x86-64 -d "${OUT_DEF}" -l "${OUT_LIB}"
fi

echo "Windows DLL cross-build ready in ${OUT_DIR}"
