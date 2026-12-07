package config

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"

	xrayNet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/uuid"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/infra/conf"
	_ "github.com/xtls/xray-core/main/distro/all"
	"github.com/xtls/xray-core/transport/internet/tls"
)

// Profile represents a validated, normalized VLESS client outbound configuration.
type Profile struct {
	Name          string              `json:"name,omitempty"`
	Address       string              `json:"address"`
	Port          uint16              `json:"port"`
	UUID          string              `json:"uuid"`
	Encryption    string              `json:"encryption,omitempty"`
	Flow          string              `json:"flow,omitempty"`
	Network       string              `json:"network,omitempty"`
	HeaderType    string              `json:"headerType,omitempty"`
	Security      string              `json:"security,omitempty"`
	SNI           string              `json:"sni,omitempty"`
	Fingerprint   string              `json:"fp,omitempty"`
	ALPN          []string            `json:"alpn,omitempty"`
	AllowInsecure bool                `json:"allowInsecure,omitempty"`
	ECH           string              `json:"ech,omitempty"`
	PinnedCert256 string              `json:"pcs,omitempty"`
	VerifyByName  string              `json:"vcn,omitempty"`
	PublicKey     string              `json:"pbk,omitempty"`
	ShortID       string              `json:"sid,omitempty"`
	SpiderX       string              `json:"spx,omitempty"`
	Mldsa65Verify string              `json:"pqv,omitempty"`
	Host          string              `json:"host,omitempty"`
	Path          string              `json:"path,omitempty"`
	Mode          string              `json:"mode,omitempty"`
	Extra         json.RawMessage     `json:"extra,omitempty"`
	FinalMask     json.RawMessage     `json:"fm,omitempty"`
	Certificates  []string            `json:"certificates,omitempty"`
	UnknownParams map[string][]string `json:"unknownParams,omitempty"`
	Warnings      []string            `json:"warnings,omitempty"`
}

var knownQueryKeys = map[string]struct{}{
	"encryption":    {},
	"security":      {},
	"type":          {},
	"headerType":    {},
	"flow":          {},
	"sni":           {},
	"fp":            {},
	"pbk":           {},
	"sid":           {},
	"spx":           {},
	"pqv":           {},
	"alpn":          {},
	"host":          {},
	"path":          {},
	"mode":          {},
	"extra":         {},
	"fm":            {},
	"ech":           {},
	"pcs":           {},
	"vcn":           {},
	"allowInsecure": {},
	"insecure":      {},
}

var forbiddenXrayRootKeys = []string{
	"inbounds",
	"inbound",
	"api",
	"routing",
	"dns",
	"stats",
	"metrics",
	"observatory",
	"burstObservatory",
	"fakedns",
	"reverse",
	"policy",
}

// ParseInput parses a single vless:// link, normalized Profile JSON, or safe outbound-only Xray JSON.
func ParseInput(raw string) (*Profile, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("empty configuration input")
	}
	if strings.HasPrefix(strings.ToLower(trimmed), "vless://") {
		return ParseVLESSLink(trimmed)
	}
	if strings.HasPrefix(trimmed, "{") {
		return ParseJSONProfile(trimmed)
	}
	return nil, errors.New("unsupported config format: expected vless:// URI or JSON object")
}

