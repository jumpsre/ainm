package inventory

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jumpsre/ainm/services/api/internal/httpx"
)

type object = map[string]json.RawMessage
type fields map[string]any

func body(r *request) (object, error) {
	p, ok := httpx.Decode[object](r.C)
	if !ok {
		return nil, invalid
	}
	return *p, nil
}
func textOK(s string, max int) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0) && utf8.RuneCountInString(s) <= max
}

var countryCode = regexp.MustCompile("^[A-Z]{2}$")
var hostLabel = regexp.MustCompile("^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$")

func validHost(s string) bool {
	if ip, e := netip.ParseAddr(s); e == nil {
		return ip.Zone() == ""
	}
	if len(s) == 0 || len(s) > 253 {
		return false
	}
	for _, part := range strings.Split(strings.TrimSuffix(s, "."), ".") {
		if !hostLabel.MatchString(part) {
			return false
		}
	}
	return true
}
func normalizeIP(s string) (netip.Addr, error) {
	// Interpret dotted octets with leading zeros as decimal.
	if !strings.Contains(s, ":") {
		parts := strings.Split(s, ".")
		if len(parts) == 4 {
			for i, p := range parts {
				if len(p) < 1 || len(p) > 3 {
					return netip.Addr{}, invalid
				}
				v, e := strconv.ParseUint(p, 10, 8)
				if e != nil {
					return netip.Addr{}, invalid
				}
				parts[i] = strconv.Itoa(int(v))
			}
			s = strings.Join(parts, ".")
		}
	}
	ip, e := netip.ParseAddr(s)
	if e != nil || ip.Zone() != "" {
		return netip.Addr{}, invalid
	}
	return ip.Unmap(), nil
}
func oneOf(s, allowed string) bool { return slices.Contains(strings.Fields(allowed), s) }

var lengths = map[string]int{"address": 64, "label": 100, "country": 2, "region": 100, "city": 100, "isp": 200, "ip_type": 16, "note": 1000, "name": 100, "group_name": 100, "protocol": 16, "server_address": 253, "status": 16, "username": 128, "secret": 512}

func (k resource) parse(raw object, create bool) (fields, error) {
	var allowed, required string
	switch k {
	case ips:
		allowed = "label country region city isp ip_type note asn node_id expires_at"
		if create {
			required = "address"
		}
	case nodes:
		allowed = "name group_name server_address server_port transport expires_at note"
		if create {
			required = "name protocol server_address server_port"
		} else {
			allowed += " status"
		}
	case credentials:
		allowed = "label username secret note"
		if create {
			required = "node_id secret"
		}
	}
	if !create {
		required = "version"
	}
	f := fields{}
	for _, key := range strings.Fields(required) {
		if raw[key] == nil {
			return nil, fmt.Errorf("Missing %s: %w", key, invalid)
		}
	}
	for key, b := range raw {
		if !oneOf(key, allowed+" "+required) {
			return nil, fmt.Errorf("Unknown field: %w", invalid)
		}
		value, err := k.parseField(key, b)
		if err != nil {
			return nil, fmt.Errorf("Invalid %s: %w", key, err)
		}
		f[key] = value
	}
	return f, nil
}

func (k resource) parseField(key string, b json.RawMessage) (any, error) {
	if string(b) == "null" {
		if !oneOf(key, "asn expires_at node_id username") || (k == credentials && key == "node_id") {
			return nil, invalid
		}
		return nil, nil
	}
	switch key {
	case "version", "asn", "server_port":
		var n int64
		if json.Unmarshal(b, &n) != nil || key == "asn" && (n < 0 || n > 4294967295) || key == "server_port" && (n < 1 || n > 65535) {
			return nil, invalid
		}
		return n, nil
	case "expires_at":
		var t time.Time
		if json.Unmarshal(b, &t) != nil {
			return nil, invalid
		}
		return t.UTC(), nil
	case "node_id":
		var id uuid.UUID
		if json.Unmarshal(b, &id) != nil {
			return nil, invalid
		}
		return id, nil
	case "transport":
		var tr object
		if json.Unmarshal(b, &tr) != nil || tr == nil {
			return nil, invalid
		}
		return tr, nil
	default:
		var s string
		if json.Unmarshal(b, &s) != nil || !textOK(s, lengths[key]) {
			return nil, invalid
		}
		switch key {
		case "address":
			return normalizeIP(s)
		case "country":
			s = strings.ToUpper(s)
			if s != "" && !countryCode.MatchString(s) {
				return nil, invalid
			}
		case "ip_type":
			if !oneOf(s, "residential datacenter mobile other") {
				return nil, invalid
			}
		case "protocol":
			if !oneOf(s, "vless vmess trojan shadowsocks socks5 http") {
				return nil, invalid
			}
		case "server_address":
			if !validHost(s) {
				return nil, invalid
			}
		case "name", "secret":
			if s == "" || key == "name" && strings.TrimSpace(s) == "" {
				return nil, invalid
			}
		case "status":
			if !oneOf(s, "enabled disabled") {
				return nil, invalid
			}
		}
		return s, nil
	}
}

