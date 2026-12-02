package inventory

import (
	"encoding/base64"
	"encoding/json"
	"testing"
)

func TestLinkFormats(t *testing.T) {
	const id = "cb548023-4496-4f50-a7d3-d605047c643d"
	tests := []struct {
		name, link, protocol, secret string
		params                       map[string]string
	}{
		{"VLESS REALITY", "vless://" + id + "@edge.test:443?security=reality&sni=sni.test&pbk=public&sid=ab12&fp=chrome&flow=xtls-rprx-vision#n", "vless", id, map[string]string{"security": "reality", "sni": "sni.test", "reality_public_key": "public", "reality_short_id": "ab12", "flow": "xtls-rprx-vision", "fingerprint": "chrome"}},
		{"VMess base64 JSON", "vmess://" + base64.StdEncoding.EncodeToString([]byte(`{"ps":"n","add":"edge.test","port":"443","id":"`+id+`","net":"ws","path":"/ws","host":"ws.test","tls":"tls","sni":"sni.test","scy":"auto"}`)), "vmess", id, map[string]string{"network": "ws", "ws_path": "/ws", "ws_host": "ws.test", "security": "tls", "cipher": "auto"}},
		{"Trojan escaped password", "trojan://pass%3A%40word@edge.test:443?type=grpc&serviceName=tunnel&sni=edge.test#n", "trojan", "pass:@word", map[string]string{"network": "grpc", "grpc_service_name": "tunnel"}},
		{"Shadowsocks SIP002", "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-256-gcm:pass:@word")) + "@edge.test:443/#n", "shadowsocks", "pass:@word", map[string]string{"cipher": "aes-256-gcm"}},
		{"Shadowsocks legacy", "ss://" + base64.StdEncoding.EncodeToString([]byte("aes-128-gcm:pass:@word@edge.test:443")) + "#n", "shadowsocks", "pass:@word", map[string]string{"cipher": "aes-128-gcm"}},
		{"Shadowsocks plain userinfo", "ss://2022-blake3-aes-128-gcm:pass%2Bword@edge.test:443#n", "shadowsocks", "pass+word", map[string]string{"cipher": "2022-blake3-aes-128-gcm"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, e := parseLink(tt.link)
			if e != nil || n.host != "edge.test" || n.port != 443 || n.name != "n" || n.protocol != tt.protocol || n.secret != tt.secret {
				t.Fatal("parsed endpoint or credential mismatch")
			}
			for k, want := range tt.params {
				var got string
				if json.Unmarshal(n.transport[k], &got) != nil || got != want {
					t.Errorf("incorrect transport field %s", k)
				}
			}
		})
	}
}
func TestInvalidConnectionParameters(t *testing.T) {
	for _, link := range []string{"vmess://bad", "vless://bad@edge.test:443", "ss://bad@edge.test:8388", "ss://a@host:0", "ftp://test", "trojan://p@host:65536", "trojan://p@host:443?security=none", "trojan://p@host:443?security=reality", "trojan://p@host:443?type=ws&path=relative", "trojan://p@host:443?type=udp"} {
		if _, e := parseLink(link); e != invalid {
			t.Fatal("accepted malformed link")
		}
	}
	for _, v := range []struct{ protocol, tr string }{{"http", `{"network":"ws"}`}, {"socks5", `{"security":"tls"}`}, {"vmess", `{"sni":null}`}, {"trojan", `{"password":"unlisted"}`}, {"shadowsocks", `{}`}, {"vless", `{"security":"reality","sni":"sni","reality_public_key":"pk","reality_short_id":"abc"}`}} {
		var tr object
		if json.Unmarshal([]byte(v.tr), &tr) != nil {
			t.Fatal("invalid fixture")
		}
		if validateTransport(v.protocol, tr) == nil {
			t.Error("unexpected transport accepted for", v.protocol)
		}
	}
}
func TestNormalizeAddresses(t *testing.T) {
	for input, want := range map[string]string{"2001:0db8:0000:0:0:0:0:0001": "2001:db8::1", "::ffff:192.0.2.1": "192.0.2.1", "192.000.002.001": "192.0.2.1"} {
		a, e := normalizeIP(input)
		if e != nil || a.String() != want {
			t.Errorf("normalize %s", input)
		}
	}
	for _, s := range []string{"fe80::1%eth0", "192.0.2.1/32", "999.0.0.1"} {
		if _, e := normalizeIP(s); e == nil {
			t.Errorf("accepted %s", s)
		}
	}
}
