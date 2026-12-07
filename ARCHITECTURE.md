# VlessGram Architecture

## 1. Overview and Core Invariants

VlessGram integrates **Xray-core** directly into Telegram's native networking engines (`tgnet` on Android and `td_mtproto`/`Telegram` on Desktop) as an in-process shared library (`vless-core`: `libvlesscore.so` on Linux/Android, `vlesscore.dll` on Windows).

### Mandatory Architectural Invariants

1. **In-Process Execution**: Xray-core runs strictly inside the Telegram process via Go `cgo` `-buildmode=c-shared`. No external `xray` or `sing-box` child processes are spawned.
2. **No Loopback Proxy**: No local `127.0.0.1` SOCKS5 or HTTP proxy listener is opened for MTProto traffic. Connections are created programmatically via `core.Dial()` and transferred across the C ABI.
3. **No System VPN / TUN**: Android `VpnService` and OS TUN/TAP interfaces are never created; traffic of other OS applications is unaffected.
4. **MTProto Preservation**: Telegram's MTProto encryption, key exchange, obfuscation, session management, and multi-account isolation remain unchanged. VLESS acts strictly as the underlying stream transport to Telegram Data Centers.
5. **Strict Proxy Mode (Default On)**: When VLESS is enabled and unreachable or misconfigured, MTProto engines must not silently fall back to direct connections to Telegram DCs.

```text
Telegram UI (Proxy Settings / Connection Box / vless:// Import)
        |
Telegram MTProto Engine (tgnet::Connection / MTP::details::TcpConnection)
        |
Native Transport Abstraction (VlessConnectionSocket / MTP::details::VlessSocket)
        |
Embedded Xray Bridge (vless-core C ABI: vless_core.h)
        |
Go Runtime + Single Managed *core.Instance + Tagged Outbound Handlers
        |
core.Dial(ctx, instance, dcTarget) -> VLESS (+ Vision) + RAW/XHTTP + TLS/REALITY
        |
Remote VLESS Server -> Telegram Data Center
```

---

## 2. Pinned Upstream Repositories and Commits

All upstream sources were cloned, inspected, and pinned to concrete verified commits:

| Component | Upstream Repository | Tag / Ref | Commit SHA | License |
|---|---|---|---|---|
| Android Client Base | `https://github.com/exteraSquad/exteraGram` | `v13.2.2` | `b4d852f48f2734a0bee1a74a0939be621612262a` | GPL-3.0 + `ADDITIONAL_TERMS.md` |
| Desktop Client Base | `https://github.com/telegramdesktop/tdesktop` | `v7.5.1` | `ba156448df18114601c1ede75cfc7a654a553ed1` | GPL-3.0 |
| Network Core | `https://github.com/XTLS/Xray-core` | `v26.11.9` | `676eaf66f8f05d4d558ee7a74b4736623d3feeb9` | MPL-2.0 |
| CGo / DNS Reference | `https://github.com/XTLS/libXray` | `v26.11.9` | `5a0f7d8d1c28b34afb5727b04b26a10f6dbac7e3` | MIT |
| Config Reference | `https://github.com/XTLS/Xray-examples` | `main` | `167cded1a33ac7b0ce76fcf00ea2d8fb0604e927` | CC-BY-SA-4.0 |
| Auxiliary `tgnet` Ref | `https://github.com/DrKLO/Telegram` | `master` | `7606ec2c479e52973bb7f6bee76ce30dfa925370` | GPL-2.0 |
| Go Toolchain | `https://go.dev` | `go1.27.4` | — | BSD-3-Clause |

---

## 3. Xray-core Constraints and Engine Design (`core/`)

### 3.1 Single-Instance Constraint & Dynamic Outbound Routing

Inspection of `Xray-core/core/xray.go` confirms:
- `core.Instance` carries the invariant: *"At any time, there must be at most one Server instance running."*
- `initInstanceWithConfig` mutates process-global state via `platform.ReloadEnvSettings()` and `internet.InitSystemDialer(...)`.
- Furthermore, `transport/internet/splithttp/dialer.go` maintains a package-level `globalDialerMap` for XHTTP/H2/H3 connection pooling keyed by `(net.Destination, *internet.MemoryStreamConfig)`.

