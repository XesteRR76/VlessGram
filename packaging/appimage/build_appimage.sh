#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
BIN_PATH=""
VLESSCORE_PATH=""
OUT_APPIMAGE="${ROOT_DIR}/dist/VlessGram-Linux-x86_64.AppImage"
DESKTOP_DIR="${ROOT_DIR}/desktop"
APPIMAGETOOL_BIN="${APPIMAGETOOL_BIN:-}"

while [[ $# -gt 0 ]]; do
    case "$1" in
        --bin)
            BIN_PATH="$2"
            shift 2
            ;;
        --vlesscore)
            VLESSCORE_PATH="$2"
            shift 2
            ;;
        --out)
            OUT_APPIMAGE="$2"
            shift 2
            ;;
        --desktop-dir)
            DESKTOP_DIR="$2"
            shift 2
            ;;
        --appimagetool)
            APPIMAGETOOL_BIN="$2"
            shift 2
            ;;
        *)
            echo "Unknown argument: $1" >&2
            exit 1
            ;;
    esac
done

if [[ -z "${BIN_PATH}" || ! -f "${BIN_PATH}" ]]; then
    echo "ERROR: --bin <Telegram binary> is required and must exist" >&2
    exit 1
fi
if [[ -z "${VLESSCORE_PATH}" || ! -f "${VLESSCORE_PATH}" ]]; then
    echo "ERROR: --vlesscore <libvlesscore.so> is required and must exist" >&2
    exit 1
fi

WORK_DIR="$(mktemp -d)"
trap 'rm -rf "${WORK_DIR}"' EXIT

APPDIR="${WORK_DIR}/VlessGram.AppDir"
mkdir -p \
    "${APPDIR}/usr/bin" \
    "${APPDIR}/usr/lib" \
    "${APPDIR}/usr/share/applications" \
    "${APPDIR}/usr/share/metainfo"

cp "${BIN_PATH}" "${APPDIR}/usr/bin/Telegram"
chmod 755 "${APPDIR}/usr/bin/Telegram"

cp "${VLESSCORE_PATH}" "${APPDIR}/usr/lib/libvlesscore.so"
chmod 755 "${APPDIR}/usr/lib/libvlesscore.so"
ln -sf "../lib/libvlesscore.so" "${APPDIR}/usr/bin/libvlesscore.so"

if command -v patchelf >/dev/null 2>&1; then
    patchelf --set-rpath '$ORIGIN:$ORIGIN/../lib' "${APPDIR}/usr/bin/Telegram" || true
fi

for size in 16 32 48 64 128 256 512; do
    icon_src="${DESKTOP_DIR}/Telegram/Resources/art/icon${size}.png"
    if [[ -f "${icon_src}" ]]; then
        mkdir -p "${APPDIR}/usr/share/icons/hicolor/${size}x${size}/apps"
        cp "${icon_src}" "${APPDIR}/usr/share/icons/hicolor/${size}x${size}/apps/org.vlessgram.desktop.png"
    fi
done

if [[ -f "${DESKTOP_DIR}/Telegram/Resources/art/icon256.png" ]]; then
    cp "${DESKTOP_DIR}/Telegram/Resources/art/icon256.png" "${APPDIR}/org.vlessgram.desktop.png"
    ln -sf "org.vlessgram.desktop.png" "${APPDIR}/.DirIcon"
fi

cat >"${APPDIR}/org.vlessgram.desktop.desktop" <<'EOF'
[Desktop Entry]
Name=VlessGram
Comment=Unofficial Telegram Desktop client with native embedded VLESS transport
Exec=AppRun -- %u
Icon=org.vlessgram.desktop
Terminal=false
StartupWMClass=VlessGram
Type=Application
Categories=Chat;Network;InstantMessaging;Qt;
MimeType=x-scheme-handler/tg;x-scheme-handler/tonsite;x-scheme-handler/vless;
SingleMainWindow=true
EOF
cp "${APPDIR}/org.vlessgram.desktop.desktop" "${APPDIR}/usr/share/applications/org.vlessgram.desktop.desktop"

cat >"${APPDIR}/AppRun" <<'EOF'
#!/usr/bin/env bash
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
export LD_LIBRARY_PATH="${HERE}/usr/lib:${HERE}/usr/bin${LD_LIBRARY_PATH:+:${LD_LIBRARY_PATH}}"
export XDG_DATA_DIRS="${HERE}/usr/share:${XDG_DATA_DIRS:-/usr/local/share:/usr/share}"

if [[ -z "${QT_QPA_PLATFORM:-}" && -n "${WAYLAND_DISPLAY:-}" ]]; then
    export QT_QPA_PLATFORM="wayland;xcb"
fi

exec "${HERE}/usr/bin/Telegram" "$@"
EOF
chmod 755 "${APPDIR}/AppRun"

if [[ -z "${APPIMAGETOOL_BIN}" ]]; then
    if command -v appimagetool >/dev/null 2>&1; then
        APPIMAGETOOL_BIN="$(command -v appimagetool)"
    else
        APPIMAGETOOL_BIN="${WORK_DIR}/appimagetool-x86_64.AppImage"
        echo "==> Downloading appimagetool-x86_64.AppImage"
        curl -fsSL -L \
            "https://github.com/AppImage/appimagetool/releases/download/continuous/appimagetool-x86_64.AppImage" \
            -o "${APPIMAGETOOL_BIN}"
        chmod +x "${APPIMAGETOOL_BIN}"
    fi
fi

mkdir -p "$(dirname "${OUT_APPIMAGE}")"
echo "==> Building AppImage -> ${OUT_APPIMAGE}"
APPIMAGE_EXTRACT_AND_RUN=1 ARCH=x86_64 "${APPIMAGETOOL_BIN}" --no-appstream "${APPDIR}" "${OUT_APPIMAGE}"
chmod 755 "${OUT_APPIMAGE}"
echo "Built ${OUT_APPIMAGE}"