var trLengths = map[string]int{"network": 8, "security": 8, "sni": 253, "ws_path": 512, "ws_host": 253, "grpc_service_name": 128, "flow": 64, "reality_public_key": 128, "reality_short_id": 32, "fingerprint": 32, "cipher": 64}
var shortID = regexp.MustCompile("^([0-9a-fA-F]{2}){0,8}$")

func validateTransport(protocol string, tr object) error {
	str := map[string]string{}
	for k, b := range tr {
		if string(b) == "null" {
			return invalid
		}
		switch k {
		case "alpn":
			var a []*string
			if json.Unmarshal(b, &a) != nil {
				return invalid
			}
			for _, s := range a {
				if s == nil || !textOK(*s, 32) {
					return invalid
				}
			}
		case "allow_insecure":
			var v bool
			if json.Unmarshal(b, &v) != nil {
				return invalid
			}
		default:
			n, ok := trLengths[k]
			var s string
			if !ok || json.Unmarshal(b, &s) != nil || !textOK(s, n) {
				return invalid
			}
			str[k] = s
		}
	}
	proxy := oneOf(protocol, "vless vmess trojan")
	network, security := str["network"], str["security"]
	if tr["network"] != nil && (!proxy || !oneOf(network, "tcp ws grpc")) {
		return invalid
	}
	if network == "" {
		network = "tcp"
	}
	if tr["security"] != nil && (!oneOf(security, "tls none reality") || oneOf(protocol, "shadowsocks socks5") || protocol == "trojan" && security == "none") {
		return invalid
	}
	if security == "" && protocol == "trojan" {
		security = "tls"
	}
	if security == "reality" && (!oneOf(protocol, "vless trojan") || network == "ws" || str["reality_public_key"] == "" || str["sni"] == "" || !shortID.MatchString(str["reality_short_id"])) {
		return invalid
	}
	if (tr["ws_path"] != nil || tr["ws_host"] != nil) && network != "ws" || str["ws_path"] != "" && !strings.HasPrefix(str["ws_path"], "/") {
		return invalid
	}
	if tr["grpc_service_name"] != nil && network != "grpc" || tr["flow"] != nil && (protocol != "vless" || network != "tcp" || !oneOf(security, "tls reality")) {
		return invalid
	}
	if (tr["reality_public_key"] != nil || tr["reality_short_id"] != nil) && security != "reality" {
		return invalid
	}
	if tr["sni"] != nil && !oneOf(security, "tls reality") || tr["fingerprint"] != nil && (!proxy || !oneOf(security, "tls reality")) || tr["allow_insecure"] != nil && security != "tls" || tr["alpn"] != nil && (!proxy || security != "tls") {
		return invalid
	}
	switch protocol {
	case "vmess":
		if tr["cipher"] != nil && !oneOf(str["cipher"], "auto aes-128-gcm chacha20-poly1305 none zero") {
			return invalid
		}
	case "shadowsocks":
		if !oneOf(str["cipher"], "aes-128-gcm aes-256-gcm chacha20-ietf-poly1305 2022-blake3-aes-128-gcm 2022-blake3-aes-256-gcm 2022-blake3-chacha20-poly1305") {
			return invalid
		}
	default:
		if tr["cipher"] != nil {
			return invalid
		}
	}
	return nil
}