**Solution in `vless-core`**:
- `vless-core` maintains **one** process-wide managed `*core.Instance` guarded by a lifecycle mutex.
- No `Inbound` handlers are registered in the `core.Config`. Only core `App` services (`Dispatcher`, `InboundManager`, `OutboundManager`, `Policy`, `Router`, `Stats`) are initialized.
- Each VLESS profile configuration applied or tested is compiled via `core.LoadConfig("json", ...)` / `conf.OutboundDetourConfig.Build()` into a uniquely tagged `outbound.Handler` (e.g., `active-<gen>` or `probe-<id>`) and registered via `core.AddOutboundHandler(instance, handlerConfig)`.
- `core.Dial(ctx, instance, dest)` uses `session.SetForcedOutboundTagToContext(ctx, tag)` (observed in `Xray-core/app/dispatcher/default.go:443`) to dispatch each stream directly to the desired tagged VLESS outbound.
- This enables:
  1. Concurrent profile probing (`probe-*`) while an active VLESS profile (`active-*`) keeps serving live Telegram connections without tearing down the single `*core.Instance`.
  2. Clean profile switching with graceful draining/removal of old outbound tags via `outbound.Manager.RemoveHandler`.

### 3.2 Error Reporting & Dial Lifecycle

In `Xray-core/app/dispatcher/default.go:288`, `DefaultDispatcher.Dispatch` spawns `go d.routedDispatch(...)` asynchronously, so `core.Dial()` returns a `cnc.Connection` pipe before `vless/outbound.Handler.Process()` completes `dialer.Dial()` (and its `retry.ExponentialBackoff(5, 200)`).

To surface real TLS, REALITY, XHTTP, and TCP dial errors accurately:
- Each connection attaches a `session.TrackedRequestErrorFeedback` via `session.TrackedConnectionError(ctx, tracker)` (`Xray-core/common/session/context.go:128`).
- When `Handler.Dispatch` fails, Xray calls `SubmitError(err)` with the exact underlying cause, which `vless-core` captures per connection and exposes via `vless_core_get_last_error()` and `VLESS_EVENT_ERROR`.
- Each connection derives a cancellable `context.WithCancel(parentCtx)` so `vless_core_close()` immediately cancels in-flight `ExponentialBackoff` retries.

### 3.3 Android DNS Resolution

On Android, `/etc/resolv.conf` does not exist. As seen in `libXray/dns/resolver.go`, both `net.DefaultResolver` and `xrayNet.DefaultResolver` must be updated when system DNS servers change so Go's resolver does not fall back to `127.0.0.1:53`.
- `vless_core_set_dns_servers(const char* csv_servers)` installs a `PreferGo: true` `*net.Resolver` rotating across the active Android `LinkProperties` DNS server IPs (retrieved in Java via `ConnectivityManager`), with explicit fallback (`1.1.1.1:53`, `8.8.8.8:53` only if system list is empty).

### 3.4 Bounded Buffers, Backpressure, and C ABI

All Go objects remain inside Go handle maps keyed by opaque `uint64_t` handles (`vless_engine_t`, `vless_conn_t`). No raw Go pointers cross the cgo boundary.

Each `vless_conn_t` manages:
- A bounded 512 KiB ring buffer fed by one dedicated reader goroutine calling `netConn.Read()`. When full, the reader pauses on `sync.Cond`, propagating backpressure back through Xray's `pipe.Reader`.
- A bounded 512 KiB outbound write queue drained by one dedicated writer goroutine (for non-blocking event-loop writes with `timeout_ms == 0`) or synchronous deadline-guarded `netConn.Write()` (for blocking `timeout_ms > 0`).
- Synchronous callback unregistration inside `vless_core_close()`: the C event callback pointer and `user_data` are cleared under the connection mutex before `vless_core_close()` returns, preventing any use-after-free when C++ destroys its socket wrapper.
- Deterministic goroutine exit tracked by `sync.WaitGroup`.