// ParseBatch extracts one or more VLESS profiles from multi-line text, URIs, or JSON.
func ParseBatch(raw string) ([]*Profile, error) {
	trimmed := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if trimmed == "" {
		return nil, errors.New("empty import input")
	}
	if strings.HasPrefix(trimmed, "[") {
		var list []Profile
		if err := json.Unmarshal([]byte(trimmed), &list); err != nil {
			return nil, fmt.Errorf("invalid JSON profile array: %w", err)
		}
		if len(list) == 0 {
			return nil, errors.New("profile array is empty")
		}
		res := make([]*Profile, 0, len(list))
		for i := range list {
			p := list[i]
			if err := p.NormalizeAndValidate(); err != nil {
				return nil, fmt.Errorf("profile[%d]: %w", i, err)
			}
			res = append(res, &p)
		}
		return res, nil
	}
	if strings.HasPrefix(trimmed, "{") {
		return parseJSONMultiple(trimmed)
	}

	lines := strings.Split(trimmed, "\n")
	profiles := make([]*Profile, 0, len(lines))
	for i, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "//") {
			continue
		}
		p, err := ParseInput(line)
		if err != nil {
			return nil, fmt.Errorf("line %d: %w", i+1, err)
		}
		profiles = append(profiles, p)
	}
	if len(profiles) == 0 {
		return nil, errors.New("no VLESS profiles found in input")
	}
	return profiles, nil
}

// ParseVLESSLink parses a vless://UUID@HOST:PORT?PARAMS#NAME URI.
func ParseVLESSLink(raw string) (*Profile, error) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(strings.ToLower(trimmed), "vless://") {
		return nil, errors.New("URI must start with vless://")
	}
	// Preserve raw query string parsing via net/url while handling percent-encoded fragments and IPv6 hosts.
	u, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("malformed vless URI: %w", err)
	}
	if !strings.EqualFold(u.Scheme, "vless") {
		return nil, fmt.Errorf("unexpected scheme %q", u.Scheme)
	}
	if u.User == nil {
		return nil, errors.New("missing UUID userinfo in vless URI")
	}
	rawUUID := u.User.Username()
	if rawUUID == "" {
		rawUUID = u.User.String()
	}
	if decodedUUID, err := url.QueryUnescape(rawUUID); err == nil {
		rawUUID = decodedUUID
	}

	host := u.Hostname()
	portStr := u.Port()
	if host == "" {
		return nil, errors.New("missing server host in vless URI")
	}
	if portStr == "" {
		return nil, errors.New("missing server port in vless URI")
	}
	portNum, err := strconv.Atoi(portStr)
	if err != nil || portNum < 1 || portNum > 65535 {
		return nil, fmt.Errorf("invalid port %q", portStr)
	}

	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return nil, fmt.Errorf("invalid query parameters: %w", err)
	}

	name := u.Fragment
	if unescaped, err := url.PathUnescape(name); err == nil {
		name = unescaped
	}

	if allow := strings.ToLower(strings.TrimSpace(q.Get("allowInsecure"))); allow == "1" || allow == "true" {
		return nil, errors.New("allowInsecure is disallowed by VlessGram security policy and removed in Xray-core v26.11.9; use valid TLS or pcs/vcn pinning")
	}
	if allow := strings.ToLower(strings.TrimSpace(q.Get("insecure"))); allow == "1" || allow == "true" {
		return nil, errors.New("insecure=1 is disallowed by VlessGram security policy")
	}

	p := &Profile{
		Name:          strings.TrimSpace(name),
		Address:       host,
		Port:          uint16(portNum),
		UUID:          strings.TrimSpace(rawUUID),
		Encryption:    strings.TrimSpace(q.Get("encryption")),
		Flow:          strings.TrimSpace(q.Get("flow")),
		Network:       strings.TrimSpace(q.Get("type")),
		HeaderType:    strings.TrimSpace(q.Get("headerType")),
		Security:      strings.TrimSpace(q.Get("security")),
		SNI:           strings.TrimSpace(q.Get("sni")),
		Fingerprint:   strings.TrimSpace(q.Get("fp")),
		ECH:           strings.TrimSpace(q.Get("ech")),
		PinnedCert256: strings.TrimSpace(q.Get("pcs")),
		VerifyByName:  strings.TrimSpace(q.Get("vcn")),
		PublicKey:     strings.TrimSpace(q.Get("pbk")),
		ShortID:       strings.TrimSpace(q.Get("sid")),
		SpiderX:       q.Get("spx"),
		Mldsa65Verify: strings.TrimSpace(q.Get("pqv")),
		Host:          strings.TrimSpace(q.Get("host")),
		Path:          q.Get("path"),
		Mode:          strings.TrimSpace(q.Get("mode")),
	}
	if alpn := strings.TrimSpace(q.Get("alpn")); alpn != "" {
		for _, item := range strings.Split(alpn, ",") {
			item = strings.TrimSpace(item)
			if item != "" {
				p.ALPN = append(p.ALPN, item)
			}
		}
	}
	if extra := strings.TrimSpace(q.Get("extra")); extra != "" {
		p.Extra = json.RawMessage(extra)
	}
	if fm := strings.TrimSpace(q.Get("fm")); fm != "" {
		p.FinalMask = json.RawMessage(fm)
	}

	for key, vals := range q {
		if _, ok := knownQueryKeys[key]; !ok {
			if p.UnknownParams == nil {
				p.UnknownParams = make(map[string][]string)
			}
			cp := make([]string, len(vals))
			copy(cp, vals)
			p.UnknownParams[key] = cp
		}
	}

	if err := p.NormalizeAndValidate(); err != nil {
		return nil, err
	}
	return p, nil
}

