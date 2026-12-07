package config

import (
	"strings"
	"testing"
)

const testUUID = "11111111-2222-3333-4444-555555555555"
const testPBK = "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG"

func TestParseVLESSTCPTLSWithVision(t *testing.T) {
	uri := "vless://" + testUUID + "@example.com:443?encryption=none&security=tls&type=tcp&flow=xtls-rprx-vision&sni=cdn.example.com&fp=chrome&alpn=h2,http/1.1#Moscow%20%F0%9F%9A%80"
	p, err := ParseVLESSLink(uri)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p.UUID != testUUID || p.Address != "example.com" || p.Port != 443 {
		t.Fatalf("unexpected endpoint: %+v", p)
	}
	if p.Network != "raw" || p.Security != "tls" || p.Flow != "xtls-rprx-vision" {
		t.Fatalf("unexpected transport/security: %+v", p)
	}
	if p.SNI != "cdn.example.com" || p.Fingerprint != "chrome" || len(p.ALPN) != 2 {
		t.Fatalf("unexpected TLS fields: %+v", p)
	}
	if p.Name != "Moscow 🚀" {
		t.Fatalf("unexpected remark: %q", p.Name)
	}
}

func TestParseVLESSIPv6RealityXHTTP(t *testing.T) {
	uri := "vless://" + testUUID + "@[2001:db8::1]:8443?security=reality&type=xhttp&sni=www.cloudflare.com&fp=firefox&pbk=" + testPBK + "&sid=a1b2c3d4&spx=%2Fsearch&host=cdn.example.org&path=%2Fxhttp&mode=stream-one&extra=%7B%22scMaxEachPostBytes%22%3A1000000%7D&customFoo=bar#IPv6%20Node"
	p, err := ParseVLESSLink(uri)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if p.Address != "2001:db8::1" || p.Port != 8443 {
		t.Fatalf("unexpected ipv6 host/port: %s:%d", p.Address, p.Port)
	}
	if p.Network != "xhttp" || p.Security != "reality" || p.Mode != "stream-one" {
		t.Fatalf("unexpected xhttp reality: %+v", p)
	}
	if p.SpiderX != "/search" || p.Path != "/xhttp" || p.Host != "cdn.example.org" {
		t.Fatalf("unexpected xhttp params: %+v", p)
	}
	if len(p.UnknownParams["customFoo"]) != 1 || p.UnknownParams["customFoo"][0] != "bar" {
		t.Fatalf("expected unknown param preserved, got: %+v", p.UnknownParams)
	}
	if len(p.Warnings) == 0 {
		t.Fatalf("expected warning for unrecognized URI params")
	}

	roundTrip, err := p.BuildShareLink()
	if err != nil {
		t.Fatalf("BuildShareLink failed: %v", err)
	}
	if !strings.Contains(roundTrip, "[2001:db8::1]:8443") || !strings.Contains(roundTrip, "customFoo=bar") {
		t.Fatalf("round-trip missing ipv6 or unknown param: %s", roundTrip)
	}
}

func TestRejectInvalidAndInsecureConfigs(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"empty", ""},
		{"bad_uuid", "vless://not-a-uuid@example.com:443?security=tls&type=tcp"},
		{"bad_port", "vless://" + testUUID + "@example.com:70000?security=tls&type=tcp"},
		{"vision_on_xhttp", "vless://" + testUUID + "@example.com:443?security=tls&type=xhttp&flow=xtls-rprx-vision"},
		{"reality_missing_pbk", "vless://" + testUUID + "@example.com:443?security=reality&type=tcp&sni=example.com&fp=chrome"},
		{"reality_bad_spx", "vless://" + testUUID + "@example.com:443?security=reality&type=tcp&sni=example.com&fp=chrome&pbk=" + testPBK + "&spx=noslash"},
		{"allow_insecure", "vless://" + testUUID + "@example.com:443?security=tls&type=tcp&allowInsecure=1"},
		{"no_security", "vless://" + testUUID + "@example.com:443?security=none&type=tcp"},
		{"unknown_fp", "vless://" + testUUID + "@example.com:443?security=tls&type=tcp&fp=not_a_real_browser"},
		{"json_with_inbound", `{"inbounds":[{"port":1080,"protocol":"socks"}],"outbounds":[{"protocol":"vless"}]}`},
		{"json_with_routing", `{"routing":{"rules":[]},"outbounds":[{"protocol":"vless"}]}`},
		{"json_non_vless", `{"outbounds":[{"protocol":"freedom"}]}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ParseInput(tc.raw); err == nil {
				t.Fatalf("expected error for case %s, got nil", tc.name)
			}
		})
	}
}

func TestParseJSONOutboundAndBatch(t *testing.T) {
	xrayJSON := `{
		"outbounds": [
			{
				"tag": "xray-node",
				"protocol": "vless",
				"settings": {
					"vnext": [
						{
							"address": "198.51.100.10",
							"port": 443,
							"users": [
								{
									"id": "11111111-2222-3333-4444-555555555555",
									"encryption": "none",
									"flow": "xtls-rprx-vision"
								}
							]
						}
					]
				},
				"streamSettings": {
					"network": "raw",
					"security": "reality",
					"realitySettings": {
						"serverName": "example.com",
						"fingerprint": "chrome",
						"publicKey": "` + testPBK + `",
						"shortId": "01ab",
						"spiderX": "/"
					}
				}
			}
		]
	}`
	p, err := ParseJSONProfile(xrayJSON)
	if err != nil {
		t.Fatalf("ParseJSONProfile failed: %v", err)
	}
	if p.Name != "xray-node" || p.Address != "198.51.100.10" || p.Flow != "xtls-rprx-vision" || p.ShortID != "01ab" {
		t.Fatalf("unexpected parsed Xray outbound: %+v", p)
	}

	batch := strings.Join([]string{
		"# comment",
		"vless://" + testUUID + "@a.example.com:443?security=tls&type=tcp#First",
		"vless://" + testUUID + "@b.example.com:443?security=tls&type=xhttp&path=%2Fx#Second",
	}, "\n")
	list, err := ParseBatch(batch)
	if err != nil {
		t.Fatalf("ParseBatch failed: %v", err)
	}
	if len(list) != 2 || list[0].Name != "First" || list[1].Network != "xhttp" {
		t.Fatalf("unexpected batch result: %+v", list)
	}
}

func TestRedactText(t *testing.T) {
	raw := "failed dialing vless://" + testUUID + "@example.com:443?security=tls#Test"
	redacted := RedactText(raw)
	if strings.Contains(redacted, testUUID) {
		t.Fatalf("UUID leaked in redacted text: %s", redacted)
	}
}
