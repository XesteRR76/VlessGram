# Security Policy & Design Controls

## Transport & Cryptography
- VLESS, TLS, uTLS, XTLS Vision, XHTTP, and REALITY cryptographic operations are performed exclusively by upstream `XTLS/Xray-core` (`v26.11.9`). VlessGram implements no custom cryptographic primitives.
- TLS certificate verification is **enabled by default** (`allowInsecure` defaults to `false`).
- REALITY public key (`pbk`) and short ID (`sid`) cryptographic validation is never bypassed.

## Secrets & Credentials Protection
- Telegram API credentials (`TELEGRAM_API_ID`, `TELEGRAM_API_HASH`), Android release signing keystores, user VLESS links/UUIDs/keys, and session files are excluded from source control (`.gitignore`) and CI logs.
- On Android, VLESS secret fields (`uuid`, `pbk`, `sid`, serialized config JSON) are encrypted at rest using Android Keystore (`AES/GCM/NoPadding`).
- On Desktop, proxy configurations are persisted inside Telegram Desktop's encrypted `tdata` storage (`SettingsProxy`) isolated under `VlessGramDesktop`.
- Diagnostic logs redact sensitive fields (`uuid`, `pbk`, `sid`, `password`, raw `vless://` URIs) before display or export.

## Imported Configuration Hardening
- Imported JSON configurations are parsed strictly as outbound/stream specifications. Embedded `inbounds`, `api`, local listening ports, or `routing` overrides are rejected by `vless-core`.
- Unknown URI parameters are preserved explicitly without silent stripping and validated prior to connection.

## Strict Proxy Mode
- Enabled by default for MTProto traffic when a VLESS profile is active: MTProto connections do not silently fall back to direct Telegram DC IP addresses when VLESS is unavailable.
- No telemetry, analytics, or advertising SDKs are included.

## Windows Code Signing Notice
- Windows release binaries produced by automated CI are **not signed with a commercial Authenticode code-signing certificate** unless signing secrets are provided by the maintainer. Verify published `SHA256SUMS.txt` hashes before installation.