// ParseJSONProfile parses either a normalized VlessProfile JSON or an outbound-only Xray JSON.
func ParseJSONProfile(raw string) (*Profile, error) {
	list, err := parseJSONMultiple(raw)
	if err != nil {
		return nil, err
	}
	if len(list) != 1 {
		return nil, fmt.Errorf("expected exactly 1 outbound profile, got %d", len(list))
	}
	return list[0], nil
}

func parseJSONMultiple(raw string) ([]*Profile, error) {
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &rawMap); err != nil {
		return nil, fmt.Errorf("invalid JSON config: %w", err)
	}

	// Security check: reject non-outbound Xray root keys that could open local listeners or alter global routing/DNS.
	for _, key := range forbiddenXrayRootKeys {
		if val, exists := rawMap[key]; exists {
			trimmedVal := strings.TrimSpace(string(val))
			if trimmedVal != "" && trimmedVal != "null" && trimmedVal != "[]" && trimmedVal != "{}" {
				return nil, fmt.Errorf("imported JSON must only define outbound VLESS settings; forbidden key %q is not allowed", key)
			}
		}
	}

	if outboundsRaw, hasOutbounds := rawMap["outbounds"]; hasOutbounds {
		var outbounds []conf.OutboundDetourConfig
		if err := json.Unmarshal(outboundsRaw, &outbounds); err != nil {
			return nil, fmt.Errorf("invalid Xray outbounds array: %w", err)
		}
		var result []*Profile
		for i := range outbounds {
			ob := &outbounds[i]
			if strings.ToLower(ob.Protocol) != "vless" {
				return nil, fmt.Errorf("outbounds[%d]: unsupported protocol %q (only vless outbound allowed)", i, ob.Protocol)
			}
			p, err := fromXrayOutbound(ob)
			if err != nil {
				return nil, fmt.Errorf("outbounds[%d]: %w", i, err)
			}
			result = append(result, p)
		}
		if len(result) == 0 {
			return nil, errors.New("outbounds array contains no VLESS outbound")
		}
		return result, nil
	}

	if protoRaw, hasProto := rawMap["protocol"]; hasProto {
		var protoName string
		_ = json.Unmarshal(protoRaw, &protoName)
		if !strings.EqualFold(protoName, "vless") {
			return nil, fmt.Errorf("unsupported outbound protocol %q (expected vless)", protoName)
		}
		var ob conf.OutboundDetourConfig
		if err := json.Unmarshal([]byte(raw), &ob); err != nil {
			return nil, fmt.Errorf("invalid Xray VLESS outbound JSON: %w", err)
		}
		p, err := fromXrayOutbound(&ob)
		if err != nil {
			return nil, err
		}
		return []*Profile{p}, nil
	}

	// Normalized Profile JSON
	dec := json.NewDecoder(bytes.NewBufferString(raw))
	dec.DisallowUnknownFields()
	var p Profile
	if err := dec.Decode(&p); err != nil {
		return nil, fmt.Errorf("invalid VLESS profile JSON: %w", err)
	}
	if err := p.NormalizeAndValidate(); err != nil {
		return nil, err
	}
	return []*Profile{&p}, nil
}