### 3.5 C ABI Surface (`core/include/vless_core.h`)

- Lifecycle: `vless_core_init`, `vless_core_create`, `vless_core_destroy`, `vless_core_shutdown`, `vless_core_get_version`, `vless_core_get_last_error`
- Config & URI: `vless_core_validate_config`, `vless_core_parse_link`, `vless_core_build_link`, `vless_core_apply_config`, `vless_core_set_dns_servers`
- Streaming I/O: `vless_core_connect`, `vless_core_set_event_callback`, `vless_core_read`, `vless_core_write`, `vless_core_close`
- Diagnostics & Stats: `vless_core_probe` (3-stage check: TCP reachability, VLESS+TLS/REALITY/XHTTP handshake, end-to-end target reachability), `vless_core_get_stats`, `vless_core_get_logs` (with sensitive fields masked)

---

## 4. Supported Protocols & Configuration Schema

### 4.1 Protocol Matrix (Xray-core `v26.11.9`)

| Protocol | Transport (`type`) | Security (`security`) | Flow (`flow`) | Notes |
|---|---|---|---|---|
| VLESS | `raw` / `tcp` | `tls` | `""`, `xtls-rprx-vision`, `xtls-rprx-vision-udp443` | Optional `headerType` (`none`/`http`), ALPN, uTLS `fp`, `ech`, `pcs`, `vcn` |
| VLESS | `raw` / `tcp` | `reality` | `""`, `xtls-rprx-vision`, `xtls-rprx-vision-udp443` | `sni`, `fp` (non-Go uTLS required), `pbk`, `sid`, `spx`, optional `pqv` |
| VLESS | `xhttp` / `splithttp` | `tls` | `""` | `host`, `path`, `mode` (`auto`, `packet-up`, `stream-up`, `stream-one`), `extra` JSON |
| VLESS | `xhttp` / `splithttp` | `reality` | `""` | `host`, `path`, `mode` (`auto`, `packet-up`, `stream-up`, `stream-one`), `extra` JSON, `pbk`, `sid`, `spx`, `fp` |

Invalid combinations (e.g., `xtls-rprx-vision` with `xhttp`, or REALITY with empty `pbk` or `unsafe`/`golang` fingerprint) are rejected during validation with descriptive error messages.

### 4.2 URI & JSON Import Rules

- Supports `vless://UUID@HOST:PORT?PARAMS#NAME` with IPv6 brackets (`[::1]`), percent-encoding, Unicode remarks, multi-line batch import, and safe outbound-only Xray JSON extraction.
- Unknown URI parameters are preserved in `unknownParams` (never silently dropped) and flagged/retained appropriately.
- Imported Xray JSON is parsed strictly for outbound/stream configuration; embedded `inbounds`, `api`, `routing` overrides, or local listeners are rejected.
- Sensitive fields (`uuid`, `pbk`, `sid`, raw `vless://` URIs) are redacted in diagnostic logs.

---

## 5. Android Integration (`exteraGram`)

### 5.1 Package & Isolation

- Application ID (`APP_PACKAGE` in `gradle.properties`): `org.vlessgram.android` (installs side-by-side with official Telegram and exteraGram).
- App name & attribution: `VlessGram`, retaining GPL-3.0 notices and explicit exteraGram attribution per `ADDITIONAL_TERMS.md`.
- Firebase/Crashlytics plugins are conditionally gated when `google-services.json` does not match `APP_PACKAGE`, eliminating third-party telemetry and preventing build failures under `org.vlessgram.android`.
- Native library packaging: `libvlesscore.so` for `arm64-v8a` compiled via Android NDK 29 (`-Wl,-z,max-page-size=16384` for 16 KB page-size compatibility on Android 15–17 devices such as vivo X300), packaged in `TMessagesProj/jniLibs/arm64-v8a/` and loaded via `System.loadLibrary("vlesscore")` prior to `tmessages.49`.

