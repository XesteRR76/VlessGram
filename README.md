# VlessGram

Unofficial cross-platform Telegram client with **native in-process VLESS support** powered by embedded **XTLS/Xray-core** (`v26.11.9`).

## Architectural Guarantees

VlessGram integrates Xray-core directly inside the application process via Go `cgo` (`-buildmode=c-shared`) and a stable opaque-handle C ABI ([`core/include/vless_core.h`](core/include/vless_core.h)):

- **No external proxy binaries** (`xray`, `sing-box`, etc.)
- **No `127.0.0.1` loopback SOCKS5 / HTTP relay server**
- **No Android `VpnService` or OS TUN/TAP interface**
- **No modification of system-wide proxy settings**
- **Unmodified MTProto engine**: VLESS acts purely as the stream transport underneath MTProto connections (`tgnet` on Android, `MTP::details::AbstractSocket` on Desktop)
- **Strict Proxy Mode enabled by default**: MTProto traffic never silently falls back to direct Telegram DC IP addresses when VLESS is enabled and unreachable

---

## Supported VLESS Matrix

| Protocol | Transport | Security | Notes |
|---|---|---|---|
| VLESS | TCP / RAW | TLS | Supports `xtls-rprx-vision`, uTLS `fp`, SNI, ALPN |
| VLESS | TCP / RAW | REALITY | Supports `pbk`, `sid`, `spx`, uTLS `fp`, SNI, Vision |
| VLESS | XHTTP | TLS | Supports `auto`, `packet-up`, `stream-up`, `stream-one`, `host`, `path`, `extra` |
| VLESS | XHTTP | REALITY | Supports XHTTP modes, `pbk`, `sid`, `spx`, uTLS `fp`, SNI, `extra` |

Additional features:
- `vless://UUID@HOST:PORT?PARAMETERS#NAME` parsing and export preserving unknown query parameters
- Batch link import, clipboard detection, JSON outbound import (with strict rejection of embedded `inbounds` / `routing`), QR scanning & sharing on Android, `vless://` system URI scheme handling
- 3-stage connection diagnostics (`URI/Profile Validation` -> `VLESS Handshake Probe` -> `End-to-End Payload Roundtrip`) and redacted diagnostic log viewer
- Bilingual **English** and **Russian** UI
- Storage isolation (`org.vlessgram.android` + Android Keystore `AES/GCM/NoPadding` encryption on Android; `VlessGramDesktop` / `VlessGram Desktop` encrypted `tdata` on Linux & Windows)

---

## Target Platforms

| Platform | Upstream Base | Deliverable |
|---|---|---|
| **Android ARM64** (`vivo X300` / Android 17, 16 KB ELF aligned) | [`exteraSquad/exteraGram`](https://github.com/exteraSquad/exteraGram) `v13.2.2` | `VlessGram-Android-arm64-v8a.apk` |
| **Arch Linux x86_64** (Wayland `niri` + X11) | [`telegramdesktop/tdesktop`](https://github.com/telegramdesktop/tdesktop) `v7.5.1` | `VlessGram-ArchLinux-x86_64.pkg.tar.zst` |
| **Linux Universal x86_64** | `telegramdesktop/tdesktop` `v7.5.1` | `VlessGram-Linux-x86_64.AppImage` |
| **Windows x86_64** | `telegramdesktop/tdesktop` `v7.5.1` | `VlessGram-Windows-x86_64-Setup.exe`, `VlessGram-Windows-x86_64-Portable.zip` |

---

## Documentation

- [ARCHITECTURE.md](ARCHITECTURE.md) — Engine design, `Xray-core` single-instance constraint, dial error tracking, C ABI contract, Android `tgnet` & Desktop `td_mtproto` integration
- [BUILD.md](BUILD.md) — Submodule checkout, secret configuration (`TELEGRAM_API_ID`, `TELEGRAM_API_HASH`, release keystore), local & CI build commands, installation steps
- [SECURITY.md](SECURITY.md) — Cryptographic policy, Android Keystore secret protection, Strict Mode guarantees, unsigned Windows build disclosure
- [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) — Open-source licenses and pinned upstream commit SHAs

## License

VlessGram is distributed under **GPL-3.0-or-later** ([LICENSE](LICENSE)), incorporating `Xray-core` (**MPL-2.0**) and upstream bases `exteraGram` (**GPL-3.0 + ADDITIONAL_TERMS**) and `Telegram Desktop` (**GPL-3.0 with OpenSSL linking exception**).