func fromXrayOutbound(ob *conf.OutboundDetourConfig) (*Profile, error) {
	if ob.ProxySettings != nil {
		return nil, errors.New("outbound proxySettings is unsupported")
	}
	if ob.Settings == nil {
		return nil, errors.New("missing VLESS settings")
	}
	var vlessCfg conf.VLessOutboundConfig
	if err := json.Unmarshal(*ob.Settings, &vlessCfg); err != nil {
		return nil, fmt.Errorf("invalid VLESS outbound settings: %w", err)
	}

	p := &Profile{
		Name: ob.Tag,
	}

	if vlessCfg.Address != nil {
		p.Address = vlessCfg.Address.String()
		p.Port = vlessCfg.Port
		p.UUID = vlessCfg.Id
		p.Flow = vlessCfg.Flow
		p.Encryption = vlessCfg.Encryption
	} else if len(vlessCfg.Vnext) == 1 {
		vn := vlessCfg.Vnext[0]
		if vn.Address != nil {
			p.Address = vn.Address.String()
		}
		p.Port = vn.Port
		if len(vn.Users) != 1 {
			return nil, errors.New("vnext.users must contain exactly 1 user")
		}
		var u struct {
			ID         string `json:"id"`
			Flow       string `json:"flow"`
			Encryption string `json:"encryption"`
		}
		if err := json.Unmarshal(vn.Users[0], &u); err != nil {
			return nil, fmt.Errorf("invalid vnext user: %w", err)
		}
		p.UUID = u.ID
		p.Flow = u.Flow
		p.Encryption = u.Encryption
	} else {
		return nil, errors.New("VLESS settings must specify address/port or a single vnext entry")
	}

	if ob.StreamSetting != nil {
		ss := ob.StreamSetting
		if ss.SocketSettings != nil && ss.SocketSettings.DialerProxy != "" {
			return nil, errors.New("dialerProxy chaining is disallowed in imported outbound JSON")
		}
		if ss.Network != nil {
			p.Network = string(*ss.Network)
		} else if ss.Method != nil {
			p.Network = string(*ss.Method)
		}
		p.Security = ss.Security
		if ss.TLSSettings != nil {
			t := ss.TLSSettings
			if t.AllowInsecure {
				return nil, errors.New("allowInsecure is disallowed by VlessGram security policy")
			}
			p.SNI = t.ServerName
			p.Fingerprint = t.Fingerprint
			if t.ALPN != nil {
				p.ALPN = append([]string(nil), (*t.ALPN)...)
			}
			p.ECH = t.ECHConfigList
			p.PinnedCert256 = t.PinnedPeerCertSha256
			p.VerifyByName = t.VerifyPeerCertByName
			for _, cert := range t.Certs {
				if cert != nil && len(cert.CertStr) > 0 {
					p.Certificates = append(p.Certificates, strings.Join(cert.CertStr, "\n"))
				}
			}
		}
		if ss.REALITYSettings != nil {
			r := ss.REALITYSettings
			p.SNI = r.ServerName
			p.Fingerprint = r.Fingerprint
			if r.Password != "" {
				p.PublicKey = r.Password
			} else {
				p.PublicKey = r.PublicKey
			}
			p.ShortID = r.ShortId
			p.SpiderX = r.SpiderX
			p.Mldsa65Verify = r.Mldsa65Verify
		}
		tcp := ss.RAWSettings
		if tcp == nil {
			tcp = ss.TCPSettings
		}
		if tcp != nil && len(tcp.HeaderConfig) > 0 {
			var hdr struct {
				Type    string `json:"type"`
				Request *struct {
					Path    []string `json:"path"`
					Headers *struct {
						Host []string `json:"Host"`
					} `json:"headers"`
				} `json:"request"`
			}
			if err := json.Unmarshal(tcp.HeaderConfig, &hdr); err == nil {
				p.HeaderType = hdr.Type
				if hdr.Request != nil {
					if len(hdr.Request.Path) > 0 {
						p.Path = strings.Join(hdr.Request.Path, ",")
					}
					if hdr.Request.Headers != nil && len(hdr.Request.Headers.Host) > 0 {
						p.Host = strings.Join(hdr.Request.Headers.Host, ",")
					}
				}
			}
		}
		xhttp := ss.XHTTPSettings
		if xhttp == nil {
			xhttp = ss.SplitHTTPSettings
		}
		if xhttp != nil {
			p.Host = xhttp.Host
			p.Path = xhttp.Path
			p.Mode = xhttp.Mode
			if len(xhttp.Extra) > 0 && string(xhttp.Extra) != "null" {
				p.Extra = xhttp.Extra
			}
		}
		if ss.FinalMask != nil {
			if rawFM, err := json.Marshal(ss.FinalMask); err == nil {
				p.FinalMask = rawFM
			}
		}
	}

	if err := p.NormalizeAndValidate(); err != nil {
		return nil, err
	}
	return p, nil
}

