package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

type streamTransport func(*http.Request) (*http.Response, error)

func (f streamTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestForbiddenWhileOpeningStream(t *testing.T) {
	for _, action := range []string{"deliver", "timeout"} {
		t.Run(action, func(t *testing.T) {
			store, err := OpenStore(t.TempDir())
			check(t, err)
			defer store.Close()
			clock := &manualClock{at: time.Now()}
			opened, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			transport := streamTransport(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/client/v1/events":
					// The server accepted the subscription but its response
					// headers reach the worker only after the concurrent 403.
					close(opened)
					select {
					case <-r.Context().Done():
						return nil, r.Context().Err()
					case <-release:
					}
					const events = "event: config.changed\ndata: {}\n\n" +
						"event: account.disabled\ndata: {\"reason\":\"admin\"}\n\n"
					return &http.Response{
						StatusCode: http.StatusOK,
						Header:     http.Header{"Content-Type": {"text/event-stream"}},
						Body:       io.NopCloser(strings.NewReader(events)),
					}, nil
				case "/client/v1/config":
					return &http.Response{StatusCode: 403, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"ACCOUNT_DISABLED"}}`))}, nil
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					return nil, errors.New("unexpected request")
				}
			})
			c := &Client{
				store: store, opts: port.Options{Clock: clock}, Clock: clock,
				http: &http.Client{Transport: transport}, changes: make(chan struct{}, 1),
				server:  port.ServerState{BaseURL: "https://example.invalid"},
				session: port.SessionState{Status: port.SessionSignedIn, User: &port.User{}},
				tokens:  tokenPair{Access: "access", Expires: clock.Now().Add(time.Hour)},
			}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			go func() { defer close(done); c.RunSync(ctx, Hooks{}) }()
			select {
			case <-opened:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if err := c.Fetch(ctx, false, nil); !errors.Is(err, port.ErrAccountDisabled) {
				t.Fatal(err)
			}
			initial := c.State().Session.Blocked
			if initial == nil || initial.Kind != port.BlockDisabled || initial.Reason != nil {
				t.Fatalf("initial block %+v", initial)
			}
			select {
			case <-c.Changes():
			default:
				t.Fatal("missing initial notification")
			}
			if action == "timeout" {
				clock.set(clock.Now().Add(2 * time.Second))
			} else {
				close(release)
			}
			select {
			case <-done:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			if ctx.Err() != nil {
				t.Fatal(ctx.Err())
			}
			clock.mu.Lock()
			for _, deadline := range clock.timers {
				if deadline.Equal(clock.at.Add(2 * time.Second)) {
					t.Error("closing-event deadline still active after RunSync returned")
				}
			}
			clock.mu.Unlock()
			b := c.State().Session.Blocked
			if action == "timeout" {
				if b == nil || b.Reason != nil {
					t.Fatal("unexpected reason after timeout")
				}
				return
			}
			if b == nil || b.Reason == nil || *b.Reason != "admin" || initial.Reason != nil {
				t.Fatalf("closing event lost or initial snapshot mutated: %+v", b)
			}
			select {
			case <-c.Changes():
			default:
				t.Fatal("missing notification")
			}
		})
	}
}
