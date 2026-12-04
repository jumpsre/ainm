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
var supportedVersion = regexp.MustCompile(`^v?3\.(4|12)\.[0-9]+$`)

type Snapshot struct {
	Version string
	Nodes   []Node
	Skipped []SkippedInbound
}
type SkippedInbound struct {
	InboundID int    `json:"inbound_id"`
	Remark    string `json:"remark"`
	Protocol  string `json:"protocol"`
	Reason    string `json:"reason"`
}

const (
	ProtocolShared = "protocol_not_per_client"
	Unsupported    = "transport_unsupported"
	Inconsistent   = "clients_inconsistent"
	Malformed      = "clients_malformed"
)

func validText(s string, max int) bool {
	return !strings.ContainsRune(s, 0) && utf8.RuneCountInString(s) <= max
}

func displayText(s string, max int) string {
	runes := []rune(strings.ReplaceAll(s, "\x00", "�"))
	return string(runes[:min(len(runes), max)])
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
	if status.PanelVersion == "" {
		return result, ErrResponse
	}
	if !supportedVersion.MatchString(status.PanelVersion) {
		return result, ErrVersion
	}
	result.Version = status.PanelVersion
	var rows []json.RawMessage
	if err := p.get(ctx, "inbounds/list", &rows); err != nil {
		return result, err
	}
	return projectList(result.Version, rows, time.Now())
}

func projectList(version string, rows []json.RawMessage, now time.Time) (Snapshot, error) {
	result := Snapshot{Version: version, Skipped: []SkippedInbound{}}
	seen := map[int]bool{}
	for _, raw := range rows {
		var identity struct {
			ID               int
			Remark, Protocol string
		}
		if json.Unmarshal(raw, &identity) != nil || identity.ID <= 0 || identity.Protocol == "" || seen[identity.ID] {
			return Snapshot{}, ErrResponse
		}
		seen[identity.ID] = true
		var r Inbound
		reason := Malformed
		if json.Unmarshal(raw, &r) == nil {
			n, why := project(r, now)
			if why == "" {
				result.Nodes = append(result.Nodes, n)
				continue
			}
			reason = why
		}
		result.Skipped = append(result.Skipped, SkippedInbound{identity.ID, displayText(identity.Remark, 256), displayText(identity.Protocol, 32), reason})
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
func project(r Inbound, now time.Time) (Node, string) {
	var n Node
	if !validText(r.Remark, 256) || !validText(r.Protocol, 32) {
		return n, Malformed
	}
	if !slices.Contains([]string{"vless", "vmess", "trojan", "shadowsocks"}, r.Protocol) {
		return n, ProtocolShared
	}
	var s stream
	data, err := json.Marshal(r.StreamSettings)
	if err != nil || json.Unmarshal(data, &s) != nil {
		return n, Malformed
	}
	if !validText(s.Network, 32) || !validText(s.Security, 32) {
		return n, Malformed
	}
	t, ok := transport(s)
	if !ok {
		return n, Unsupported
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
		return n, Malformed
	}
	if r.Protocol == "vless" && settings.Decryption != "" && settings.Decryption != "none" {
		return n, Unsupported
	}
	if r.Protocol == "shadowsocks" && settings.Password != "" && (settings.Clients == nil || len(*settings.Clients) == 0) {
		return n, ProtocolShared
	}
	if settings.Clients == nil {
		return n, Malformed
	}
	n = Node{InboundID: r.ID, Name: r.Remark, Protocol: r.Protocol, Port: r.Port, Transport: t, State: "ok"}
	if n.Name == "" {
		n.Name = r.Tag
	}
	if !validText(n.Name, 100) {
		return n, Malformed
	}
	if !r.Enable {
		n.State = "disabled"
	}
	if r.Protocol == "shadowsocks" {
		t["cipher"] = settings.Method
	}
	stats := map[string]Traffic{}
	for _, v := range r.ClientStats {
		if !validText(v.Email, 100) || v.Up < 0 || v.Down < 0 {
			return n, Malformed
		}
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
			return n, Malformed
		}
		seen[c.Email] = true
		if r.Protocol == "shadowsocks" && strings.HasPrefix(settings.Method, "2022-") {
			if settings.Password == "" {
				return n, Malformed
			}
			secret = settings.Password + ":" + secret
		}
		if !validText(c.Email, 100) || !validText(secret, 512) || !validText(c.Flow, 64) || !validText(c.Security, 64) || !validText(c.Comment, 1000) || c.TotalGB < 0 {
			return n, Malformed
		}
		if i > 0 && (flow != c.Flow || cipher != c.Security) {
			return n, Inconsistent
		}
		flow, cipher = c.Flow, c.Security
		v := Client{Email: c.Email, Note: c.Comment, Secret: secret, State: "ok", Enabled: *c.Enable, Quota: c.TotalGB}
		if c.ExpiryTime > 0 {
			expiry := time.UnixMilli(c.ExpiryTime).UTC()
			if expiry.Year() > 9999 {
				return n, Malformed
			}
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
		if v, ok := t[key].(string); ok && !validText(v, limit) {
			return n, Malformed
		}
	}
	if alpn, ok := t["alpn"].([]string); ok {
		for _, v := range alpn {
			if !validText(v, 32) {
				return n, Malformed
			}
		}
	}
	return n, ""
}