// NormalizeAndValidate normalizes defaults and validates all fields against Xray-core v26.11.9 builders.
func (p *Profile) NormalizeAndValidate() error {
	if p == nil {
		return errors.New("nil profile")
	}
	p.Address = strings.TrimSpace(p.Address)
	p.Address = strings.TrimPrefix(strings.TrimSuffix(p.Address, "]"), "[")
	if p.Address == "" {
		return errors.New("server address is required")
	}
	if p.Port == 0 {
		return errors.New("port must be between 1 and 65535")
	}

	p.UUID = strings.TrimSpace(p.UUID)
	if p.UUID == "" {
		return errors.New("UUID is required")
	}
	if !isStrictUUIDOrXrayAlias(p.UUID) {
		return fmt.Errorf("invalid UUID %q", p.UUID)
	}
	u, err := uuid.ParseString(p.UUID)
	if err != nil {
		return fmt.Errorf("invalid UUID: %w", err)
	}
	_ = u

	if p.Encryption == "" {
		p.Encryption = "none"
	}
	if p.AllowInsecure {
		return errors.New("allowInsecure is disallowed by VlessGram security policy")
	}

	netLower := strings.ToLower(strings.TrimSpace(p.Network))
	switch netLower {
	case "", "raw", "tcp":
		p.Network = "raw"
	case "xhttp", "splithttp":
		p.Network = "xhttp"
	default:
		return fmt.Errorf("unsupported VLESS transport %q (supported: raw/tcp, xhttp)", p.Network)
	}

	secLower := strings.ToLower(strings.TrimSpace(p.Security))
	switch secLower {
	case "tls":
		p.Security = "tls"
	case "reality":
		p.Security = "reality"
	case "", "none":
		return errors.New("security must be 'tls' or 'reality' (unencrypted VLESS transport is disallowed)")
	default:
		return fmt.Errorf("unsupported security %q (supported: tls, reality)", p.Security)
	}

	switch p.Flow {
	case "", "xtls-rprx-vision", "xtls-rprx-vision-udp443":
	default:
		return fmt.Errorf("unsupported flow %q", p.Flow)
	}
	if p.Flow != "" && p.Network != "raw" {
		return fmt.Errorf("flow %q is only supported with raw/tcp transport, not %q", p.Flow, p.Network)
	}

	if p.HeaderType != "" && p.HeaderType != "none" && p.HeaderType != "http" {
		return fmt.Errorf("unsupported headerType %q", p.HeaderType)
	}

	if p.Network == "xhttp" {
		switch p.Mode {
		case "", "auto", "packet-up", "stream-up", "stream-one":
		default:
			return fmt.Errorf("unsupported xhttp mode %q (supported: auto, packet-up, stream-up, stream-one)", p.Mode)
		}
		if len(p.Extra) > 0 && string(p.Extra) != "null" {
			var obj map[string]any
			if err := json.Unmarshal(p.Extra, &obj); err != nil {
				return fmt.Errorf("invalid xhttp extra JSON: %w", err)
			}
		}
	}

	if p.Fingerprint != "" {
		fpLower := strings.ToLower(p.Fingerprint)
		if fpLower == "unsafe" || fpLower == "hellogolang" {
			return fmt.Errorf("disallowed fingerprint %q", p.Fingerprint)
		}
		if tls.GetFingerprint(fpLower) == nil {
			return fmt.Errorf("unknown uTLS fingerprint %q", p.Fingerprint)
		}
		p.Fingerprint = fpLower
	}

	if p.Security == "reality" {
		if p.SNI == "" && net.ParseIP(p.Address) == nil {
			p.SNI = p.Address
		}
		if p.SNI == "" {
			return errors.New("REALITY requires 'sni' (serverName)")
		}
		if p.PublicKey == "" {
			return errors.New("REALITY requires 'pbk' (publicKey)")
		}
		rawPK, err := base64.RawURLEncoding.DecodeString(p.PublicKey)
		if err != nil || len(rawPK) != 32 {
			return errors.New("REALITY 'pbk' must be 32-byte base64url encoded")
		}
		if len(p.ShortID) > 16 || len(p.ShortID)%2 != 0 {
			return errors.New("REALITY 'sid' must be even-length hex up to 16 characters")
		}
		if p.ShortID != "" {
			if _, err := hex.DecodeString(p.ShortID); err != nil {
				return fmt.Errorf("invalid REALITY 'sid': %w", err)
			}
		}
		if p.SpiderX != "" && !strings.HasPrefix(p.SpiderX, "/") {
			return errors.New("REALITY 'spx' must start with '/'")
		}
		if p.Mldsa65Verify != "" {
			b, err := base64.RawURLEncoding.DecodeString(p.Mldsa65Verify)
			if err != nil || len(b) != 1952 {
				return errors.New("REALITY 'pqv' must be 1952-byte base64url encoded")
			}
		}
	} else if p.Security == "tls" {
		if p.SNI == "" && net.ParseIP(p.Address) == nil {
			p.SNI = p.Address
		}
	}

	p.Warnings = nil
	if len(p.UnknownParams) > 0 {
		keys := make([]string, 0, len(p.UnknownParams))
		for k := range p.UnknownParams {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		p.Warnings = append(p.Warnings, fmt.Sprintf("Preserved unrecognized URI parameters: %s", strings.Join(keys, ", ")))
	}

	// Validate end-to-end against real Xray-core OutboundDetourConfig.Build().
	if _, err := p.BuildXrayOutboundConfig("validate"); err != nil {
		return fmt.Errorf("Xray-core schema validation failed: %w", err)
	}
	return nil
}

func isStrictUUIDOrXrayAlias(s string) bool {
	if len(s) == 36 {
		if s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
			return false
		}
		clean := strings.ReplaceAll(s, "-", "")
		_, err := hex.DecodeString(clean)
		return err == nil
	}
	if len(s) == 32 {
		_, err := hex.DecodeString(s)
		return err == nil
	}
	return false
}

