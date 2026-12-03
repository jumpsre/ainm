package xui

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrVersion = errors.New("unsupported panel version")
var supportedVersion = regexp.MustCompile(`^v?3\.12\.[0-9]+$`)

type Snapshot struct {
	Version string
	Nodes   []Node
	Skipped int
}
type Node struct {
	InboundID             int
	Name, Protocol, State string
	Port                  int
	Transport             map[string]any
	Clients               []Client
}
type Client struct {
	Email, Secret, State, Note string
	Expires                    *time.Time
	Quota                      int64
	Enabled                    bool
}

func (p *Panel) Snapshot(ctx context.Context) (Snapshot, error) {
	var result Snapshot
	var status struct{ PanelVersion string }
	if err := p.get(ctx, "server/status", &status); err != nil {
		return result, err
	}
	if !supportedVersion.MatchString(status.PanelVersion) {
		return result, ErrVersion
	}
	result.Version = status.PanelVersion
	rows, err := p.Inbounds(ctx)
	if err != nil {
		return result, err
	}
	seen := map[int]bool{}
	now := time.Now()
	for _, r := range rows {
		if r.ID <= 0 || seen[r.ID] {
			return Snapshot{}, ErrResponse
		}
		seen[r.ID] = true
		n, supported, err := project(r, now)
		if err != nil {
			return Snapshot{}, err
		}
		if !supported {
			result.Skipped++
			continue
		}
		result.Nodes = append(result.Nodes, n)
	}
	return result, nil
}

type stream struct {
	Network, Security string
	WsSettings        struct {
		Path, Host string
		Headers    map[string]string
	}
	GrpcSettings struct {
		ServiceName, Authority string
		MultiMode              bool
	}
	TCPSettings struct{ Header struct{ Type string } }
	RawSettings struct{ Header struct{ Type string } }
	TLSSettings struct {
		ServerName string
		ALPN       []string
		Settings   struct {
			ServerName, Fingerprint string
			AllowInsecure           bool
		}
	}
	RealitySettings struct {
		ServerNames, ShortIds []string
		PrivateKey            string
		Settings              struct{ PublicKey, Fingerprint, ServerName string }
	}
}

