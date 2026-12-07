package transport

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	xrayNet "github.com/xtls/xray-core/common/net"
)

var (
	dnsMu           sync.Mutex
	dnsInitOnce     sync.Once
	origNetResolver *net.Resolver
	origXrayRes     *net.Resolver
	dnsCounter      atomic.Uint64
)

// SetDNSServers updates process-wide Go and Xray-core default resolvers.
// On Android, /etc/resolv.conf does not exist, so active network DNS servers
// from ConnectivityManager.LinkProperties must be installed here.
func SetDNSServers(csvServers string) error {
	dnsInitOnce.Do(func() {
		origNetResolver = net.DefaultResolver
		origXrayRes = xrayNet.DefaultResolver
	})

	trimmed := strings.TrimSpace(csvServers)
	if trimmed == "" || strings.EqualFold(trimmed, "system") {
		dnsMu.Lock()
		net.DefaultResolver = origNetResolver
		xrayNet.DefaultResolver = origXrayRes
		dnsMu.Unlock()
		return nil
	}

	parts := strings.Split(trimmed, ",")
	endpoints := make([]string, 0, len(parts))
	for _, raw := range parts {
		item := strings.TrimSpace(raw)
		if item == "" {
			continue
		}
		if _, _, err := net.SplitHostPort(item); err != nil {
			ip := net.ParseIP(strings.Trim(item, "[]"))
			if ip == nil {
				return fmt.Errorf("invalid DNS server %q", item)
			}
			item = net.JoinHostPort(ip.String(), "53")
		}
		endpoints = append(endpoints, item)
	}
	if len(endpoints) == 0 {
		return fmt.Errorf("no valid DNS server endpoints in %q", csvServers)
	}

	dialer := &net.Dialer{Timeout: 5 * time.Second}
	resolver := &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			idx := int(dnsCounter.Add(1)-1) % len(endpoints)
			var lastErr error
			for off := 0; off < len(endpoints); off++ {
				target := endpoints[(idx+off)%len(endpoints)]
				conn, err := dialer.DialContext(ctx, network, target)
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			return nil, lastErr
		},
	}

	dnsMu.Lock()
	net.DefaultResolver = resolver
	xrayNet.DefaultResolver = resolver
	dnsMu.Unlock()
	return nil
}
