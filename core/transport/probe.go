package transport

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/xtls/xray-core/app/proxyman"
	xrayNet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/transport/internet"

	"github.com/xesterr76/vlessgram/core/config"
)

// ProbeReport captures distinct diagnostic stages so the UI and tests can tell
// raw TCP reachability, VLESS+TLS/REALITY/XHTTP handshake, and end-to-end target
// connectivity apart.
type ProbeReport struct {
	TCPOK           bool   `json:"tcpOk"`
	TCPRTTMs        int64  `json:"tcpRttMs"`
	TCPError        string `json:"tcpError,omitempty"`
	HandshakeOK     bool   `json:"handshakeOk"`
	HandshakeRTTMs  int64  `json:"handshakeRttMs"`
	HandshakeError  string `json:"handshakeError,omitempty"`
	TelegramOK      bool   `json:"telegramOk"`
	TelegramRTTMs   int64  `json:"telegramRttMs"`
	TelegramError   string `json:"telegramError,omitempty"`
	Target          string `json:"target,omitempty"`
}

// ProbeProfile runs a 3-stage check:
// 1. Direct TCP connectivity to the VLESS server.
// 2. VLESS transport + security (TLS/REALITY/XHTTP) handshake via Xray internet.Dial.
// 3. End-to-end tunnel reachability to targetHost:targetPort (sending MTProto req_pq_multi when probing Telegram DCs).
func (e *Engine) ProbeProfile(configInput string, targetHost string, targetPort uint16, timeoutMs uint32) (string, error) {
	if timeoutMs == 0 {
		timeoutMs = 8000
	}
	totalTimeout := time.Duration(timeoutMs) * time.Millisecond

	profile, err := config.ParseInput(configInput)
	if err != nil {
		rep := ProbeReport{
			TCPError: config.RedactText(err.Error()),
		}
		b, _ := json.Marshal(rep)
		return string(b), err
	}

	rep := ProbeReport{
		Target: formatHostPort(targetHost, targetPort),
	}

	// Stage 1: Raw TCP check to VLESS server
	serverAddr := formatHostPort(profile.Address, profile.Port)
	t0 := time.Now()
	tcpConn, tcpErr := net.DialTimeout("tcp", serverAddr, totalTimeout)
	rep.TCPRTTMs = time.Since(t0).Milliseconds()
	if tcpErr != nil {
		rep.TCPError = config.RedactText(tcpErr.Error())
		b, _ := json.Marshal(rep)
		return string(b), tcpErr
	}
	_ = tcpConn.Close()
	rep.TCPOK = true

	// Stage 2: Transport + Security handshake (TLS/REALITY/XHTTP) via Xray internet.Dial
	obCfg, err := profile.BuildXrayOutboundConfig("probe-validate")
	if err != nil {
		rep.HandshakeError = config.RedactText(err.Error())
		b, _ := json.Marshal(rep)
		return string(b), err
	}
	senderMsg, err := obCfg.SenderSettings.GetInstance()
	if err != nil {
		rep.HandshakeError = config.RedactText(err.Error())
		b, _ := json.Marshal(rep)
		return string(b), err
	}
	senderCfg := senderMsg.(*proxyman.SenderConfig)
	memStream, err := internet.ToMemoryStreamConfig(senderCfg.StreamSettings)
	if err != nil {
		rep.HandshakeError = config.RedactText(err.Error())
		b, _ := json.Marshal(rep)
		return string(b), err
	}

	hsCtx, hsCancel := context.WithTimeout(context.Background(), totalTimeout)
	t1 := time.Now()
	hsDest := xrayNet.Destination{
		Network: xrayNet.Network_TCP,
		Address: xrayNet.ParseAddress(profile.Address),
		Port:    xrayNet.Port(profile.Port),
	}
	hsConn, hsErr := internet.Dial(hsCtx, hsDest, memStream)
	rep.HandshakeRTTMs = time.Since(t1).Milliseconds()
	hsCancel()
	if hsErr != nil {
		rep.HandshakeError = config.RedactText(hsErr.Error())
		b, _ := json.Marshal(rep)
		return string(b), hsErr
	}
	_ = hsConn.Close()
	rep.HandshakeOK = true

	// Stage 3: End-to-end tunnel connection to targetHost:targetPort
	if strings.TrimSpace(targetHost) == "" || targetPort == 0 {
		b, _ := json.Marshal(rep)
		return string(b), nil
	}

	t2 := time.Now()
	sc, err := e.Connect(targetHost, targetPort, configInput, timeoutMs)
	if err != nil {
		rep.TelegramRTTMs = time.Since(t2).Milliseconds()
		rep.TelegramError = config.RedactText(err.Error())
		b, _ := json.Marshal(rep)
		return string(b), err
	}
	defer sc.Close()

	// Send an abridged-format unencrypted MTProto req_pq_multi probe when targeting port 443/80/5222
	// or wait for roundtrip response if Telegram DC.
	probePkt := buildMTProtoReqPQMultiAbridged()
	if _, err := sc.Write(probePkt, timeoutMs); err != nil {
		rep.TelegramRTTMs = time.Since(t2).Milliseconds()
		rep.TelegramError = config.RedactText(err.Error())
		b, _ := json.Marshal(rep)
		return string(b), err
	}
	respBuf := make([]byte, 256)
	n, readErr := sc.Read(respBuf, timeoutMs)
	rep.TelegramRTTMs = time.Since(t2).Milliseconds()
	if readErr != nil || n == 0 {
		if readErr != nil {
			rep.TelegramError = config.RedactText(readErr.Error())
		} else {
			rep.TelegramError = "empty response from target"
		}
		b, _ := json.Marshal(rep)
		return string(b), fmt.Errorf("target read failed: %s", rep.TelegramError)
	}

	rep.TelegramOK = true
	b, _ := json.Marshal(rep)
	return string(b), nil
}

// buildMTProtoReqPQMultiAbridged constructs a valid Telegram MTProto abridged-protocol
// req_pq_multi frame (header byte 0xEF, 16-byte length + unencrypted MTProto message).
func buildMTProtoReqPQMultiAbridged() []byte {
	var nonce [16]byte
	_, _ = rand.Read(nonce[:])
	msgID := uint64(time.Now().Unix()) << 32

	// Unencrypted MTProto body: auth_key_id(8=0) + msg_id(8) + msg_len(4=20) + req_pq_multi(0xbe7e8ef1) + nonce(16) = 40 bytes
	body := make([]byte, 40)
	binary.LittleEndian.PutUint64(body[8:16], msgID)
	binary.LittleEndian.PutUint32(body[16:20], 20)
	binary.LittleEndian.PutUint32(body[20:24], 0xbe7e8ef1) // req_pq_multi
	copy(body[24:40], nonce[:])

	// Abridged framing: 0xEF + len/4 (10)
	pkt := make([]byte, 0, 42)
	pkt = append(pkt, 0xef, byte(len(body)/4))
	pkt = append(pkt, body...)
	return pkt
}