// BuildXrayOutboundConfig compiles the Profile into a real Xray-core OutboundHandlerConfig.
func (p *Profile) BuildXrayOutboundConfig(tag string) (*core.OutboundHandlerConfig, error) {
	detour := &conf.OutboundDetourConfig{
		Tag:      tag,
		Protocol: "vless",
	}

	vlessSettings := &conf.VLessOutboundConfig{
		Address:    &conf.Address{Address: xrayNet.ParseAddress(p.Address)},
		Port:       p.Port,
		Id:         p.UUID,
		Flow:       p.Flow,
		Encryption: p.Encryption,
	}
	rawSettings, err := json.Marshal(vlessSettings)
	if err != nil {
		return nil, err
	}
	rawMsg := json.RawMessage(rawSettings)
	detour.Settings = &rawMsg

	stream := &conf.StreamConfig{
		Security: p.Security,
	}
	proto := conf.TransportProtocol(p.Network)
	stream.Network = &proto

	switch p.Network {
	case "raw", "tcp":
		if p.HeaderType == "http" {
			headerMap := map[string]any{"type": "http"}
			req := map[string]any{}
			if p.Path != "" {
				req["path"] = strings.Split(p.Path, ",")
			}
			if p.Host != "" {
				req["headers"] = map[string]any{"Host": strings.Split(p.Host, ",")}
			}
			if len(req) > 0 {
				headerMap["request"] = req
			}
			hdrBytes, err := json.Marshal(headerMap)
			if err != nil {
				return nil, err
			}
			stream.RAWSettings = &conf.TCPConfig{
				HeaderConfig: json.RawMessage(hdrBytes),
			}
		}
	case "xhttp", "splithttp":
		xhttpCfg := &conf.SplitHTTPConfig{
			Host: p.Host,
			Path: p.Path,
			Mode: p.Mode,
		}
		if len(p.Extra) > 0 && string(p.Extra) != "null" {
			xhttpCfg.Extra = p.Extra
		}
		stream.XHTTPSettings = xhttpCfg
	}

	switch p.Security {
	case "tls":
		tlsCfg := &conf.TLSConfig{
			AllowInsecure:        false,
			ServerName:           p.SNI,
			Fingerprint:          p.Fingerprint,
			ECHConfigList:        p.ECH,
			PinnedPeerCertSha256: p.PinnedCert256,
			VerifyPeerCertByName: p.VerifyByName,
		}
		if len(p.ALPN) > 0 {
			alpn := conf.StringList(p.ALPN)
			tlsCfg.ALPN = &alpn
		}
		for _, pemCert := range p.Certificates {
			if strings.TrimSpace(pemCert) == "" {
				continue
			}
			tlsCfg.Certs = append(tlsCfg.Certs, &conf.TLSCertConfig{
				CertStr: strings.Split(strings.ReplaceAll(pemCert, "\r\n", "\n"), "\n"),
				Usage:   "verify",
			})
		}
		stream.TLSSettings = tlsCfg
	case "reality":
		stream.REALITYSettings = &conf.REALITYConfig{
			Fingerprint:   p.Fingerprint,
			ServerName:    p.SNI,
			Password:      p.PublicKey,
			PublicKey:     p.PublicKey,
			ShortId:       p.ShortID,
			Mldsa65Verify: p.Mldsa65Verify,
			SpiderX:       p.SpiderX,
		}
	}

	if len(p.FinalMask) > 0 && string(p.FinalMask) != "null" {
		var fm conf.FinalMask
		if err := json.Unmarshal(p.FinalMask, &fm); err != nil {
			return nil, fmt.Errorf("invalid finalmask JSON: %w", err)
		}
		stream.FinalMask = &fm
	}

	detour.StreamSetting = stream
	return detour.Build()
}