### 5.2 `tgnet` Native Transport (`VlessTransport`)

Observed `tgnet` structure (`TMessagesProj/jni/tgnet/`):
- `ConnectionsManager` runs a single `epoll` loop (`epolFd`) woken via `eventFd` / `scheduleTask()`.
- `Connection` inherits from `ConnectionSocket`.
- `ConnectionSocket::openConnection()` branches on active proxy settings (or `overrideProxy*` for `checkProxy()`).

**Integration design**:
- Extend `ConnectionsManager` and `ConnectionSocket` with VLESS transport state (`proxyVlessConfig`, `overrideProxyVlessConfig`, `proxyStrictMode`).
- When VLESS is active in `ConnectionSocket::openConnection()`, instead of creating a POSIX TCP `socket()` to the DC or a `127.0.0.1` loopback relay, `ConnectionSocket` calls `VlessTransportBridge` (`vless_core_connect`) targeting `currentAddress:currentPort` (the Telegram DC IP/port).
- `vless-core` event callbacks post lambdas onto `ConnectionsManager::scheduleTask()`, waking `epoll_wait` immediately via `eventFd`. Incoming bytes are drained via `vless_core_read` into `NativeByteBuffer` and passed directly to `onReceivedData()`, preserving all `Connection` AES-CTR / MTProto state.
- `ConnectionSocket::writeBuffer` routes outgoing encrypted MTProto chunks to `vless_core_write`.
- Network transitions (Wi-Fi <-> cellular, screen lock, background resume, profile switch) invoke `vless_core_set_dns_servers` + `vless_core_apply_config` and trigger `ConnectionsManager::setNetworkAvailable` / `suspendConnections(true)` cleanly.
- In strict mode (default), `ConnectionSocket` never falls back to direct `socket()` when VLESS is enabled.

### 5.3 Android UI & Storage

- `ProxySettings.Type` adds `VLESS` (`type = 3`).
- `ProxyController` stores VLESS secret fields (UUID, `pbk`, `sid`, raw config JSON) encrypted via Android Keystore (`AES/GCM/NoPadding` Master Key wrapping SharedPreferences payload), keeping only non-sensitive metadata (`host`, `port`, display label) in standard fields.
- `ProxySettingsActivity` adds `VLESS` radio option with dynamic protocol-sensitive fields (`TLS` vs `REALITY`, `RAW/TCP` vs `XHTTP`), clipboard paste, QR scan (`CameraScanActivity`), JSON/batch import, and 3-stage connection test (`TCP` -> `VLESS Handshake` -> `Telegram DC Ping`).
- `LaunchActivity` / `AndroidManifest.xml` registers `vless://` deep-link handling.

---

## 6. Desktop Integration (`tdesktop` — Arch Linux & Windows)

### 6.1 Build & Isolation

- Separate application/data identity: `VlessGramDesktop` (`QApplication::setApplicationName(u"VlessGramDesktop"_q)` in `launcher.cpp`, `AppName = "VlessGram Desktop"` on Windows, `org.vlessgram.desktop` `.desktop` entry on Linux), preventing collisions with `~/.local/share/TelegramDesktop` or `%APPDATA%\Telegram Desktop`.
- `libvlesscore.so` (Linux) and `vlesscore.dll` (Windows) are linked/bundled alongside the executable without requiring Go, Python, or Xray on the user's machine.

### 6.2 `tdesktop` Network Integration (`VlessSocket`)

