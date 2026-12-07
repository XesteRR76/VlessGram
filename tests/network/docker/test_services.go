package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"flag"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/net/http2"
)

func main() {
	mode := flag.String("mode", "server", "server or gen-certs")
	certDir := flag.String("cert-dir", "/etc/vless-test/certs", "certificate output dir")
	echoAddr := flag.String("echo-addr", "127.0.0.1:19001", "TCP echo server listen addr")
	h2Addr := flag.String("h2-addr", "127.0.0.1:19443", "TLS 1.3 + H2 REALITY target listen addr")
	flag.Parse()

	if *mode == "gen-certs" {
		if err := generateTestCerts(*certDir); err != nil {
			log.Fatalf("gen-certs failed: %v", err)
		}
		return
	}

	if err := generateTestCerts(*certDir); err != nil {
		log.Fatalf("ensure certs failed: %v", err)
	}

	go runEchoServer(*echoAddr)
	runH2Target(*h2Addr, filepath.Join(*certDir, "server.crt"), filepath.Join(*certDir, "server.key"))
}

func generateTestCerts(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	tmpl := x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "vless-test.local"},
		NotBefore:    time.Now().Add(-1 * time.Hour),
		NotAfter:     time.Now().Add(48 * time.Hour),
		KeyUsage:     x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"vless-test.local", "localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
		IsCA:         true,
		BasicConstraintsValid: true,
	}
	derBytes, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		return err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: derBytes})
	keyBytes, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		return err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyBytes})

	sum := sha256.Sum256(derBytes)
	pinHex := hex.EncodeToString(sum[:])

	if err := os.WriteFile(filepath.Join(dir, "server.crt"), certPEM, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "server.key"), keyPEM, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "pin.sha256"), []byte(pinHex), 0o644); err != nil {
		return err
	}
	fmt.Printf("Generated ephemeral test cert in %s (sha256=%s)\n", dir, pinHex)
	return nil
}

func runEchoServer(addr string) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("echo listen failed: %v", err)
	}
	log.Printf("TCP echo service listening on %s", addr)
	for {
		c, err := ln.Accept()
		if err != nil {
			continue
		}
		go func(conn net.Conn) {
			defer conn.Close()
			_, _ = io.Copy(conn, conn)
		}(c)
	}
}

func runH2Target(addr, crtPath, keyPath string) {
	cert, err := tls.LoadX509KeyPair(crtPath, keyPath)
	if err != nil {
		log.Fatalf("load h2 cert failed: %v", err)
	}
	srv := &http.Server{
		Addr: addr,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("OK\n"))
		}),
		TLSConfig: &tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS13,
			NextProtos:   []string{"h2", "http/1.1"},
		},
	}
	_ = http2.ConfigureServer(srv, &http2.Server{})
	log.Printf("TLS 1.3 + H2 REALITY target listening on %s", addr)
	log.Fatal(srv.ListenAndServeTLS("", ""))
}