func transport(s stream) (map[string]any, bool) {
	if s.Network == "" || s.Network == "raw" {
		s.Network = "tcp"
	}
	if s.Security == "" {
		s.Security = "none"
	}
	if !slices.Contains([]string{"tcp", "ws", "grpc"}, s.Network) || !slices.Contains([]string{"none", "tls", "reality"}, s.Security) {
		return nil, false
	}
	t := map[string]any{"network": s.Network, "security": s.Security}
	put := func(k, v string) {
		if v != "" {
			t[k] = v
		}
	}
	switch s.Network {
	case "tcp":
		for _, h := range []string{s.TCPSettings.Header.Type, s.RawSettings.Header.Type} {
			if h != "" && h != "none" {
				return nil, false
			}
		}
	case "ws":
		for key, value := range s.WsSettings.Headers {
			if !strings.EqualFold(key, "Host") && value != "" {
				return nil, false
			}
			if strings.EqualFold(key, "Host") {
				put("ws_host", value)
			}
		}
		put("ws_path", s.WsSettings.Path)
		put("ws_host", s.WsSettings.Host)
	case "grpc":
		if s.GrpcSettings.Authority != "" || s.GrpcSettings.MultiMode {
			return nil, false
		}
		put("grpc_service_name", s.GrpcSettings.ServiceName)
	}
	switch s.Security {
	case "tls":
		tls := s.TLSSettings
		put("sni", tls.ServerName)
		put("sni", tls.Settings.ServerName)
		put("fingerprint", tls.Settings.Fingerprint)
		if len(tls.ALPN) > 0 {
			t["alpn"] = tls.ALPN
		}
		if tls.Settings.AllowInsecure {
			t["allow_insecure"] = true
		}
	case "reality":
		rs := s.RealitySettings
		public := rs.Settings.PublicKey
		if public == "" {
			raw, err := base64.RawURLEncoding.DecodeString(rs.PrivateKey)
			if err != nil {
				return nil, false
			}
			key, err := ecdh.X25519().NewPrivateKey(raw)
			clear(raw)
			if err != nil {
				return nil, false
			}
			public = base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes())
		}
		put("reality_public_key", public)
		if len(rs.ShortIds) > 0 {
			put("reality_short_id", rs.ShortIds[0])
		}
		if len(rs.ServerNames) > 0 {
			put("sni", rs.ServerNames[0])
		}
		put("sni", rs.Settings.ServerName)
		put("fingerprint", rs.Settings.Fingerprint)
	}
	return t, true
}
func project(r Inbound, now time.Time) (Node, bool, error) {
	var n Node
	if !slices.Contains([]string{"vless", "vmess", "trojan", "shadowsocks"}, r.Protocol) {
		return n, false, nil
	}
	var s stream
	data, err := json.Marshal(r.StreamSettings)
	if err != nil || json.Unmarshal(data, &s) != nil {
		return n, false, ErrResponse
	}
	t, ok := transport(s)
	if !ok {
		return n, false, nil
	}
	var settings struct {
		Method, Password, Decryption string
		Clients                      *[]struct {
			Email, ID, Password, Flow, Security, Comment string
			Enable                                       *bool
			ExpiryTime, TotalGB                          int64
		}
	}
	data, err = json.Marshal(r.Settings)
	if err != nil || json.Unmarshal(data, &settings) != nil || r.Port < 1 || r.Port > 65535 {
		return n, false, ErrResponse
	}
	if r.Protocol == "vless" && settings.Decryption != "" && settings.Decryption != "none" {
		return n, false, nil
	}
	if r.Protocol == "shadowsocks" && settings.Password != "" && (settings.Clients == nil || len(*settings.Clients) == 0) {
		return n, false, nil
	}
	if settings.Clients == nil {
		return n, false, ErrResponse
	}
	n = Node{InboundID: r.ID, Name: r.Remark, Protocol: r.Protocol, Port: r.Port, Transport: t, State: "ok"}
	if n.Name == "" {
		n.Name = r.Tag
	}
	if !r.Enable {
		n.State = "disabled"
	}
	if r.Protocol == "shadowsocks" {
		t["cipher"] = settings.Method
	}
	stats := map[string]Traffic{}
	for _, v := range r.ClientStats {
		stats[v.Email] = v
	}
	seen := map[string]bool{}
	var flow, cipher string
	for i, c := range *settings.Clients {
		secret := c.ID
		if r.Protocol == "trojan" || r.Protocol == "shadowsocks" {
			secret = c.Password
		}
		if c.Email == "" || secret == "" || c.Enable == nil || seen[c.Email] {
			return n, false, ErrResponse
		}
		seen[c.Email] = true
		if r.Protocol == "shadowsocks" && strings.HasPrefix(settings.Method, "2022-") {
			if settings.Password == "" {
				return n, false, ErrResponse
			}
			secret = settings.Password + ":" + secret
		}
		if i > 0 && (flow != c.Flow || cipher != c.Security) {
			return n, false, nil
		}
		flow, cipher = c.Flow, c.Security
		v := Client{Email: c.Email, Note: c.Comment, Secret: secret, State: "ok", Enabled: *c.Enable, Quota: c.TotalGB}
		if c.ExpiryTime > 0 {
			expiry := time.UnixMilli(c.ExpiryTime).UTC()
			v.Expires = &expiry
		}
		usage, found := stats[c.Email]
		switch {
		case v.Expires != nil && !v.Expires.After(now):
			v.State = "expired"
		case c.TotalGB > 0 && (usage.Down >= c.TotalGB || usage.Up >= c.TotalGB-usage.Down):
			v.State = "depleted"
		case !v.Enabled || (found && !usage.Enable):
			v.State = "disabled"
		}
		n.Clients = append(n.Clients, v)
	}
	if flow != "" {
		t["flow"] = flow
	}
	if r.Protocol == "vmess" && cipher != "" {
		t["cipher"] = cipher
	}
	// The transport object is also returned verbatim by the admin API.
	limits := map[string]int{"ws_path": 512, "ws_host": 253, "sni": 253, "grpc_service_name": 128, "reality_public_key": 128, "reality_short_id": 32, "fingerprint": 32, "flow": 64, "cipher": 64}
	for key, limit := range limits {
		if v, ok := t[key].(string); ok && utf8.RuneCountInString(v) > limit {
			return n, false, nil
		}
	}
	if alpn, ok := t["alpn"].([]string); ok {
		for _, v := range alpn {
			if utf8.RuneCountInString(v) > 32 {
				return n, false, nil
			}
		}
	}
	return n, true, nil
}
