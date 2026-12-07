package main

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"syscall"
	"time"

	"github.com/xesterr76/vlessgram/core/transport"
)

type BenchmarkResult struct {
	Mode              string  `json:"mode"`
	ConnectLatencyMs  float64 `json:"connectLatencyMs"`
	TransferMiB       float64 `json:"transferMiB"`
	ThroughputMiBPerS float64 `json:"throughputMiBPerSec"`
	CPUUserMs         float64 `json:"cpuUserMs"`
	CPUSysMs          float64 `json:"cpuSysMs"`
	HeapAllocMiB      float64 `json:"heapAllocMiB"`
}

func socks5Dial(proxyAddr, targetHost string, targetPort uint16) (net.Conn, error) {
	c, err := net.DialTimeout("tcp", proxyAddr, 5*time.Second)
	if err != nil {
		return nil, err
	}
	if _, err := c.Write([]byte{0x05, 0x01, 0x00}); err != nil {
		c.Close()
		return nil, err
	}
	resp := make([]byte, 2)
	if _, err := io.ReadFull(c, resp); err != nil || resp[0] != 0x05 || resp[1] != 0x00 {
		c.Close()
		return nil, fmt.Errorf("socks5 auth failed: %v %x", err, resp)
	}
	ip := net.ParseIP(targetHost).To4()
	req := make([]byte, 0, 10)
	req = append(req, 0x05, 0x01, 0x00, 0x01)
	req = append(req, ip...)
	var pb [2]byte
	binary.BigEndian.PutUint16(pb[:], targetPort)
	req = append(req, pb[:]...)
	if _, err := c.Write(req); err != nil {
		c.Close()
		return nil, err
	}
	reply := make([]byte, 10)
	if _, err := io.ReadFull(c, reply); err != nil || reply[1] != 0x00 {
		c.Close()
		return nil, fmt.Errorf("socks5 connect failed: %v %x", err, reply)
	}
	return c, nil
}

func usageCPU() (time.Duration, time.Duration) {
	var ru syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &ru)
	return time.Duration(ru.Utime.Nano()), time.Duration(ru.Stime.Nano())
}

