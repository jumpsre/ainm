package xui

import (
	"encoding/json"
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
	n, ok, err := project(inbound, now)
	if err != nil || !ok || n.Transport["ws_host"] != "web.example" || n.Transport["ws_path"] != "/path" || n.Transport["sni"] != "sni.example" || len(n.Clients) != 2 || n.Clients[0].State != "expired" || n.Clients[1].State != "disabled" {
		t.Fatal("incorrect websocket, TLS or credential projection")
	}
	for _, network := range []string{"xhttp", "mkcp", "httpupgrade"} {
		data, _ := json.Marshal(network)
		inbound.StreamSettings["network"] = data
		if _, ok, err = project(inbound, now); err != nil || ok {
			t.Fatalf("expected skipped %s", network)
		}
	}
	inbound.StreamSettings["network"] = json.RawMessage(`"tcp"`)
	inbound.StreamSettings["security"] = json.RawMessage(`"other"`)
	if _, ok, err = project(inbound, now); err != nil || ok {
		t.Fatal("unsupported security layer was accepted")
	}
	inbound.StreamSettings = nil
	delete(inbound.Settings, "clients")
	if _, _, err = project(inbound, now); err == nil {
		t.Fatal("incomplete per-client settings accepted")
	}
}
