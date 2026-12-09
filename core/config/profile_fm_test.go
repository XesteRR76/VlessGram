package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseVLESSFragmentAndXHTTP(t *testing.T) {
	const tcpFragURI = "vless://5db26a1c-7390-4f8c-9b7c-6f7b4297be9a@germ.jabnet.site:443?encryption=none&flow=xtls-rprx-vision&type=tcp&security=tls&sni=germ.jabnet.site&fp=firefox&alpn=h2%2Chttp%2F1.1&fm=%7B%22tcp%22%3A%5B%7B%22type%22%3A%22fragment%22%2C%22settings%22%3A%7B%22delay%22%3A%220%22%2C%22length%22%3A%226-12%22%2C%22packets%22%3A%22tlshello%22%2C%22maxSplit%22%3A%226-12%22%7D%7D%5D%7D#%F0%9F%87%A9%F0%9F%87%AA%20%D0%93%D0%B5%D1%80%D0%BC%D0%B0%D0%BD%D0%B8%D1%8F"

	p, err := ParseInput(tcpFragURI)
	if err != nil {
		t.Fatalf("ParseInput(tcp+fm) failed: %v", err)
	}
	if p.Network != "raw" || p.Flow != "xtls-rprx-vision" || len(p.FinalMask) == 0 {
		t.Fatalf("unexpected parsed tcp profile: network=%q flow=%q fm=%s", p.Network, p.Flow, string(p.FinalMask))
	}
	if _, err := p.BuildXrayOutboundConfig("proxy-tcp-fm"); err != nil {
		t.Fatalf("BuildXrayOutboundConfig(tcp+fm) failed: %v", err)
	}
	share, err := p.BuildShareLink()
	if err != nil || !strings.Contains(share, "fm=") {
		t.Fatalf("BuildShareLink missing fm: err=%v share=%q", err, share)
	}

	reParsed, err := ParseVLESSLink(share)
	if err != nil {
		t.Fatalf("ParseVLESSLink(share) failed: %v", err)
	}
	var fmOrig, fmRound map[string]any
	if err := json.Unmarshal(p.FinalMask, &fmOrig); err != nil {
		t.Fatalf("unmarshal orig fm: %v", err)
	}
	if err := json.Unmarshal(reParsed.FinalMask, &fmRound); err != nil {
		t.Fatalf("unmarshal roundtrip fm: %v", err)
	}
	if len(fmOrig["tcp"].([]any)) != 1 || len(fmRound["tcp"].([]any)) != 1 {
		t.Fatalf("unexpected fm tcp masks: orig=%v round=%v", fmOrig, fmRound)
	}

	const xhttpFragURI = "vless://5db26a1c-7390-4f8c-9b7c-6f7b4297be9a@germ.jabnet.site:443?encryption=none&type=xhttp&security=tls&sni=germ.jabnet.site&path=%2F&mode=auto&fm=%7B%22tcp%22%3A%5B%7B%22type%22%3A%22fragment%22%2C%22settings%22%3A%7B%22delay%22%3A%220%22%2C%22length%22%3A%226-12%22%2C%22packets%22%3A%22tlshello%22%2C%22maxSplit%22%3A%226-12%22%7D%7D%5D%7D#xhttp-fm"
	px, err := ParseInput(xhttpFragURI)
	if err != nil {
		t.Fatalf("ParseInput(xhttp+fm) failed: %v", err)
	}
	if px.Network != "xhttp" || len(px.FinalMask) == 0 {
		t.Fatalf("unexpected parsed xhttp profile: network=%q fm=%s", px.Network, string(px.FinalMask))
	}
	if _, err := px.BuildXrayOutboundConfig("proxy-xhttp-fm"); err != nil {
		t.Fatalf("BuildXrayOutboundConfig(xhttp+fm) failed: %v", err)
	}
}
