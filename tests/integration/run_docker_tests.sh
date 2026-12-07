#!/bin/bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
export PATH="/home/kostya/.local/go/bin:$PATH"

IMAGE_NAME="vlessgram-xray-test:latest"
CONTAINER_NAME="vlessgram-xray-test-$$"

cleanup() {
  docker rm -f "$CONTAINER_NAME" >/dev/null 2>&1 || true
}
trap cleanup EXIT

echo "==> Building static Xray v26.11.9 server and test services binaries..."
DOCKER_BIN_DIR="$ROOT_DIR/tests/network/docker/bin"
mkdir -p "$DOCKER_BIN_DIR"
CGO_ENABLED=0 GOBIN="$DOCKER_BIN_DIR" go install github.com/xtls/xray-core/main@v1.260327.1-0.20261109052709-676eaf66f8f0
mv -f "$DOCKER_BIN_DIR/main" "$DOCKER_BIN_DIR/xray"
(cd "$ROOT_DIR/tests/network/docker" && go mod tidy && CGO_ENABLED=0 go build -o "$DOCKER_BIN_DIR/test_services" ./test_services.go)

echo "==> Building Docker Xray test server image..."
docker build -t "$IMAGE_NAME" "$ROOT_DIR/tests/network/docker"

echo "==> Generating ephemeral X25519 keypair for REALITY..."
TMP_KEYGEN=$(mktemp -d)
cat > "$TMP_KEYGEN/keygen.go" <<'EOF'
package main
import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"fmt"
)
func main() {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil { panic(err) }
	fmt.Printf("%s %s\n",
		base64.RawURLEncoding.EncodeToString(priv.Bytes()),
		base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()))
}
EOF
read -r REALITY_PRIV REALITY_PUB <<< "$(go run "$TMP_KEYGEN/keygen.go")"
rm -rf "$TMP_KEYGEN"

UUID="11111111-2222-3333-4444-555555555555"
SID="a1b2c3d4"

echo "==> Starting container $CONTAINER_NAME..."
docker run -d --rm \
  --name "$CONTAINER_NAME" \
  -e VLESS_TEST_UUID="$UUID" \
  -e VLESS_REALITY_PRIV="$REALITY_PRIV" \
  -e VLESS_REALITY_SID="$SID" \
  -p 127.0.0.1:20443:10443 \
  -p 127.0.0.1:20444:10444 \
  -p 127.0.0.1:20445:10445 \
  -p 127.0.0.1:20446:10446 \
  -p 127.0.0.1:20808:10808 \
  -p 127.0.0.1:29001:19001 \
  "$IMAGE_NAME" >/dev/null

echo "==> Waiting for Xray server and ephemeral TLS cert pin..."
TLS_PIN=""
for i in $(seq 1 60); do
  if TLS_PIN=$(docker exec "$CONTAINER_NAME" cat /tmp/vless-test/certs/pin.sha256 2>/dev/null) && [ -n "$TLS_PIN" ]; then
    break
  fi
  sleep 0.25
done
if [ -z "$TLS_PIN" ]; then
  docker logs "$CONTAINER_NAME" || true
  exit 1
fi
sleep 1
echo "Container ready (TLS SHA-256 pin=${TLS_PIN:0:12}...)"

export VLESS_INTEGRATION=1
export VLESS_SERVER_HOST=127.0.0.1
export VLESS_TEST_UUID="$UUID"
export VLESS_TLS_PIN="$TLS_PIN"
export VLESS_REALITY_PBK="$REALITY_PUB"
export VLESS_REALITY_SID="$SID"
export VLESS_ECHO_HOST=127.0.0.1
export VLESS_ECHO_PORT=19001
export VLESS_PORT_TCP_TLS=20443
export VLESS_PORT_TCP_REALITY=20444
export VLESS_PORT_XHTTP_TLS=20445
export VLESS_PORT_XHTTP_REALITY=20446

