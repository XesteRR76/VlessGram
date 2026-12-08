# VlessGram Build, Signing & Release Guide

## 1. Repository Layout & Pinned Dependencies

VlessGram uses Git submodules to keep upstream client forks cleanly separated from the shared Go/C ABI core (`core/`), packaging recipes (`packaging/`), and test suites (`tests/`):

- `core/` — Embedded `Xray-core v26.11.9` (`676eaf66f8f05d4d558ee7a74b4736623d3feeb9`) Go library + stable C ABI (`core/include/vless_core.h`), built via `-buildmode=c-shared`.
- `android/` — `exteraGram v13.2.2` (`b4d852f48f2734a0bee1a74a0939be621612262a`) fork with `org.vlessgram.android` application ID, `tgnet` VLESS transport, Keystore-encrypted VLESS preferences, and UI.
- `desktop/` — `Telegram Desktop v7.5.1` (`ba156448df18114601c1ede75cfc7a654a553ed1`) fork with `MTP::details::VlessSocket`, isolated data directory (`VlessGramDesktop` / `VlessGram Desktop`), and Qt VLESS configuration/probe/diagnostics UI.
- `packaging/` — Arch Linux `PKGBUILD`, Linux AppImage builder, Windows Inno Setup (`.iss`) and portable bundler scripts.
- `tests/` — Live 4-protocol Docker `Xray-core` integration matrix, strict no-fallback negative checks, process/port isolation assertions, and SOCKS5 comparison benchmarks.

Clone with submodules:

```bash
git clone --recursive https://github.com/XesteRR76/VlessGram.git
cd VlessGram
```

---

## 2. Production Secrets & Signing Configuration (GitHub Actions)

VlessGram never commits Telegram API hashes, keystores, or certificates to Git.
If repository secrets are omitted, GitHub Actions builds verify compilation and packaging using:
- `ALLOW_PLACEHOLDER_API_KEYS=true` (`APP_ID=0`, `APP_HASH=""`) on Android,
- `-D TDESKTOP_API_TEST=ON` (Telegram Test DC credentials) on Desktop,
- Android debug keystore signing fallback,
- unsigned Windows binaries.

To produce **production login-ready and properly signed releases**, configure the following GitHub Actions Repository Secrets (`Settings -> Secrets and variables -> Actions`):

### 2.1 Telegram API Keys (Required for production Telegram login)
1. Register an application at https://my.telegram.org/apps.
2. Add GitHub secrets:
   - `TELEGRAM_API_ID` — numeric API ID
   - `TELEGRAM_API_HASH` — 32-character API hash
   - *(Optional)* `MAPS_V2_API` — Google Maps API key for location pickers on Android

### 2.2 Android Release Signing Keystore (Required for release APKs)
1. Generate a keystore locally (keep it backed up privately):
   ```bash
   keytool -genkeypair -v \
     -keystore vlessgram-release.jks \
     -alias vlessgram \
     -keyalg RSA -keysize 4096 \
     -validity 10000
   ```
2. Base64-encode without line breaks:
   ```bash
   base64 -w0 vlessgram-release.jks
   ```
3. Add GitHub secrets:
   - `ANDROID_KEYSTORE_BASE64` — single-line base64 string of `vlessgram-release.jks`
   - `ANDROID_KEYSTORE_PASSWORD` — store password
   - `ANDROID_KEY_ALIAS` — key alias (e.g. `vlessgram`)
   - `ANDROID_KEY_PASSWORD` — key password

### 2.3 Windows Authenticode Notice
Automated CI builds on `windows-latest` produce unsigned `VlessGram-Windows-x86_64-Setup.exe` and `VlessGram-Windows-x86_64-Portable.zip` unless a commercial code-signing certificate is configured. Users should verify binary integrity against `SHA256SUMS.txt` published with each GitHub Release.

---

## 3. Local Core & Docker Integration Verification

Prerequisites: Go `1.27.4`, `g++`, Docker.

