package xui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestInboundProjection(t *testing.T) {
	now := time.Unix(500, 0)
	var inbound Inbound
	raw := `{"id":1,"protocol":"vless","enable":true,"port":443,"streamSettings":{"network":"ws","security":"tls","wsSettings":{"path":"/path","headers":{"Host":"web.example"}},"tlsSettings":{"serverName":"sni.example","alpn":["h2"]}},"settings":{"clients":[{"id":"first","email":"alice","enable":true,"expiryTime":499000},{"id":"second","email":"bob","enable":false}]},"clientStats":[]}`
	if err := json.Unmarshal([]byte(raw), &inbound); err != nil {
		t.Fatal(err)
	}
	n, reason := project(inbound, now)
	if reason != "" || n.Transport["ws_host"] != "web.example" || n.Transport["ws_path"] != "/path" || n.Transport["sni"] != "sni.example" || len(n.Clients) != 2 || n.Clients[0].State != "expired" || n.Clients[1].State != "disabled" {
		t.Fatal("incorrect websocket, TLS or credential projection")
	}
	for _, network := range []string{"xhttp", "mkcp", "httpupgrade"} {
		data, _ := json.Marshal(network)
		inbound.StreamSettings["network"] = data
		if _, reason = project(inbound, now); reason != Unsupported {
			t.Fatalf("expected skipped %s", network)
		}
	}
	inbound.StreamSettings["network"] = json.RawMessage(`"tcp"`)
	inbound.StreamSettings["security"] = json.RawMessage(`"other"`)
	if _, reason = project(inbound, now); reason != Unsupported {
		t.Fatal("unsupported security layer was accepted")
	}
	inbound.StreamSettings = nil
	delete(inbound.Settings, "clients")
	if _, reason = project(inbound, now); reason != Malformed {
		t.Fatal("incomplete per-client settings accepted")
	}
}

func TestMalformedClientIsolation(t *testing.T) {
	good := json.RawMessage(`{"id":2,"remark":"healthy","protocol":"trojan","port":443,"settings":{"clients":[{"email":"b","password":"second","enable":true}]}}`)
	for _, tc := range []struct{ name, field, value, reason string }{
		{"long email", "email", strings.Repeat("界", 101), Malformed},
		{"empty secret", "password", "", Malformed},
		{"long secret", "password", strings.Repeat("x", 513), Malformed},
		{"long note", "comment", strings.Repeat("x", 1001), Malformed},
		{"NUL", "email", "bad\x00email", Malformed},
		{"NUL flow", "flow", "a\x00", Malformed},
		{"mixed flow", "flow", "different", Inconsistent},
		{"mixed security", "security", "different", Inconsistent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := map[string]any{"email": "second", "password": "secret", "enable": true}
			client[tc.field] = tc.value
			bad, err := json.Marshal(map[string]any{"id": 1, "port": 80, "protocol": "trojan", "remark": "unreadable", "settings": map[string]any{"clients": []any{map[string]any{"email": "first", "password": "secret", "enable": true}, client}}})
			if err != nil {
				t.Fatal(err)
			}
			out, err := projectList("3.12.0", []json.RawMessage{bad, good}, time.Now())
			if err != nil || len(out.Nodes) != 1 || out.Nodes[0].InboundID != 2 || len(out.Nodes[0].Clients) != 1 || len(out.Skipped) != 1 || out.Skipped[0] != (SkippedInbound{1, "unreadable", "trojan", tc.reason}) {
				t.Fatal("incorrect isolation or diagnostic", err)
			}
		})
	}
}

func TestSupportedPanelVersions(t *testing.T) {
	for _, tc := range []struct {
		version   string
		supported bool
	}{
		{"v3.4.2", true}, {"3.4.0", true}, {"3.4.10", true}, {"3.12.0", true}, {"v3.12.19", true},
		{"3.3.0", false}, {"3.5.0", false}, {"3.11.0", false}, {"3.13.0", false}, {"3.40.2", false},
		{"3.4", false}, {"3.4.2-beta", false}, {"", false},
	} {
		if got := supportedVersion.MatchString(tc.version); got != tc.supported {
			t.Errorf("version %q: supported=%t, want %t", tc.version, got, tc.supported)
		}
	}
}