echo "==> Running Go live VLESS matrix tests..."
cd "$ROOT_DIR/tests"
go mod tidy
go test -v ./integration/... -count=1

echo "==> Building C ABI shared library and running live C++ echo tests across all 4 protocols..."
mkdir -p "$ROOT_DIR/core/build"
CGO_ENABLED=1 go build -C "$ROOT_DIR/core" -trimpath -ldflags="-checklinkname=0 -s -w" -buildmode=c-shared -o "$ROOT_DIR/core/build/libvlesscore.so" ./bridge
g++ -std=c++17 -O2 -Wall -Wextra -I"$ROOT_DIR/core/include" "$ROOT_DIR/core/tests/c_abi_test.cpp" "$ROOT_DIR/core/build/libvlesscore.so" -Wl,-rpath,'$ORIGIN' -pthread -o "$ROOT_DIR/core/build/c_abi_test"

"$ROOT_DIR/core/build/c_abi_test"
"$ROOT_DIR/core/build/c_abi_test" --config "vless://${UUID}@127.0.0.1:20443?security=tls&type=tcp&flow=xtls-rprx-vision&sni=vless-test.local&fp=chrome&pcs=${TLS_PIN}#cpp-tcp-tls" --host 127.0.0.1 --port 19001 --bytes 1048576 --threads 4
"$ROOT_DIR/core/build/c_abi_test" --config "vless://${UUID}@127.0.0.1:20444?security=reality&type=tcp&flow=xtls-rprx-vision&sni=vless-test.local&fp=chrome&pbk=${REALITY_PUB}&sid=${SID}&spx=%2F#cpp-tcp-reality" --host 127.0.0.1 --port 19001 --bytes 1048576 --threads 4
"$ROOT_DIR/core/build/c_abi_test" --config "vless://${UUID}@127.0.0.1:20445?security=tls&type=xhttp&sni=vless-test.local&fp=chrome&alpn=h2&pcs=${TLS_PIN}&path=%2Fvless-xhttp&mode=auto#cpp-xhttp-tls" --host 127.0.0.1 --port 19001 --bytes 1048576 --threads 4
"$ROOT_DIR/core/build/c_abi_test" --config "vless://${UUID}@127.0.0.1:20446?security=reality&type=xhttp&sni=vless-test.local&fp=chrome&pbk=${REALITY_PUB}&sid=${SID}&spx=%2F&path=%2Fvless-xhttp-reality&mode=stream-one#cpp-xhttp-reality" --host 127.0.0.1 --port 19001 --bytes 1048576 --threads 4

echo "==> Running throughput & resource benchmark (VLESS in-process vs baseline SOCKS5 & direct)..."
go run -C "$ROOT_DIR/tests" ./benchmarks/bench_vs_socks5.go \
  -direct 127.0.0.1:29001 \
  -socks 127.0.0.1:20808 \
  -target-host 127.0.0.1 \
  -target-port 19001 \
  -mib 8 \
  -tcp-tls "vless://${UUID}@127.0.0.1:20443?security=tls&type=tcp&flow=xtls-rprx-vision&sni=vless-test.local&fp=chrome&pcs=${TLS_PIN}" \
  -tcp-reality "vless://${UUID}@127.0.0.1:20444?security=reality&type=tcp&flow=xtls-rprx-vision&sni=vless-test.local&fp=chrome&pbk=${REALITY_PUB}&sid=${SID}&spx=%2F" \
  -xhttp-tls "vless://${UUID}@127.0.0.1:20445?security=tls&type=xhttp&sni=vless-test.local&fp=chrome&alpn=h2&pcs=${TLS_PIN}&path=%2Fvless-xhttp&mode=auto" \
  -xhttp-reality "vless://${UUID}@127.0.0.1:20446?security=reality&type=xhttp&sni=vless-test.local&fp=chrome&pbk=${REALITY_PUB}&sid=${SID}&spx=%2F&path=%2Fvless-xhttp-reality&mode=stream-one"