```bash
# 1. Core Go unit tests + race detector
cd core && go test -v -race ./... -count=1 && cd ..

# 2. Build libvlesscore.so & C++ C ABI contract suite
./scripts/build_vlesscore_linux.sh core/build
g++ -std=c++17 -O2 -Wall -Wextra -Werror \
  -Icore/include core/tests/c_abi_test.cpp core/build/libvlesscore.so \
  -Wl,-rpath,'$ORIGIN' -pthread -o core/build/c_abi_test
./core/build/c_abi_test

# 3. Full Docker Xray-core 4-protocol matrix + strict mode + zero-relay checks + benchmarks
./tests/integration/run_docker_tests.sh
```

---

## 4. Target Platform Builds & Installation

### 4.1 Android ARM64 (`vivo X300` / Android 17, 16 KB ELF Page Size)
1. Build 16 KB aligned `libvlesscore.so` (`arm64-v8a`):
   ```bash
   ANDROID_VLESS_ABIS=arm64-v8a ./scripts/build_vlesscore_android.sh
   ```
2. Create `android/API_KEYS` (gitignored):
   ```properties
   APP_ID=<your_api_id>
   APP_HASH="<your_api_hash>"
   MAPS_V2_API=""
   ```
3. Assemble release APK (`liteArm64` flavor targets ARM64 cleanly with `c++_static`):
   ```bash
   cd android
   ./gradlew assembleLiteArm64Release
   ```
4. Verify 16 KB ELF `LOAD` alignment on both native libraries inside the APK:
   ```bash
   unzip -j -o TMessagesProj/build/outputs/apk/liteArm64/release/VlessGram-*.apk "lib/arm64-v8a/*.so" -d /tmp/apk-so
   llvm-readelf -lW /tmp/apk-so/*.so | grep LOAD
   ```
5. Sideload onto device via ADB:
   ```bash
   adb install -r VlessGram-Android-arm64-v8a.apk
   ```

### 4.2 Arch Linux x86_64 & Universal Linux AppImage
Install prebuilt Arch package (`VlessGram-ArchLinux-x86_64.pkg.tar.zst` from GitHub Releases):
```bash
sudo pacman -U VlessGram-ArchLinux-x86_64.pkg.tar.zst
vlessgram
```

Or build natively from source on Arch Linux using [PKGBUILD](packaging/arch/PKGBUILD):
```bash
cd packaging/arch
TDESKTOP_API_ID=<id> TDESKTOP_API_HASH=<hash> makepkg -si
```

For Wayland compositors (`niri`, Sway, Hyprland), `/usr/bin/vlessgram` automatically defaults to `QT_QPA_PLATFORM="wayland;xcb"` when `WAYLAND_DISPLAY` is present, sets desktop app-id `org.vlessgram.desktop`, and stores isolated profile data under `~/.local/share/VlessGramDesktop/`.

To run the universal Linux AppImage:
```bash
chmod +x VlessGram-Linux-x86_64.AppImage
./VlessGram-Linux-x86_64.AppImage
```

### 4.3 Windows x86_64
1. Cross-compile or natively build `vlesscore.dll` and MSVC import library `vlesscore.lib`:
   - On Linux/Ubuntu with MinGW: `./scripts/build_vlesscore_windows.sh core/prebuilt/windows-x64`
   - On Windows (`x64 Native Tools Command Prompt`): `.\scripts\build_vlesscore_windows.ps1`
2. Prepare Telegram Desktop Windows dependencies (`desktop\Telegram\build\prepare\win.bat silent`), configure CMake with `-DVLESSCORE_LIB=... -DVLESSCORE_INCLUDE_DIR=... -DDESKTOP_APP_DISABLE_AUTOUPDATE=ON`, build `Release`, and package via:
   - Portable ZIP: `packaging/windows/bundle_portable.ps1`
   - Installer `.exe`: `ISCC.exe packaging/windows/vlessgram_setup.iss`
