package backend_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jumpsre/ainm/packages/mihomo"
	"github.com/jumpsre/ainm/services/api/xui"
)

type protocolCase struct {
	protocol, variant string
}

func TestProtocolMatrix(t *testing.T) { panelMatrix(t, testProtocolMatrix) }

func testProtocolMatrix(t *testing.T, release panelRelease) {
	cases := []protocolCase{
		{"vless", "TCP"}, {"vless", "WS"}, {"vless", "REALITY+Vision"},
		{"vmess", "TCP"}, {"vmess", "WS"}, {"trojan", "TLS"},
		{"shadowsocks", "aes-128-gcm"}, {"shadowsocks", "2022-blake3-aes-128-gcm"},
	}
	passed := make(map[protocolCase]bool)
	t.Cleanup(func() {
		var matrix strings.Builder
		matrix.WriteString("协议 | 组合 | 结果\n")
		protocolPassed := make(map[string]bool)
		for _, c := range cases {
			status := "不通过"
			if passed[c] {
				status = "通过"
				protocolPassed[c.protocol] = true
			}
			fmt.Fprintf(&matrix, "%s | %s | %s\n", c.protocol, c.variant, status)
		}
		t.Log("\n" + matrix.String())
		for _, protocol := range []string{"vless", "vmess", "trojan", "shadowsocks"} {
			if !protocolPassed[protocol] {
				t.Errorf("%s 没有通过真实回显的组合", protocol)
			}
		}
	})

	binary := buildEchoOrigin(t, release)
	for _, c := range cases {
		t.Run(c.protocol+"/"+c.variant, func(t *testing.T) {
			f := startPanel(t, restartDisabled, binary, release)
			proxy := c.createInbound(t, f)
			address := startTunnel(t, proxy)
			data := make([]byte, 32*1024)
			_, err := rand.Read(data)
			check(t, err)
			// The panel may acknowledge an inbound before Xray begins accepting.
			deadline := time.Now().Add(45 * time.Second)
			for {
				conn, err := net.DialTimeout("tcp4", address, time.Second)
				if err == nil {
					err = exchange(conn, data)
					conn.Close()
				}
				if err == nil {
					passed[c] = true
					t.Logf("经 Mihomo %s 与 Xray 回显的 %d 字节随机数据逐字节一致", mihomo.Version, len(data))
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("经 Mihomo 的回显失败: %v", err)
				}
				time.Sleep(250 * time.Millisecond)
			}
		})
	}
}

