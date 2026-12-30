package client

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/mihomo"
)

// The account can expire after GET /config succeeds but before the server
// authorizes POST /config/ack. The caller must see that first terminal reply.
func TestFetchSessionEndsAtAck(t *testing.T) {
	now := time.Now()
	b := Bundle{Schema: 1, Version: 1, UserID: "user", DeviceID: "device", IssuedAt: now, LeaseExpiresAt: now.Add(time.Hour), Allocations: []Allocation{}}
	b.Account.Status, b.Account.DeviceLimit = "active", 1
	b.Sync.PollSeconds = 60
	b.ControlPlane.APIHosts = []string{"example.invalid"}
	b.ControlPlane.ProbeHost = "probe.invalid"
	b.Policy.Mode = "global"
	b.Policy.DNS.Nameservers = []string{"127.0.0.1"}
	b.Policy.Rules = []mihomo.Rule{}
	b.Policy.Reconnect.BackoffSeconds = []int{1}
	b.Policy.Diagnostics.TTLSeconds = 60
	b.Policy.Diagnostics.Critical = []port.DiagKind{port.DiagEgress}
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	check(t, err)
	payload, err := json.Marshal(b)
	check(t, err)
	raw, err := json.Marshal(envelope{KID: "key", Payload: b64.EncodeToString(payload), Signature: b64.EncodeToString(ed25519.Sign(key, payload))})
	check(t, err)
	for _, tc := range []struct {
		code   port.ErrorCode
		status int
		kind   port.BlockKind
	}{
		{port.ErrServiceExpired, 403, port.BlockExpired},
		{port.ErrAccountDisabled, 403, port.BlockDisabled},
		{port.ErrServiceUnavailable, 503, ""},
	} {
		t.Run(string(tc.code), func(t *testing.T) {
			store, err := OpenStore(t.TempDir())
			check(t, err)
			defer store.Close()
			clock := &manualClock{at: now}
			calls := 0
			transport := streamTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				switch {
				case calls == 1 && r.Method == "GET" && r.URL.Path == "/client/v1/config":
					return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(raw))}, nil
				case calls == 2 && r.Method == "POST" && r.URL.Path == "/client/v1/config/ack":
					defer r.Body.Close()
					var ack struct{ Status string }
					if json.NewDecoder(r.Body).Decode(&ack) != nil || ack.Status != "applied" {
						t.Errorf("unexpected ack: %+v", ack)
					}
					return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"` + string(tc.code) + `"}}`))}, nil
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					return nil, errors.New("unexpected request")
				}
			})
			c := &Client{
				store: store, opts: port.Options{Clock: clock}, Clock: &trustedClock{Clock: clock},
				http: &http.Client{Transport: transport}, changes: make(chan struct{}, 1),
				server:  port.ServerState{BaseURL: "https://example.invalid", Trusted: []port.ServerKey{{KID: "key", PublicKey: b64.EncodeToString(pub)}}},
				session: port.SessionState{Status: port.SessionSignedIn, DeviceID: b.DeviceID, User: &port.User{ID: b.UserID}},
				tokens:  tokenPair{Access: "access", Refresh: "refresh", Expires: now.Add(time.Hour)},
			}
			err = c.Fetch(t.Context(), false, nil)
			if calls != 2 {
				t.Fatalf("got %d requests, fetch error %v", calls, err)
			}
			s := c.State()
			if tc.kind == "" {
				if err != nil || s.Session.Status != port.SessionSignedIn || s.Bundle == nil {
					t.Fatalf("advisory ack failure invalidated config: %v", err)
				}
				return
			}
			if !errors.Is(err, tc.code) {
				t.Fatalf("fetch returned %v, want %s", err, tc.code)
			}
			if s.Session.Status != port.SessionBlocked || s.Session.Blocked == nil || s.Session.Blocked.Kind != tc.kind || s.Session.Blocked.Reason != nil || s.Bundle != nil || c.tokens.Refresh != "" {
				t.Fatal("terminal ack did not clear the session and block the account")
			}
		})
	}
}