Observed `tdesktop` MTProto stack (`Telegram/SourceFiles/mtproto/`):
- `MTP::ProxyData::Type` (`mtproto_proxy_data.h`) currently defines `None=0, Socks5=1, Http=2, Mtproto=3, Web=4`. We append `Vless = 5`.
- `MTP::details::TcpConnection::connectToServer` (`connection_tcp.cpp`) instantiates `AbstractSocket` subclasses per `ProxyData::Type`.
- `MTP::Session::refreshOptions` (`session.cpp`) sets `useTcp` and `useHttp`. Setting `useHttp = false` when `Vless` is active ensures MTProto never falls back to `HttpConnection` (`QNetworkAccessManager`).
- `MTP::ProxyData::tryCustomResolve()` returns `false` for `Vless` so Xray resolves the VLESS server address directly without leaking DNS lookups via `QNetworkAccessManager`.
- `Core::Sandbox::refreshGlobalProxy()` (`core/sandbox.cpp`) sets `QNetworkProxy::NoProxy` when `Vless` is active (avoiding any local SOCKS5/HTTP proxy).

**`MTP::details::VlessSocket` (`mtproto/details/mtproto_vless_socket.*`)**:
- Subclasses `AbstractSocket` cleanly on the connection's `QThread` (modeled on the lifetime safety pattern of `WebProxySocket`).
- `connectToHost(dcHost, dcPort)` starts `vless_core_connect()` to `dcHost:dcPort` through the shared `Vless::Transport` singleton.
- Go callback events marshal to the `VlessSocket` owning `QThread` via `QMetaObject::invokeMethod` guarded by `QPointer<VlessSocket>`, emitting `_connected`, `_readyRead`, `_disconnected`, and `_error`.
- `read()` drains from `vless_core_read(..., 0)` and `write()` forwards `prefix + buffer` via `vless_core_write(..., 0)`.
- `MTP::StartProxyCheck` (`proxy_check.cpp`) supports `ProxyData::Type::Vless` via `override_config`, testing real MTProto `TL_ping` to the main DC through the selected VLESS profile.

### 6.3 Desktop UI

- `ConnectionBox` (`boxes/connection_box.cpp`) adds `VLESS` proxy type, dynamic fields for TCP/RAW, XHTTP, TLS, REALITY, `vless://` paste/import/export, JSON import, multi-link import, 3-stage diagnostics + diagnostic log drawer (with secret masking), strict mode status/retry, and explicit scope notice for non-MTProto components.
- `local_url_handlers.cpp` handles `vless://` URIs directly.
- Bilingual UI strings (`en` and `ru`).

---

## 7. Traffic Routing Audit (Section 10)

| Component | Android (`exteraGram`) | Desktop (`tdesktop`) | Mechanism & Strict-Mode Behavior |
|---|---|---|---|
| Primary MTProto, Auth, Sync, Multi-DC | **Routed via VLESS** | **Routed via VLESS** | `tgnet::ConnectionSocket` / `MTP::details::VlessSocket` -> `core.Dial()` |
| Media Upload / Download & CDN DCs | **Routed via VLESS** | **Routed via VLESS** | `ConnectionTypeDownload`/`Upload`/`GenericMedia` & `DedicatedFileLoader` use MTProto TCP |
| Internal Background Push | **Routed via VLESS** | **Routed via VLESS** | `tgnet::ConnectionTypePush` / `MTP::Session` |
| Voice & Video Calls (WebRTC / `tgcalls`) | **Not routed (Direct/Blocked)** | **Not routed (`supportsCalls() = false`)** | `tgcalls` only supports direct UDP/ICE or SOCKS5 `Instance.Proxy`; without a forbidden 127.0.0.1 SOCKS5 server, calls cannot traverse VLESS directly. Explicitly disclosed in UI. |
| System Push (FCM / GmsCore) | **Not routed** | N/A | Managed by Google Play Services outside app process. |
| Mini Apps & In-App Browser | **Not routed (WebView)** | **Not routed (`lib_webview`)** | Platform WebView engines lack native VLESS support without a local HTTP/SOCKS5 proxy. Explicitly disclosed in UI. |
| External App Auto-Updater / 3rd-party HTTP | **Not routed (`OkHttp`)** | **Not routed (`QNetworkAccessManager` / disabled)** | Direct HTTPS client or disabled in fork; MTProto-delivered updates still traverse VLESS. Explicitly disclosed in UI. |