func (c protocolCase) createInbound(t *testing.T, f *fixture) map[string]any {
	t.Helper()
	host, portText, err := net.SplitHostPort(f.ports[0])
	check(t, err)
	port, err := strconv.Atoi(portText)
	check(t, err)
	account := allocation("matrix")
	client := map[string]any{"enable": true, "email": account.Email, "subId": account.SubID}
	proxy := map[string]any{"name": "matrix-out", "type": c.protocol, "server": host, "port": port}
	settings := map[string]any{"clients": []any{client}}
	stream := map[string]any{"network": "tcp", "security": "none"}
	switch c.protocol {
	case "vless", "vmess":
		client["id"] = account.UUID
		proxy["uuid"] = account.UUID
		if c.protocol == "vless" {
			settings["decryption"] = "none"
		} else {
			proxy["cipher"] = "auto"
			proxy["alterId"] = 0
			client["security"] = "auto"
		}
		switch c.variant {
		case "WS":
			path := "/" + nonce(8)
			stream["network"] = "ws"
			stream["wsSettings"] = map[string]string{"path": path}
			proxy["network"] = "ws"
			proxy["ws-opts"] = map[string]string{"path": path}
		case "REALITY+Vision":
			configureReality(t, f, stream, client, proxy)
		}
	case "trojan":
		client["password"] = nonce(24)
		proxy["password"] = client["password"]
		proxy["sni"] = matrixServerName
		proxy["fingerprint"] = installCertificate(t, f)
		stream["security"] = "tls"
		stream["tlsSettings"] = map[string]any{"certificates": []map[string]string{
			{"certificateFile": "/tmp/matrix.crt", "keyFile": "/tmp/matrix.key"},
		}}
	case "shadowsocks":
		client["method"] = c.variant
		settings["method"] = c.variant
		settings["network"] = "tcp"
		serverKey, userKey := ssKey(t), ssKey(t)
		settings["password"] = serverKey
		client["password"] = userKey
		proxy["type"] = "ss"
		proxy["cipher"] = c.variant
		proxy["password"] = userKey
		if strings.HasPrefix(c.variant, "2022-") {
			proxy["password"] = serverKey + ":" + userKey
		}
	}
	f.setupRequest(t, "inbounds/add", map[string]any{
		"enable": true, "remark": "matrix", "port": 21001, "protocol": c.protocol,
		"settings": settings, "streamSettings": stream, "sniffing": map[string]bool{"enabled": false},
	})
	reader, err := xui.New(f.base, f.syncToken(t))
	check(t, err)
	snapshot, err := reader.Snapshot(t.Context())
	check(t, err)
	if len(snapshot.Nodes) != 1 || snapshot.Nodes[0].Port != 21001 || snapshot.Nodes[0].Protocol != c.protocol || snapshot.Nodes[0].State != "ok" || len(snapshot.Nodes[0].Clients) != 1 {
		t.Fatal("unexpected synchronized inbound")
	}
	cred := snapshot.Nodes[0].Clients[0]
	if cred.Email != account.Email || cred.State != "ok" {
		t.Fatal("incorrect synchronized client")
	}
	key := "password"
	if c.protocol == "vless" || c.protocol == "vmess" {
		key = "uuid"
	}
	if proxy[key] != cred.Secret {
		t.Fatal("synchronized client secret differs from operator setup")
	}
	proxy[key] = cred.Secret
	return proxy
}

func ssKey(t *testing.T) string {
	t.Helper()
	var raw [16]byte
	_, err := rand.Read(raw[:])
	check(t, err)
	return base64.StdEncoding.EncodeToString(raw[:])
}

func startTunnel(t *testing.T, proxy map[string]any) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	// Bootstrap a direct-mode controller. The payload below installs the real
	// matrix outbound (including its fixture-specific certificate pin) and tunnel.
	m, err := mihomo.Start(ctx, "", mihomo.Config{
		Mode:      "direct",
		DNS:       mihomo.DNS{EnhancedMode: "redir-host", Nameservers: []string{"127.0.0.1"}},
		ProbeHost: "probe.test", Selected: "matrix-out", Allocations: []mihomo.Allocation{{ID: "matrix-out", Node: mihomo.Node{Protocol: "http", Server: "127.0.0.1", Port: 18080}}},
	})
	check(t, err)
	t.Cleanup(func() { check(t, m.Stop()) })
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	check(t, err)
	address := l.Addr().String()
	check(t, l.Close())
	config, err := json.Marshal(map[string]any{
		"mode": "rule", "external-controller-unix": m.Socket(), "proxies": []any{proxy},
		"tunnels": []string{"tcp," + address + ",127.0.0.1:18080,matrix-out"},
		"rules":   []string{"MATCH,REJECT"},
	})
	check(t, err)
	body, err := json.Marshal(map[string]string{"payload": string(config)})
	check(t, err)
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", m.Socket())
	}}
	defer transport.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, "PUT", "http://localhost/configs?force=true", bytes.NewReader(body))
	check(t, err)
	req.Header.Set("Content-Type", "application/json")
	res, err := (&http.Client{Transport: transport}).Do(req)
	check(t, err)
	defer res.Body.Close()
	if res.StatusCode != http.StatusNoContent {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		t.Fatalf("Mihomo 加载配置: %s %s", res.Status, msg)
	}
	return address
}
