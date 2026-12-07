#!/usr/bin/env bash
set -euo pipefail

export LD_LIBRARY_PATH="/usr/lib/vlessgram${LD_LIBRARY_PATH:+:${LD_LIBRARY_PATH}}"

# Respect explicit user override, otherwise prefer native Wayland (e.g. niri) with X11 fallback.
if [[ -z "${QT_QPA_PLATFORM:-}" && -n "${WAYLAND_DISPLAY:-}" ]]; then
    export QT_QPA_PLATFORM="wayland;xcb"
fi

# Improve Wayland client-side integration when running inside compositors like niri.
if [[ -z "${QT_WAYLAND_DISABLE_WINDOWDECORATION:-}" && -n "${WAYLAND_DISPLAY:-}" ]]; then
    export QT_WAYLAND_DISABLE_WINDOWDECORATION="0"
fi

exec /usr/lib/vlessgram/Telegram "$@"