// BuildShareLink serializes the Profile back into a standard vless:// URI.
func (p *Profile) BuildShareLink() (string, error) {
	if err := p.NormalizeAndValidate(); err != nil {
		return "", err
	}
	hostPort := net.JoinHostPort(p.Address, strconv.Itoa(int(p.Port)))
	q := url.Values{}
	q.Set("type", p.Network)
	q.Set("security", p.Security)
	if p.Encryption != "" {
		q.Set("encryption", p.Encryption)
	}
	if p.Flow != "" {
		q.Set("flow", p.Flow)
	}
	if p.HeaderType != "" {
		q.Set("headerType", p.HeaderType)
	}
	if p.SNI != "" {
		q.Set("sni", p.SNI)
	}
	if p.Fingerprint != "" {
		q.Set("fp", p.Fingerprint)
	}
	if len(p.ALPN) > 0 {
		q.Set("alpn", strings.Join(p.ALPN, ","))
	}
	if p.ECH != "" {
		q.Set("ech", p.ECH)
	}
	if p.PinnedCert256 != "" {
		q.Set("pcs", p.PinnedCert256)
	}
	if p.VerifyByName != "" {
		q.Set("vcn", p.VerifyByName)
	}
	if p.PublicKey != "" {
		q.Set("pbk", p.PublicKey)
	}
	if p.ShortID != "" {
		q.Set("sid", p.ShortID)
	}
	if p.SpiderX != "" {
		q.Set("spx", p.SpiderX)
	}
	if p.Mldsa65Verify != "" {
		q.Set("pqv", p.Mldsa65Verify)
	}
	if p.Host != "" {
		q.Set("host", p.Host)
	}
	if p.Path != "" {
		q.Set("path", p.Path)
	}
	if p.Mode != "" {
		q.Set("mode", p.Mode)
	}
	if len(p.Extra) > 0 && string(p.Extra) != "null" {
		q.Set("extra", string(p.Extra))
	}
	if len(p.FinalMask) > 0 && string(p.FinalMask) != "null" {
		q.Set("fm", string(p.FinalMask))
	}
	for k, vals := range p.UnknownParams {
		for _, v := range vals {
			q.Add(k, v)
		}
	}
	u := url.URL{
		Scheme:   "vless",
		User:     url.User(p.UUID),
		Host:     hostPort,
		RawQuery: q.Encode(),
		Fragment: p.Name,
	}
	return u.String(), nil
}

