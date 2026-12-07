package transport

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestByteRingWraparoundAndBackpressure(t *testing.T) {
	r := newByteRing(16)
	if n := r.write([]byte("0123456789")); n != 10 {
		t.Fatalf("expected 10 written, got %d", n)
	}
	buf := make([]byte, 6)
	if n := r.read(buf); n != 6 || string(buf) != "012345" {
		t.Fatalf("unexpected read: %d %q", n, string(buf))
	}
	// Wrap around tail
	if n := r.write([]byte("ABCDEFGHIJKLMN")); n != 12 {
		t.Fatalf("expected partial write 12, got %d", n)
	}
	if r.availWrite() != 0 {
		t.Fatalf("expected ring full, availWrite=%d", r.availWrite())
	}
	all := make([]byte, 16)
	if n := r.read(all); n != 16 || string(all) != "6789ABCDEFGHIJKL" {
		t.Fatalf("unexpected wrapped read: %d %q", n, string(all))
	}
}

func TestStreamConnTimeoutEOFAndShutdown(t *testing.T) {
	c1, c2 := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	_ = ctx
	released := false
	sc := newStreamConn(1, nil, c1, cancel, &errorFeedback{}, func() {
		released = true
	})

	// Non-blocking read when empty -> ErrWouldBlock
	buf := make([]byte, 32)
	if _, err := sc.Read(buf, 0); !errors.Is(err, ErrWouldBlock) {
		t.Fatalf("expected ErrWouldBlock, got %v", err)
	}
	// Blocking read timeout
	if _, err := sc.Read(buf, 30); !errors.Is(err, ErrTimeout) {
		t.Fatalf("expected ErrTimeout, got %v", err)
	}

	// Bidirectional data + partial read
	done := make(chan error, 1)
	go func() {
		payload := []byte("hello-vlessgram-stream")
		_, err := c2.Write(payload)
		if err != nil {
			done <- err
			return
		}
		echo := make([]byte, 11)
		if _, err := io.ReadFull(c2, echo); err != nil {
			done <- err
			return
		}
		if string(echo) != "client-ping" {
			done <- errors.New("unexpected echo payload")
			return
		}
		_ = c2.Close()
		done <- nil
	}()

	got := make([]byte, 64)
	n, err := sc.Read(got, 1000)
	if err != nil || string(got[:n]) != "hello-vlessgram-stream" {
		t.Fatalf("unexpected StreamConn read: n=%d err=%v data=%q", n, err, string(got[:n]))
	}
	if wn, werr := sc.Write([]byte("client-ping"), 1000); werr != nil || wn != 11 {
		t.Fatalf("unexpected StreamConn write: wn=%d err=%v", wn, werr)
	}
	if err := <-done; err != nil {
		t.Fatalf("peer error: %v", err)
	}

	// EOF expected after peer closed
	if _, err := sc.Read(got, 1000); !errors.Is(err, io.EOF) {
		t.Fatalf("expected io.EOF, got %v", err)
	}

	if err := sc.Close(); err != nil {
		t.Fatalf("close failed: %v", err)
	}
	if !released {
		t.Fatalf("expected release callback on close")
	}
}

func TestStreamConnLargeTransferAndGoroutineCleanup(t *testing.T) {
	runtime.GC()
	before := runtime.NumGoroutine()

	c1, c2 := net.Pipe()
	_, cancel := context.WithCancel(context.Background())
	sc := newStreamConn(2, nil, c1, cancel, &errorFeedback{}, nil)

	const totalBytes = 2 * 1024 * 1024
	payload := bytes.Repeat([]byte{0x5A, 0xA5, 0x11, 0x22}, totalBytes/4)

	go func() {
		defer c2.Close()
		_, _ = c2.Write(payload)
	}()

	received := make([]byte, 0, totalBytes)
	chunk := make([]byte, 32*1024)
	for len(received) < totalBytes {
		n, err := sc.Read(chunk, 3000)
		if n > 0 {
			received = append(received, chunk[:n]...)
		}
		if err != nil {
			t.Fatalf("unexpected read err after %d bytes: %v", len(received), err)
		}
	}
	if !bytes.Equal(received, payload) {
		t.Fatalf("payload mismatch")
	}
	_ = sc.Close()

	time.Sleep(50 * time.Millisecond)
	after := runtime.NumGoroutine()
	if after > before+2 {
		t.Fatalf("possible goroutine leak: before=%d after=%d", before, after)
	}
}

func TestEngineLifecycleAndConfigSwitch(t *testing.T) {
	eng, err := NewEngine()
	if err != nil {
		t.Fatalf("NewEngine failed: %v", err)
	}
	defer eng.Destroy()

	uri1 := "vless://11111111-2222-3333-4444-555555555555@127.0.0.1:443?security=tls&type=tcp&sni=example.com#One"
	if err := eng.ApplyConfig(uri1); err != nil {
		t.Fatalf("ApplyConfig 1 failed: %v", err)
	}

	uri2 := "vless://11111111-2222-3333-4444-555555555555@127.0.0.1:8443?security=reality&type=xhttp&sni=example.com&fp=chrome&pbk=abcdefghijklmnopqrstuvwxyz0123456789ABCDEFG&sid=01ab&path=%2Fx#Two"
	if err := eng.ApplyConfig(uri2); err != nil {
		t.Fatalf("ApplyConfig 2 failed: %v", err)
	}

	stats, err := eng.StatsJSON()
	if err != nil || !strings.Contains(stats, "127.0.0.1:8443") {
		t.Fatalf("unexpected stats: %s err=%v", stats, err)
	}

	if err := SetDNSServers("1.1.1.1,8.8.8.8:53"); err != nil {
		t.Fatalf("SetDNSServers failed: %v", err)
	}
	if err := SetDNSServers("not-an-ip"); err == nil {
		t.Fatalf("expected invalid DNS error")
	}
	if err := SetDNSServers("system"); err != nil {
		t.Fatalf("reset DNS failed: %v", err)
	}
}
