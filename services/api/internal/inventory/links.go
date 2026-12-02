package inventory

import (
	"encoding/base64"
	"encoding/json"
	"net"
	"net/url"
	"strconv"
	"strings"
)

type importedNode struct {
	name, protocol, host, secret string
	port                         int
	transport                    object
}

func encode(v any) json.RawMessage {
	b, e := json.Marshal(v)
	if e != nil {
		panic(e)
	}
	return b
}
func decode64(s string) (string, error) {
	for _, codec := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, e := codec.DecodeString(s); e == nil {
			return string(b), nil
		}
	}
	return "", invalid
}
func (n *importedNode) set(key, value string) {
	if value != "" {
		n.transport[key] = encode(value)
	}
}
func parseLink(link string) (importedNode, error) {
	n := importedNode{transport: object{}}
	scheme, rest, ok := strings.Cut(link, "://")
	if !ok || !textOK(link, 4096) {
		return n, invalid
	}
	n.protocol = scheme
	var err error
	switch scheme {
	case "vmess":
		err = n.vmess(rest)
	case "ss":
		n.protocol = "shadowsocks"
		err = n.shadowsocks(rest)
	case "vless", "trojan":
		err = n.uri(link)
	default:
		return n, invalid
	}
	if err != nil {
		return n, invalid
	}
	if n.name == "" {
		n.name = n.host
	}
	if !textOK(n.name, 100) || strings.TrimSpace(n.name) == "" || !validHost(n.host) || n.port < 1 || n.port > 65535 || n.secret == "" || !textOK(n.secret, 512) {
		return n, invalid
	}
	if e := validateCredential(n.protocol, fields{"secret": n.secret}); e != nil {
		return n, e
	}
	return n, validateTransport(n.protocol, n.transport)
}
func (n *importedNode) uri(link string) error {
	u, e := url.Parse(link)
	if e != nil || u.User == nil || u.Path != "" && u.Path != "/" {
		return invalid
	}
	if _, ok := u.User.Password(); ok {
		return invalid
	}
	n.secret = u.User.Username()
	n.name = u.Fragment
	n.host = u.Hostname()
	n.port, e = strconv.Atoi(u.Port())
	if e != nil {
		return invalid
	}
	q, e := url.ParseQuery(u.RawQuery)
	if e != nil {
		return invalid
	}
	if v := q.Get("encryption"); v != "" && v != "none" {
		return invalid
	}
	for param, key := range map[string]string{"type": "network", "security": "security", "sni": "sni", "host": "ws_host", "path": "ws_path", "serviceName": "grpc_service_name", "pbk": "reality_public_key", "sid": "reality_short_id", "fp": "fingerprint", "flow": "flow"} {
		n.set(key, q.Get(param))
	}
	if v := q.Get("alpn"); v != "" {
		n.transport["alpn"] = encode(strings.Split(v, ","))
	}
	if v := q.Get("allowInsecure"); v != "" {
		b, e := strconv.ParseBool(v)
		if e != nil {
			return invalid
		}
		n.transport["allow_insecure"] = encode(b)
	}
	return nil
}
func (n *importedNode) vmess(rest string) error {
	data, e := decode64(rest)
	if e != nil {
		return e
	}
	var v struct {
		Ps, Add, ID, Net, TLS, SNI, Host, Path, Scy, ALPN, FP string
		Port                                                  json.RawMessage
	}
	if json.Unmarshal([]byte(data), &v) != nil {
		return invalid
	}
	n.name = v.Ps
	n.host = v.Add
	n.secret = v.ID
	var port string
	if json.Unmarshal(v.Port, &port) == nil {
		n.port, e = strconv.Atoi(port)
	} else {
		e = json.Unmarshal(v.Port, &n.port)
	}
	if e != nil {
		return invalid
	}
	n.set("network", v.Net)
	n.set("security", v.TLS)
	n.set("sni", v.SNI)
	n.set("cipher", v.Scy)
	n.set("fingerprint", v.FP)
	switch v.Net {
	case "ws":
		n.set("ws_host", v.Host)
		n.set("ws_path", v.Path)
	case "grpc":
		n.set("grpc_service_name", v.Path)
	}
	if v.ALPN != "" {
		n.transport["alpn"] = encode(strings.Split(v.ALPN, ","))
	}
	return nil
}
func (n *importedNode) shadowsocks(rest string) error {
	addr, fragment, _ := strings.Cut(rest, "#")
	var err error
	n.name, err = url.PathUnescape(fragment)
	if err != nil {
		return invalid
	}
	addr, query, _ := strings.Cut(addr, "?")
	if query != "" {
		params, e := url.ParseQuery(query)
		if e != nil || params.Has("plugin") {
			return invalid
		}
	}
	var auth, endpoint string
	if strings.Contains(addr, "@") {
		u, e := url.Parse("ss://" + addr)
		if e != nil || u.User == nil || u.Path != "" && u.Path != "/" {
			return invalid
		}
		endpoint = u.Host
		if pass, ok := u.User.Password(); ok {
			auth = u.User.Username() + ":" + pass
		} else {
			auth, e = decode64(u.User.Username())
			if e != nil {
				return invalid
			}
		}
	} else {
		decoded, e := decode64(addr)
		if e != nil {
			return invalid
		}
		i := strings.LastIndexByte(decoded, '@')
		if i < 0 {
			return invalid
		}
		auth, endpoint = decoded[:i], decoded[i+1:]
	}
	method, password, ok := strings.Cut(auth, ":")
	if !ok {
		return invalid
	}
	n.secret = password
	n.set("cipher", method)
	host, port, e := net.SplitHostPort(endpoint)
	if e != nil {
		return invalid
	}
	n.host = host
	n.port, e = strconv.Atoi(port)
	return e
}