// Redact returns a copy-safe diagnostic string with secrets masked.
func (p *Profile) Redact() string {
	if p == nil {
		return "<nil>"
	}
	uuidMask := MaskSecret(p.UUID)
	pbkMask := MaskSecret(p.PublicKey)
	sidMask := MaskSecret(p.ShortID)
	return fmt.Sprintf("vless(name=%q server=%s:%d net=%s sec=%s flow=%q uuid=%s sni=%q fp=%q pbk=%s sid=%s)",
		p.Name, p.Address, p.Port, p.Network, p.Security, p.Flow, uuidMask, p.SNI, p.Fingerprint, pbkMask, sidMask)
}

// MaskSecret masks sensitive strings while keeping short prefix/suffix hints for diagnostics.
func MaskSecret(val string) string {
	val = strings.TrimSpace(val)
	if val == "" {
		return ""
	}
	if len(val) <= 8 {
		return "***"
	}
	return val[:4] + "..." + val[len(val)-4:]
}

// RedactText masks vless:// links and UUID/key fields in arbitrary log strings.
func RedactText(text string) string {
	if text == "" {
		return ""
	}
	out := text
	for {
		idx := strings.Index(strings.ToLower(out), "vless://")
		if idx < 0 {
			break
		}
		rest := out[idx+8:]
		at := strings.IndexByte(rest, '@')
		end := strings.IndexAny(rest, " \t\r\n\"")
		if at > 0 && (end < 0 || at < end) {
			masked := MaskSecret(rest[:at])
			out = out[:idx+8] + masked + out[idx+8+at:]
			// prevent infinite loop by replacing scheme marker temporarily
			out = out[:idx] + "vless[redacted]://" + out[idx+8:]
		} else {
			out = out[:idx] + "vless[redacted]://" + out[idx+8:]
		}
	}
	return strings.ReplaceAll(out, "vless[redacted]://", "vless://")
}