func benchDirect(echoAddr string, payload []byte) BenchmarkResult {
	u0, s0 := usageCPU()
	t0 := time.Now()
	c, err := net.DialTimeout("tcp", echoAddr, 5*time.Second)
	if err != nil {
		panic(err)
	}
	lat := time.Since(t0)
	defer c.Close()

	t1 := time.Now()
	go func() { _, _ = c.Write(payload) }()
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(c, got); err != nil {
		panic(err)
	}
	dur := time.Since(t1)
	u1, s1 := usageCPU()
	if !bytes.Equal(got, payload) {
		panic("direct mismatch")
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	mib := float64(len(payload)) / (1024 * 1024)
	return BenchmarkResult{
		Mode:              "direct-tcp",
		ConnectLatencyMs:  float64(lat.Microseconds()) / 1000.0,
		TransferMiB:       mib,
		ThroughputMiBPerS: mib / dur.Seconds(),
		CPUUserMs:         float64((u1 - u0).Microseconds()) / 1000.0,
		CPUSysMs:          float64((s1 - s0).Microseconds()) / 1000.0,
		HeapAllocMiB:      float64(ms.HeapAlloc) / (1024 * 1024),
	}
}

func benchSocks5(socksAddr, targetHost string, targetPort uint16, payload []byte) BenchmarkResult {
	u0, s0 := usageCPU()
	t0 := time.Now()
	c, err := socks5Dial(socksAddr, targetHost, targetPort)
	if err != nil {
		panic(err)
	}
	lat := time.Since(t0)
	defer c.Close()

	t1 := time.Now()
	go func() { _, _ = c.Write(payload) }()
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(c, got); err != nil {
		panic(err)
	}
	dur := time.Since(t1)
	u1, s1 := usageCPU()
	if !bytes.Equal(got, payload) {
		panic("socks5 mismatch")
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	mib := float64(len(payload)) / (1024 * 1024)
	return BenchmarkResult{
		Mode:              "baseline-socks5-loopback",
		ConnectLatencyMs:  float64(lat.Microseconds()) / 1000.0,
		TransferMiB:       mib,
		ThroughputMiBPerS: mib / dur.Seconds(),
		CPUUserMs:         float64((u1 - u0).Microseconds()) / 1000.0,
		CPUSysMs:          float64((s1 - s0).Microseconds()) / 1000.0,
		HeapAllocMiB:      float64(ms.HeapAlloc) / (1024 * 1024),
	}
}

func benchVLESS(label, uri, targetHost string, targetPort uint16, payload []byte) BenchmarkResult {
	eng, err := transport.NewEngine()
	if err != nil {
		panic(err)
	}
	defer eng.Destroy()
	if err := eng.ApplyConfig(uri); err != nil {
		panic(err)
	}

	u0, s0 := usageCPU()
	t0 := time.Now()
	sc, err := eng.Connect(targetHost, targetPort, "", 10000)
	if err != nil {
		panic(err)
	}
	lat := time.Since(t0)
	defer sc.Close()

	t1 := time.Now()
	errCh := make(chan error, 1)
	go func() {
		off := 0
		for off < len(payload) {
			n, werr := sc.Write(payload[off:], 15000)
			if werr != nil || n <= 0 {
				errCh <- werr
				return
			}
			off += n
		}
		errCh <- nil
	}()
	got := make([]byte, 0, len(payload))
	buf := make([]byte, 64*1024)
	for len(got) < len(payload) {
		n, rerr := sc.Read(buf, 15000)
		if n > 0 {
			got = append(got, buf[:n]...)
		}
		if rerr != nil {
			panic(rerr)
		}
	}
	if werr := <-errCh; werr != nil {
		panic(werr)
	}
	dur := time.Since(t1)
	u1, s1 := usageCPU()
	if !bytes.Equal(got, payload) {
		panic("vless mismatch")
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	mib := float64(len(payload)) / (1024 * 1024)
	return BenchmarkResult{
		Mode:              label,
		ConnectLatencyMs:  float64(lat.Microseconds()) / 1000.0,
		TransferMiB:       mib,
		ThroughputMiBPerS: mib / dur.Seconds(),
		CPUUserMs:         float64((u1 - u0).Microseconds()) / 1000.0,
		CPUSysMs:          float64((s1 - s0).Microseconds()) / 1000.0,
		HeapAllocMiB:      float64(ms.HeapAlloc) / (1024 * 1024),
	}
}

func main() {
	socksAddr := flag.String("socks", "", "SOCKS5 baseline address")
	directAddr := flag.String("direct", "", "Direct TCP echo address (optional)")
	targetHost := flag.String("target-host", "127.0.0.1", "Target echo host")
	targetPort := flag.Int("target-port", 19001, "Target echo port")
	mb := flag.Int("mib", 8, "Payload size in MiB")
	tcpTLS := flag.String("tcp-tls", "", "VLESS TCP+TLS URI")
	tcpReality := flag.String("tcp-reality", "", "VLESS TCP+REALITY URI")
	xhttpTLS := flag.String("xhttp-tls", "", "VLESS XHTTP+TLS URI")
	xhttpReality := flag.String("xhttp-reality", "", "VLESS XHTTP+REALITY URI")
	flag.Parse()

	payload := make([]byte, *mb*1024*1024)
	_, _ = rand.Read(payload)

	var results []BenchmarkResult
	if *directAddr != "" {
		results = append(results, benchDirect(*directAddr, payload))
	}
	if *socksAddr != "" {
		results = append(results, benchSocks5(*socksAddr, *targetHost, uint16(*targetPort), payload))
	}
	if *tcpTLS != "" {
		results = append(results, benchVLESS("vless-inproc-tcp-tls", *tcpTLS, *targetHost, uint16(*targetPort), payload))
	}
	if *tcpReality != "" {
		results = append(results, benchVLESS("vless-inproc-tcp-reality", *tcpReality, *targetHost, uint16(*targetPort), payload))
	}
	if *xhttpTLS != "" {
		results = append(results, benchVLESS("vless-inproc-xhttp-tls", *xhttpTLS, *targetHost, uint16(*targetPort), payload))
	}
	if *xhttpReality != "" {
		results = append(results, benchVLESS("vless-inproc-xhttp-reality", *xhttpReality, *targetHost, uint16(*targetPort), payload))
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(results)
}
