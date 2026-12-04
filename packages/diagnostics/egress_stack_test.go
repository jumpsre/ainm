//go:build stack

package diagnostics

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/mihomo"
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

type stackAllocation struct {
	mihomo.Allocation
	IP struct{ Address string }
}

func stackConfig(t *testing.T, ctx context.Context, f *stackfix.Fixture, u stackfix.User) (mihomo.Config, map[string]string, string) {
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
	device := map[string]string{
		"install_id": fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:]),
		"public_key": base64.RawURLEncoding.EncodeToString(pub),
		"name":       "diagnostics stack", "os": runtime.GOOS, "arch": runtime.GOARCH, "client_version": "stack",
	}
	clientCall(t, ctx, f, "/auth/login", "", map[string]any{
		"login": u.Username, "password": u.Password, "remember": false, "device": device,
	}, &login, http.StatusOK)
	clientCall(t, ctx, f, "/auth/password", login.Token, map[string]string{"current_password": u.Password, "new_password": "Dg-" + hex.EncodeToString(id[:])}, nil, 204)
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
		Allocations []stackAllocation
		Policy      mihomo.Config
		Control     struct {
			APIHosts  []string `json:"api_hosts"`
			ProbeHost string   `json:"probe_host"`
		} `json:"control_plane"`
	}
	if err = json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	c := payload.Policy
	addresses := make(map[string]string)
	for _, a := range payload.Allocations {
		c.Allocations = append(c.Allocations, a.Allocation)
		addresses[a.ID] = a.IP.Address
	}
	c.APIHosts = payload.Control.APIHosts
	c.ProbeHost = payload.Control.ProbeHost
	c.Selected = u.Allocation(t, "a").ID
	var probe struct {
		URL  string `json:"egress_url"`
		Host string `json:"probe_host"`
	}
	clientCall(t, ctx, f, "/probe/config", login.Token, nil, &probe, 200)
	if probe.Host != c.ProbeHost || probe.URL != f.ProbeURL {
		t.Fatal("probe does not match fixture and bundle")
	}
	return c, addresses, probe.URL
}

// Diagnostics exclusively uses u3. All selections share the session that
// changed its initial password. Stack self-test uses u1 and mihomo uses u2.
func TestStackEgress(t *testing.T) {
	f := stackfix.Load(t)
	u := f.User(t, "u3")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, addresses, probe := stackConfig(t, ctx, f, u)
	m, err := mihomo.StartBinary(ctx, mihomo.Options{Binary: f.Kernel.Path, SHA256: f.Kernel.SHA256}, c)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := m.Stop(); err != nil {
			t.Error(err)
		}
	}()
	clock := &testClock{time.Unix(1000, 0)}
	r := Request{Profile: profile(t, c), ProbeHost: c.ProbeHost, EgressURL: probe, Critical: []port.DiagKind{port.DiagEgress, port.DiagDNS}, AllowIPv6: c.IPv6, TTL: 2 * time.Minute}
	for _, role := range []string{"a", "b", "decoy"} {
		a := u.Allocation(t, role)
		if err := m.Select(ctx, a.ID); err != nil {
			t.Fatal(err)
		}
		r.ExpectedIP = addresses[a.ID]
		if r.ExpectedIP != a.ExpectedEgress {
			t.Fatalf("%s allocation differs from fixture", role)
		}
		s := Run(ctx, clock, m, r)
		i := s.Items[0]
		if i.Expected != r.ExpectedIP || i.Source != probe || s.ExpiresAt != clock.Now().Add(r.TTL) {
			t.Fatal(i, s.ExpiresAt)
		}
		if role == "decoy" {
			requireItem(t, i, port.DiagFail, port.ProblemEgressMismatch)
			if i.Observed != u.Allocation(t, "a").ExpectedEgress || i.Observed == i.Expected || s.Verdict != port.VerdictDanger {
				t.Fatalf("decoy: %+v", s)
			}
		} else {
			requireItem(t, i, port.DiagPass, "")
			if i.Observed != a.ExpectedEgress || s.Verdict != port.VerdictSafe {
				t.Fatalf("%s: %+v", role, s)
			}
		}
	}
	unreachable, err := url.Parse(probe)
	if err != nil {
		t.Fatal(err)
	}
	unreachable.Host = c.ProbeHost + ":1"
	r.EgressURL = unreachable.String()
	s := Run(ctx, clock, m, r)
	requireItem(t, s.Items[0], port.DiagUnknown, port.ProblemEgressUnknown)
	if s.Verdict != port.VerdictWarning {
		t.Fatal(s)
	}
}
