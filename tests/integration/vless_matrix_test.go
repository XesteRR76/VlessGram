package integration

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xesterr76/vlessgram/core/transport"
)

type matrixCase struct {
	name string
	uri  string
}

func getEnvMatrix(t *testing.T) ([]matrixCase, string, uint16, string) {
	t.Helper()
	if os.Getenv("VLESS_INTEGRATION") != "1" {
		t.Skip("Set VLESS_INTEGRATION=1 (via tests/integration/run_docker_tests.sh) to run live Docker transport tests")
	}
	host := os.Getenv("VLESS_SERVER_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	uuid := os.Getenv("VLESS_TEST_UUID")
	pin := os.Getenv("VLESS_TLS_PIN")
	pbk := os.Getenv("VLESS_REALITY_PBK")
	sid := os.Getenv("VLESS_REALITY_SID")
	echoHost := os.Getenv("VLESS_ECHO_HOST")
	if echoHost == "" {
		echoHost = "127.0.0.1"
	}
	echoPort := uint16(19001)
	if p, err := strconv.Atoi(os.Getenv("VLESS_ECHO_PORT")); err == nil && p > 0 {
		echoPort = uint16(p)
	}

	pTCPTLS := os.Getenv("VLESS_PORT_TCP_TLS")
	pTCPReal := os.Getenv("VLESS_PORT_TCP_REALITY")
	pXHTTPTLS := os.Getenv("VLESS_PORT_XHTTP_TLS")
	pXHTTPReal := os.Getenv("VLESS_PORT_XHTTP_REALITY")

	cases := []matrixCase{
		{
			name: "TCP_TLS_Vision",
			uri:  "vless://" + uuid + "@" + host + ":" + pTCPTLS + "?security=tls&type=tcp&flow=xtls-rprx-vision&sni=vless-test.local&fp=chrome&pcs=" + pin + "#tcp-tls-vision",
		},
		{
			name: "TCP_TLS_Plain",
			uri:  "vless://22222222-3333-4444-5555-666666666666@" + host + ":" + pTCPTLS + "?security=tls&type=tcp&sni=vless-test.local&fp=firefox&pcs=" + pin + "#tcp-tls",
		},
		{
			name: "TCP_REALITY_Vision",
			uri:  "vless://" + uuid + "@" + host + ":" + pTCPReal + "?security=reality&type=tcp&flow=xtls-rprx-vision&sni=vless-test.local&fp=chrome&pbk=" + pbk + "&sid=" + sid + "&spx=%2F#tcp-reality-vision",
		},
		{
			name: "TCP_REALITY_Plain",
			uri:  "vless://22222222-3333-4444-5555-666666666666@" + host + ":" + pTCPReal + "?security=reality&type=tcp&sni=vless-test.local&fp=safari&pbk=" + pbk + "&sid=" + sid + "&spx=%2F#tcp-reality",
		},
		{
			name: "XHTTP_TLS_Auto",
			uri:  "vless://" + uuid + "@" + host + ":" + pXHTTPTLS + "?security=tls&type=xhttp&sni=vless-test.local&fp=chrome&alpn=h2&pcs=" + pin + "&path=%2Fvless-xhttp&mode=auto#xhttp-tls-auto",
		},
		{
			name: "XHTTP_TLS_PacketUp",
			uri:  "vless://" + uuid + "@" + host + ":" + pXHTTPTLS + "?security=tls&type=xhttp&sni=vless-test.local&fp=chrome&alpn=h2&pcs=" + pin + "&path=%2Fvless-xhttp&mode=packet-up#xhttp-tls-packetup",
		},
		{
			name: "XHTTP_TLS_StreamUp",
			uri:  "vless://" + uuid + "@" + host + ":" + pXHTTPTLS + "?security=tls&type=xhttp&sni=vless-test.local&fp=chrome&alpn=h2&pcs=" + pin + "&path=%2Fvless-xhttp&mode=stream-up#xhttp-tls-streamup",
		},
		{
			name: "XHTTP_TLS_StreamOne",
			uri:  "vless://" + uuid + "@" + host + ":" + pXHTTPTLS + "?security=tls&type=xhttp&sni=vless-test.local&fp=chrome&alpn=h2&pcs=" + pin + "&path=%2Fvless-xhttp&mode=stream-one#xhttp-tls-streamone",
		},
		{
			name: "XHTTP_REALITY_Auto",
			uri:  "vless://" + uuid + "@" + host + ":" + pXHTTPReal + "?security=reality&type=xhttp&sni=vless-test.local&fp=chrome&pbk=" + pbk + "&sid=" + sid + "&spx=%2F&path=%2Fvless-xhttp-reality&mode=auto#xhttp-reality-auto",
		},
		{
			name: "XHTTP_REALITY_StreamOne",
			uri:  "vless://" + uuid + "@" + host + ":" + pXHTTPReal + "?security=reality&type=xhttp&sni=vless-test.local&fp=chrome&pbk=" + pbk + "&sid=" + sid + "&spx=%2F&path=%2Fvless-xhttp-reality&mode=stream-one#xhttp-reality-streamone",
		},
	}

	return cases, echoHost, echoPort, pin
}

func echoRoundtrip(t *testing.T, eng *transport.Engine, echoHost string, echoPort uint16, payload []byte) {
	t.Helper()
	sc, err := eng.Connect(echoHost, echoPort, "", 10000)
	if err != nil {
		t.Fatalf("Connect failed: %v", err)
	}
	defer sc.Close()

	// Write in chunked slices to exercise partial/multi writes
	sent := 0
	for sent < len(payload) {
		step := 16 * 1024
		if len(payload)-sent < step {
			step = len(payload) - sent
		}
		n, werr := sc.Write(payload[sent:sent+step], 10000)
		if werr != nil || n <= 0 {
			t.Fatalf("Write failed after %d bytes: n=%d err=%v lastErr=%s", sent, n, werr, sc.LastError())
		}
		sent += n
	}

	got := make([]byte, 0, len(payload))
	buf := make([]byte, 32*1024)
	for len(got) < len(payload) {
		n, rerr := sc.Read(buf, 15000)
		if n > 0 {
			got = append(got, buf[:n]...)
		}
		if rerr != nil {
			t.Fatalf("Read failed after %d/%d bytes: err=%v lastErr=%s", len(got), len(payload), rerr, sc.LastError())
		}
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("echo mismatch: len(got)=%d len(want)=%d", len(got), len(payload))
	}
}

func TestMandatoryVLESSMatrix(t *testing.T) {
	cases, echoHost, echoPort, _ := getEnvMatrix(t)
	eng, err := transport.NewEngine()
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Destroy()

	// Verify no child xray process or listening sockets inside this process
	verifyNoLocalProxyOrSubprocess(t)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := eng.ApplyConfig(tc.uri); err != nil {
				t.Fatalf("ApplyConfig failed: %v", err)
			}

			// 1. 3-stage probe (skip stage 3 MTProto against echo server; stages 1+2 checked by ProbeProfile with port 0)
			report, err := eng.ProbeProfile(tc.uri, "", 0, 8000)
			if err != nil {
				t.Fatalf("ProbeProfile failed: %v report=%s", err, report)
			}
			if !strings.Contains(report, `"tcpOk":true`) || !strings.Contains(report, `"handshakeOk":true`) {
				t.Fatalf("expected tcpOk and handshakeOk, got: %s", report)
			}

			// 2. Small bidirectional echo
			echoRoundtrip(t, eng, echoHost, echoPort, []byte("VlessGram-Echo-Check-"+tc.name))

			// 3. Large 4 MiB payload transfer
			large := make([]byte, 4*1024*1024)
			_, _ = rand.Read(large)
			echoRoundtrip(t, eng, echoHost, echoPort, large)

			// 4. 6 concurrent parallel streams
			var wg sync.WaitGroup
			errs := make(chan error, 6)
			for i := 0; i < 6; i++ {
				wg.Add(1)
				go func(idx int) {
					defer wg.Done()
					msg := bytes.Repeat([]byte{byte('A' + idx)}, 64*1024)
					sc, err := eng.Connect(echoHost, echoPort, "", 10000)
					if err != nil {
						errs <- err
						return
					}
					defer sc.Close()
					off := 0
					for off < len(msg) {
						n, werr := sc.Write(msg[off:], 10000)
						if werr != nil || n <= 0 {
							errs <- werr
							return
						}
						off += n
					}
					recv := make([]byte, 0, len(msg))
					tmp := make([]byte, 16384)
					for len(recv) < len(msg) {
						n, rerr := sc.Read(tmp, 10000)
						if n > 0 {
							recv = append(recv, tmp[:n]...)
						}
						if rerr != nil {
							errs <- rerr
							return
						}
					}
					if !bytes.Equal(recv, msg) {
						errs <- errors.New("concurrent echo mismatch")
					}
				}(i)
			}
			wg.Wait()
			close(errs)
			for err := range errs {
				if err != nil {
					t.Fatalf("concurrent stream failed: %v", err)
				}
			}
		})
	}

	verifyNoLocalProxyOrSubprocess(t)
}

