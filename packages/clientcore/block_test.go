package clientcore

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

func TestBlockedStreamAfterForbidden(t *testing.T) {
	for _, tc := range []struct {
		name        string
		code        port.ErrorCode
		kind        port.BlockKind
		action      string
		forbiddenAt string
	}{
		{"disabled", port.ErrAccountDisabled, port.BlockDisabled, "deliver", "refresh"},
		{"probe forbidden", port.ErrAccountDisabled, port.BlockDisabled, "deliver", "probe"},
		{"expired", port.ErrServiceExpired, port.BlockExpired, "deliver", "config"},
		{"disabled late", port.ErrAccountDisabled, port.BlockDisabled, "timeout", "config"},
		{"expired late", port.ErrServiceExpired, port.BlockExpired, "timeout", "config"},
		{"logout", port.ErrAccountDisabled, port.BlockDisabled, "logout", "config"},
		{"login", port.ErrAccountDisabled, port.BlockDisabled, "login", "config"},
		{"close", port.ErrAccountDisabled, port.BlockDisabled, "close", "config"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock := newClock()
			expiry := clock.Now().Add(-time.Hour).UTC()
			loginExpiry := clock.Now().Add(24 * time.Hour).UTC()
			deliver := make(chan struct{})
			streamClosed := make(chan struct{})
			ready := make(chan struct{})
			external := tc.forbiddenAt == "refresh"
			var logins, fetches, streams atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/client/v1/auth/login":
					logins.Add(1)
					json.NewEncoder(w).Encode(map[string]any{"access_token": "access", "refresh_token": "refresh", "access_expires_at": clock.Now().Add(time.Hour), "device_id": "device", "user": map[string]string{"id": "user"}})
				case "/client/v1/me":
					// A second login requires a password change and has no sync worker.
					fmt.Fprintf(w, `{"id":"user","username":"user","device_limit":1,"device_count":1,"expires_at":%q,"device":{"id":"device","name":"test"},"must_change_password":%t}`, loginExpiry.Format(time.RFC3339Nano), logins.Load() > 1)
				case "/client/v1/probe/config":
					if tc.forbiddenAt == "probe" {
						if streams.Load() != 1 {
							t.Error("probe requested before subscribing to live closing events")
						}
						w.WriteHeader(http.StatusForbidden)
						fmt.Fprintf(w, `{"error":{"code":%q}}`, tc.code)
						return
					}
					fmt.Fprint(w, `{"egress_url":"https://probe.invalid","probe_host":"probe.invalid"}`)
				case "/client/v1/events":
					if streams.Add(1) != 1 {
						t.Error("reopened the blocked stream")
						return
					}
					defer close(streamClosed)
					w.Header().Set("Content-Type", "text/event-stream")
					w.(http.Flusher).Flush()
					select {
					case <-deliver:
						fmt.Fprint(w, "event: config.changed\ndata: {}\n\n")
						if tc.kind == port.BlockExpired {
							fmt.Fprintf(w, "event: account.expired\ndata: {\"expired_at\":%q}\n\n", expiry.Format(time.RFC3339Nano))
						} else {
							fmt.Fprint(w, "event: account.disabled\ndata: {\"reason\":\"admin reason\"}\n\n")
						}
						w.(http.Flusher).Flush()
						<-r.Context().Done()
					case <-r.Context().Done():
					}
				case "/client/v1/heartbeat":
					if !external {
						t.Error("unexpected heartbeat")
					} else {
						select {
						case <-ready:
							t.Error("repeated heartbeat")
						default:
							close(ready)
						}
					}
					w.WriteHeader(http.StatusNoContent)
				case "/client/v1/config":
					if fetches.Add(1) == 1 && external {
						w.WriteHeader(http.StatusNotModified)
						return
					}
					w.WriteHeader(http.StatusForbidden)
					fmt.Fprintf(w, `{"error":{"code":%q}}`, tc.code)
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer srv.Close()
			o := options(t)
			o.Clock, o.Server.BaseURL = clock, srv.URL
			c, err := New(o)
			must(t, err)
			defer c.Close()
			login := port.LoginRequest{Login: "user", Password: "password"}
			must(t, c.Login(t.Context(), login))
			if external {
				select {
				case <-ready:
				case <-time.After(5 * time.Second):
					t.Fatal("sync never became ready")
				}
				if err := c.RefreshConfig(t.Context()); !errors.Is(err, tc.code) {
					t.Fatalf("refresh: %v", err)
				}
			}
			s := waitSnapshot(t, c, 5*time.Second, func(s port.Snapshot) bool { return s.Session.Status == port.SessionBlocked })
			b := s.Session.Blocked
			if b == nil || b.Kind != tc.kind || b.Reason != nil {
				t.Fatalf("unexpected initial block: %+v", b)
			}
			if tc.kind == port.BlockExpired && (b.ExpiredAt == nil || !b.ExpiredAt.Equal(loginExpiry)) {
				t.Fatalf("403 lost the last known expiry: %+v", b)
			}
			want := port.SessionBlocked
			switch tc.action {
			case "deliver":
				clock.advance(2*time.Second - time.Nanosecond)
			case "timeout":
				clock.advance(2*time.Second + time.Nanosecond)
			case "logout":
				must(t, c.Logout(t.Context()))
				want = port.SessionSignedOut
			case "login":
				must(t, c.Login(t.Context(), login))
				want = port.SessionPasswordChangeRequired
			case "close":
				must(t, c.Close())
			}
			close(deliver)
			select {
			case <-streamClosed:
			case <-time.After(5 * time.Second):
				t.Fatal("stream remained open")
			}
			if tc.action == "deliver" {
				waitSnapshot(t, c, 5*time.Second, func(s port.Snapshot) bool {
					b := s.Session.Blocked
					if b == nil || b.Kind != tc.kind {
						return false
					}
					if tc.kind == port.BlockExpired {
						return b.ExpiredAt != nil && b.ExpiredAt.Equal(expiry)
					}
					return b.Reason != nil && *b.Reason == "admin reason"
				})
			} else {
				if tc.action == "timeout" {
					c.(*core).reconcile()
				}
				s = c.Snapshot()
				if s.Session.Status != want {
					t.Fatalf("late event changed session: %+v", s.Session)
				}
				if want == port.SessionBlocked {
					b = s.Session.Blocked
					if b == nil || b.Kind != tc.kind || b.Reason != nil ||
						(tc.kind == port.BlockExpired && (b.ExpiredAt == nil || !b.ExpiredAt.Equal(loginExpiry))) {
						t.Fatalf("late event changed block: %+v", b)
					}
				}
			}
			wantFetches := int32(1)
			if tc.forbiddenAt == "probe" {
				wantFetches = 0
			} else if external {
				wantFetches++
			}
			if fetches.Load() != wantFetches {
				t.Errorf("config fetched %d times", fetches.Load())
			}
		})
	}
}
