#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
CORE_DIR="${ROOT_DIR}/core"
JNI_DIR="${ROOT_DIR}/android/TMessagesProj/jni"
JNILIBS_DIR="${ROOT_DIR}/android/TMessagesProj/jniLibs"
MIN_API="${ANDROID_VLESS_API:-24}"
ABIS="${ANDROID_VLESS_ABIS:-arm64-v8a}"

if [[ -z "${ANDROID_NDK_HOME:-}" ]]; then
    if [[ -n "${ANDROID_NDK_ROOT:-}" ]]; then
        ANDROID_NDK_HOME="${ANDROID_NDK_ROOT}"
    elif [[ -n "${ANDROID_HOME:-}" && -d "${ANDROID_HOME}/ndk" ]]; then
        if [[ -d "${ANDROID_HOME}/ndk/29.0.14206865" ]]; then
            ANDROID_NDK_HOME="${ANDROID_HOME}/ndk/29.0.14206865"
        else
            ANDROID_NDK_HOME="$(find "${ANDROID_HOME}/ndk" -mindepth 1 -maxdepth 1 -type d | sort -V | tail -n 1)"
        fi
    fi
fi

if [[ -z "${ANDROID_NDK_HOME:-}" || ! -d "${ANDROID_NDK_HOME}" ]]; then
    echo "ERROR: ANDROID_NDK_HOME is not set and NDK could not be discovered under ANDROID_HOME/ndk" >&2
    exit 1
fi

HOST_TAG=""
for candidate in linux-x86_64 darwin-arm64 darwin-x86_64; do
    if [[ -d "${ANDROID_NDK_HOME}/toolchains/llvm/prebuilt/${candidate}/bin" ]]; then
        HOST_TAG="${candidate}"
        break
    fi
done
if [[ -z "${HOST_TAG}" ]]; then
    echo "ERROR: Could not locate LLVM prebuilt toolchain inside ${ANDROID_NDK_HOME}" >&2
    exit 1
fi

TOOLCHAIN_BIN="${ANDROID_NDK_HOME}/toolchains/llvm/prebuilt/${HOST_TAG}/bin"
READELF_BIN=""
for candidate in "${TOOLCHAIN_BIN}/llvm-readelf" "$(command -v readelf || true)"; do
    if [[ -n "${candidate}" && -x "${candidate}" ]]; then
        READELF_BIN="${candidate}"
        break
    fi
done

mkdir -p "${JNI_DIR}/vlesscore"
cp "${CORE_DIR}/include/vless_core.h" "${JNI_DIR}/vlesscore/vless_core.h"

for abi in ${ABIS}; do
    case "${abi}" in
        arm64-v8a)
            GOARCH_VAL="arm64"
            GOARM_VAL=""
            CC_BIN="${TOOLCHAIN_BIN}/aarch64-linux-android${MIN_API}-clang"
            CXX_BIN="${TOOLCHAIN_BIN}/aarch64-linux-android${MIN_API}-clang++"
            ;;
        armeabi-v7a)
            GOARCH_VAL="arm"
            GOARM_VAL="7"
            CC_BIN="${TOOLCHAIN_BIN}/armv7a-linux-androideabi${MIN_API}-clang"
            CXX_BIN="${TOOLCHAIN_BIN}/armv7a-linux-androideabi${MIN_API}-clang++"
            ;;
        x86_64)
            GOARCH_VAL="amd64"
            GOARM_VAL=""
            CC_BIN="${TOOLCHAIN_BIN}/x86_64-linux-android${MIN_API}-clang"
            CXX_BIN="${TOOLCHAIN_BIN}/x86_64-linux-android${MIN_API}-clang++"
            ;;
        x86)
            GOARCH_VAL="386"
            GOARM_VAL=""
            CC_BIN="${TOOLCHAIN_BIN}/i686-linux-android${MIN_API}-clang"
            CXX_BIN="${TOOLCHAIN_BIN}/i686-linux-android${MIN_API}-clang++"
            ;;
        *)
            echo "ERROR: Unsupported ABI: ${abi}" >&2
            exit 1
            ;;
    esac

    if [[ ! -x "${CC_BIN}" ]]; then
        echo "ERROR: Compiler not found: ${CC_BIN}" >&2
        exit 1
    fi

    OUT_DIR="${JNILIBS_DIR}/${abi}"
    OUT_SO="${OUT_DIR}/libvlesscore.so"
    mkdir -p "${OUT_DIR}"

    echo "==> Building libvlesscore.so for ${abi} (API ${MIN_API}, NDK $(basename "${ANDROID_NDK_HOME}"))"
    pushd "${CORE_DIR}" >/dev/null
    env \
        CGO_ENABLED=1 \
        GOOS=android \
        GOARCH="${GOARCH_VAL}" \
        ${GOARM_VAL:+GOARM="${GOARM_VAL}"} \
        CC="${CC_BIN}" \
        CXX="${CXX_BIN}" \
        CGO_CFLAGS="-fPIC" \
        go build \
            -trimpath \
            -buildmode=c-shared \
            -ldflags="-checklinkname=0 -s -w -extldflags=-Wl,-soname,libvlesscore.so,-z,max-page-size=16384,-z,common-page-size=16384" \
            -o "${OUT_SO}" \
            ./bridge
    rm -f "${OUT_DIR}/libvlesscore.h"
    popd >/dev/null

    if [[ -n "${READELF_BIN}" ]]; then
        echo "--- Verifying ELF headers for ${OUT_SO} ---"
        "${READELF_BIN}" -d "${OUT_SO}" | grep -E "SONAME|NEEDED" || true
        "${READELF_BIN}" -lW "${OUT_SO}" | grep -E "LOAD" || true
        if [[ "${abi}" == "arm64-v8a" || "${abi}" == "x86_64" ]]; then
            if ! "${READELF_BIN}" -lW "${OUT_SO}" | grep "LOAD" | awk '{print $NF}' | grep -qE "0x4000|0x10000"; then
                echo "ERROR: ${OUT_SO} does not expose 16 KB (0x4000) LOAD segment alignment!" >&2
                exit 1
            fi
        fi
    fi
done

echo "Android libvlesscore.so build completed successfully."
