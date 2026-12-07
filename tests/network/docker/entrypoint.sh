#!/bin/bash
set -euo pipefail

CERT_DIR="/tmp/vless-test/certs"
mkdir -p "$CERT_DIR" /tmp/vless-test/conf

/usr/local/bin/test_services -mode server -cert-dir "$CERT_DIR" -echo-addr 0.0.0.0:19001 -h2-addr 127.0.0.1:19443 &
SVC_PID=$!

for i in $(seq 1 40); do
  if [ -f "$CERT_DIR/pin.sha256" ]; then
    break
  fi
  sleep 0.1
done

UUID="${VLESS_TEST_UUID:-11111111-2222-3333-4444-555555555555}"
REALITY_PRIV="${VLESS_REALITY_PRIV:?VLESS_REALITY_PRIV required}"
REALITY_SHORT_ID="${VLESS_REALITY_SID:-a1b2c3d4}"

cat > /tmp/vless-test/conf/xray-server.json <<EOF
{
  "log": {
    "loglevel": "warning"
  },
  "inbounds": [
    {
      "tag": "vless-tcp-tls",
      "listen": "0.0.0.0",
      "port": 10443,
      "protocol": "vless",
      "settings": {
        "clients": [
          { "id": "${UUID}", "flow": "xtls-rprx-vision" },
          { "id": "22222222-3333-4444-5555-666666666666", "flow": "" }
        ],
        "decryption": "none"
      },
      "streamSettings": {
        "network": "raw",
        "security": "tls",
        "tlsSettings": {
          "certificates": [
            {
              "certificateFile": "${CERT_DIR}/server.crt",
              "keyFile": "${CERT_DIR}/server.key"
            }
          ]
        }
      }
    },
    {
      "tag": "vless-tcp-reality",
      "listen": "0.0.0.0",
      "port": 10444,
      "protocol": "vless",
      "settings": {
        "clients": [
          { "id": "${UUID}", "flow": "xtls-rprx-vision" },
          { "id": "22222222-3333-4444-5555-666666666666", "flow": "" }
        ],
        "decryption": "none"
      },
      "streamSettings": {
        "network": "raw",
        "security": "reality",
        "realitySettings": {
          "show": false,
          "target": "127.0.0.1:19443",
          "xver": 0,
          "serverNames": ["vless-test.local"],
          "privateKey": "${REALITY_PRIV}",
          "shortIds": ["${REALITY_SHORT_ID}", ""]
        }
      }
    },
    {
      "tag": "vless-xhttp-tls",
      "listen": "0.0.0.0",
      "port": 10445,
      "protocol": "vless",
      "settings": {
        "clients": [
          { "id": "${UUID}", "flow": "" }
        ],
        "decryption": "none"
      },
      "streamSettings": {
        "network": "xhttp",
        "xhttpSettings": {
          "path": "/vless-xhttp",
          "mode": "auto"
        },
        "security": "tls",
        "tlsSettings": {
          "alpn": ["h2", "http/1.1"],
          "certificates": [
            {
              "certificateFile": "${CERT_DIR}/server.crt",
              "keyFile": "${CERT_DIR}/server.key"
            }
          ]
        }
      }
    },
    {
      "tag": "vless-xhttp-reality",
      "listen": "0.0.0.0",
      "port": 10446,
      "protocol": "vless",
      "settings": {
        "clients": [
          { "id": "${UUID}", "flow": "" }
        ],
        "decryption": "none"
      },
      "streamSettings": {
        "network": "xhttp",
        "xhttpSettings": {
          "path": "/vless-xhttp-reality",
          "mode": "auto"
        },
        "security": "reality",
        "realitySettings": {
          "show": false,
          "target": "127.0.0.1:19443",
          "xver": 0,
          "serverNames": ["vless-test.local"],
          "privateKey": "${REALITY_PRIV}",
          "shortIds": ["${REALITY_SHORT_ID}", ""]
        }
      }
    },
    {
      "tag": "baseline-socks",
      "listen": "0.0.0.0",
      "port": 10808,
      "protocol": "socks",
      "settings": {
        "auth": "noauth"
      }
    }
  ],
  "outbounds": [
    {
      "protocol": "freedom",
      "tag": "direct",
      "settings": {
        "finalRules": [
          {
            "action": "allow",
            "ip": ["127.0.0.1/32"],
            "port": "19001"
          }
        ]
      }
    }
  ]
}
EOF

echo "Xray test server starting (cert pin=$(cat "$CERT_DIR/pin.sha256"))"
exec /usr/local/bin/xray run -c /tmp/vless-test/conf/xray-server.json