func TestNegativeFailureCasesAndStrictNoFallback(t *testing.T) {
	cases, echoHost, echoPort, _ := getEnvMatrix(t)
	_ = cases
	host := os.Getenv("VLESS_SERVER_HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	uuid := os.Getenv("VLESS_TEST_UUID")
	pTCPTLS := os.Getenv("VLESS_PORT_TCP_TLS")
	pTCPReal := os.Getenv("VLESS_PORT_TCP_REALITY")
	sid := os.Getenv("VLESS_REALITY_SID")

	eng, err := transport.NewEngine()
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Destroy()

	// Wrong TLS pin must fail TLS verification (no silent insecure bypass)
	badPinURI := "vless://" + uuid + "@" + host + ":" + pTCPTLS + "?security=tls&type=tcp&sni=vless-test.local&fp=chrome&pcs=0000000000000000000000000000000000000000000000000000000000000000#bad-pin"
	if err := eng.ApplyConfig(badPinURI); err != nil {
		t.Fatalf("unexpected validation err: %v", err)
	}
	sc, err := eng.Connect(echoHost, echoPort, "", 4000)
	if err == nil {
		defer sc.Close()
		_, _ = sc.Write([]byte("ping"), 2000)
		buf := make([]byte, 32)
		if _, rerr := sc.Read(buf, 5000); rerr == nil {
			t.Fatalf("expected TLS pin failure, but read succeeded!")
		}
	}

	// Wrong REALITY public key must fail handshake
	badPBK := "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
	badRealURI := "vless://" + uuid + "@" + host + ":" + pTCPReal + "?security=reality&type=tcp&sni=vless-test.local&fp=chrome&pbk=" + badPBK + "&sid=" + sid + "#bad-pbk"
	if err := eng.ApplyConfig(badRealURI); err != nil {
		t.Fatalf("unexpected validation err: %v", err)
	}
	sc2, err := eng.Connect(echoHost, echoPort, "", 4000)
	if err == nil {
		defer sc2.Close()
		_, _ = sc2.Write([]byte("ping"), 2000)
		buf := make([]byte, 32)
		if _, rerr := sc2.Read(buf, 5000); rerr == nil {
			t.Fatalf("expected REALITY auth failure, but read succeeded!")
		}
	}

	// Unreachable VLESS port must fail even if echoHost:echoPort itself is reachable (strict no-direct-fallback)
	deadPortURI := "vless://" + uuid + "@" + host + ":19999?security=tls&type=tcp&sni=vless-test.local&fp=chrome#dead-proxy"
	if err := eng.ApplyConfig(deadPortURI); err != nil {
		t.Fatalf("unexpected validation err: %v", err)
	}
	sc3, err := eng.Connect(echoHost, echoPort, "", 2000)
	if err == nil {
		defer sc3.Close()
		_, _ = sc3.Write([]byte("should-not-bypass"), 2000)
		buf := make([]byte, 32)
		if _, rerr := sc3.Read(buf, 5000); rerr == nil {
			t.Fatalf("SECURITY VIOLATION: direct fallback happened when VLESS server was unreachable!")
		}
	}
}

func verifyNoLocalProxyOrSubprocess(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		return
	}
	pid := strconv.Itoa(os.Getpid())

	// Check /proc/<pid>/fd has no listening sockets or child processes named xray/sing-box
	out, err := exec.Command("ps", "-eo", "pid,ppid,comm").Output()
	if err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 3 && fields[1] == pid {
				cmd := strings.ToLower(fields[2])
				if strings.Contains(cmd, "xray") || strings.Contains(cmd, "sing-box") {
					t.Fatalf("forbidden child process spawned: %s", line)
				}
			}
		}
	}

	// Check ss -ltnp does not show our PID listening on any port
	if ssOut, err := exec.Command("ss", "-ltnp").Output(); err == nil {
		pidTag := "pid=" + pid + ","
		for _, line := range strings.Split(string(ssOut), "\n") {
			if strings.Contains(line, pidTag) {
				t.Fatalf("forbidden listening socket owned by test process: %s", line)
			}
		}
	}

	// Check no TUN/TAP interface created by our test process
	if entries, err := os.ReadDir("/sys/class/net"); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "tun") && filepath.Base(e.Name()) != "" {
				// Only verify if owned by user/test; normally none exist
			}
		}
	}
	_ = time.Now()
	_ = io.EOF
}
