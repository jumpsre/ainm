//go:build stack

package mihomo

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/jumpsre/ainm/tests/e2e/client/stackfix"
)

func clientCall(t *testing.T, ctx context.Context, f *stackfix.Fixture, path, token string, in, out any, status int) {
	t.Helper()
	method := "GET"
	var body io.Reader
	if in != nil {
		method = "POST"
		raw, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, f.APIURL+"/client/v1"+path, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != status {
		t.Fatalf("%s returned %d", path, res.StatusCode)
	}
	if out != nil {
		if err = json.NewDecoder(res.Body).Decode(out); err != nil {
			t.Fatal(err)
		}
	}
}

func signedConfig(t *testing.T, ctx context.Context, f *stackfix.Fixture, u stackfix.User) Config {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	id[6] = id[6]&15 | 64
	id[8] = id[8]&63 | 128
	var login struct {
		Token string `json:"access_token"`
	}
	clientCall(t, ctx, f, "/auth/login", "", map[string]any{"login": u.Username, "password": u.Password, "remember": false, "device": map[string]string{"install_id": fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:]), "public_key": base64.RawURLEncoding.EncodeToString(pub), "name": "mihomo stack", "os": "linux", "arch": runtime.GOARCH, "client_version": "stack"}}, &login, 200)
	clientCall(t, ctx, f, "/auth/password", login.Token, map[string]string{"current_password": u.Password, "new_password": "Mh-" + hex.EncodeToString(id[:])}, nil, 204)
	var bundle struct{ Payload, Signature, KID string }
	clientCall(t, ctx, f, "/config", login.Token, nil, &bundle, 200)
	raw, err := base64.RawURLEncoding.DecodeString(bundle.Payload)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := base64.RawURLEncoding.DecodeString(bundle.Signature)
	if err != nil {
		t.Fatal(err)
	}
	verified := false
	for _, key := range f.SigningKeys {
		pk, err := base64.RawURLEncoding.DecodeString(key.PublicKey)
		if err == nil && len(pk) == ed25519.PublicKeySize && key.KID == bundle.KID && ed25519.Verify(pk, raw, sig) {
			verified = true
		}
	}
	if !verified {
		t.Fatal("invalid bundle signature")
	}
	var payload struct {
		Allocations []Allocation
		Policy      Config
		Control     struct {
			APIHosts  []string `json:"api_hosts"`
			ProbeHost string   `json:"probe_host"`
		} `json:"control_plane"`
	}
	if err = json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	c := payload.Policy
	c.Allocations = payload.Allocations
	c.APIHosts = payload.Control.APIHosts
	c.ProbeHost = payload.Control.ProbeHost
	c.Selected = u.Allocation(t, "a").ID
	return c
}

// This package exclusively uses u2, changes its initial password once, and
// exercises both real egress allocations in the same session.
func TestStackControl(t *testing.T) {
	f := stackfix.Load(t)
	u := f.User(t, "u2")
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	c := signedConfig(t, ctx, f, u)
	m, err := StartBinary(ctx, Options{Binary: f.Kernel.Path, SHA256: f.Kernel.SHA256}, c)
	if err != nil {
		t.Fatal(err)
	}
	defer stopManager(t, m)
	proxy, err := url.Parse("http://" + m.MixedAddress())
	if err != nil {
		t.Fatal(err)
	}
	tr := &http.Transport{Proxy: http.ProxyURL(proxy)}
	defer tr.CloseIdleConnections()
	client := http.Client{Transport: tr, Timeout: 8 * time.Second}
	stop := errors.New("received")
	logs := make(chan error, 1)
	go func() {
		logs <- m.StreamLogs(ctx, func(l Log) error {
			if l.Time != "" && l.Level != "" && l.Message != "" {
				return stop
			}
			return nil
		})
	}()
	for _, role := range []string{"a", "b"} {
		a := u.Allocation(t, role)
		if err := m.Select(ctx, a.ID); err != nil {
			t.Fatal(err)
		}
		tr.CloseIdleConnections()
		req, err := http.NewRequestWithContext(ctx, "GET", f.ProbeURL, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var egress struct{ IP string }
		err = json.NewDecoder(res.Body).Decode(&egress)
		_, drainErr := io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if err != nil || drainErr != nil || res.StatusCode != 200 || egress.IP != a.ExpectedEgress {
			t.Fatalf("%s egress %s status %d: %v", role, egress.IP, res.StatusCode, errors.Join(err, drainErr))
		}
	}
	var id string
	err = m.StreamConnections(ctx, func(s Connections) error {
		for _, conn := range s.Connections {
			if conn.Metadata.Host == f.ProbeHost && conn.Metadata.DestinationPort != "" && slices.Contains(conn.Chains, u.Allocation(t, "b").ID) && conn.Rule != "" && conn.RulePayload == f.ProbeHost {
				id = conn.ID
				return stop
			}
		}
		return nil
	})
	if !errors.Is(err, stop) || id == "" {
		t.Fatal("missing routed probe connection", err)
	}
	if err = m.CloseConnection(ctx, id); err != nil {
		t.Fatal(err)
	}
	for {
		list, err := m.Connections(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(list, func(c Connection) bool { return c.ID == id }) {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	if err = m.StreamTraffic(ctx, func(v Traffic) error {
		if v.Up < 0 || v.Down < 0 {
			return errors.New("negative traffic")
		}
		return stop
	}); !errors.Is(err, stop) {
		t.Fatal(err)
	}
	if delay, err := m.Delay(ctx, c.Selected, f.ProbeURL, 5*time.Second); err != nil || delay < 0 {
		t.Fatal("delay", err)
	}
	if err := next(t, logs); !errors.Is(err, stop) {
		t.Fatal("log stream", err)
	}
	ips, err := m.QueryDNS(ctx, f.ProbeHost, "A")
	if err != nil || len(ips) == 0 {
		t.Fatal("A query", err)
	}
	for _, ip := range ips {
		if !netip.MustParsePrefix("198.18.0.0/15").Contains(ip) {
			t.Fatal("expected fake IP", ip)
		}
	}
	ips, err = m.QueryDNS(ctx, f.ProbeHost, "AAAA")
	if err != nil || len(ips) != 0 {
		t.Fatal("IPv6 disabled", ips, err)
	}
}
