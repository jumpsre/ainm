//go:build stack

package client

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/tests/e2e/client/stackfix"
)

// This package owns u1 for bundle and cache tests, and u2 for sync.
// Session refusal and termination tests each create their own user.
type wireAck struct {
	Version int64
	Status  string
	Code    port.ProblemCode `json:"error_code"`
}
type wireBeat struct {
	State      string
	Allocation *string `json:"allocation_id"`
	Version    string  `json:"client_version"`
}
type recorder struct {
	sync.Mutex
	failCatchUp   bool
	mode          string
	testKey       port.ServerKey
	key           ed25519.PrivateKey
	acks          []wireAck
	gets, resumes []string
	beats         []wireBeat
	disconnect    context.CancelFunc
	hold          *heldResponse
	silentClosed  chan struct{}
}

type heldResponse struct{ ready, release chan struct{} }

func (r *recorder) holdNextConfig() *heldResponse {
	r.Lock()
	defer r.Unlock()
	r.hold = &heldResponse{make(chan struct{}), make(chan struct{})}
	return r.hold
}
func (r *recorder) set(mode string) { r.Lock(); defer r.Unlock(); r.mode = mode }
func (r *recorder) getMode() string { r.Lock(); defer r.Unlock(); return r.mode }
func makeProxy(t *testing.T, f *stackfix.Fixture) (string, *recorder) {
	t.Helper()
	target, e := url.Parse(f.APIURL)
	check(t, e)
	p := httputil.NewSingleHostReverseProxy(target)
	p.FlushInterval = -1
	_, unlisted, e := ed25519.GenerateKey(rand.Reader)
	check(t, e)
	pub, key, e := ed25519.GenerateKey(rand.Reader)
	check(t, e)
	digest := sha256.Sum256(pub)
	r := &recorder{silentClosed: make(chan struct{}), key: key, testKey: port.ServerKey{KID: "test", PublicKey: b64.EncodeToString(pub), Fingerprint: hex.EncodeToString(digest[:])}}
	p.ModifyResponse = func(resp *http.Response) error {
		path := resp.Request.URL.Path
		if path == "/client/v1/config" {
			r.Lock()
			hold := r.hold
			r.hold = nil
			r.Unlock()
			if hold != nil {
				close(hold.ready)
				select {
				case <-hold.release:
				case <-resp.Request.Context().Done():
					return resp.Request.Context().Err()
				}
			}
		}
		mode := r.getMode()
		if path == "/client/v1/config/ack" && mode == "byte" {
			resp.StatusCode = http.StatusServiceUnavailable
			return nil
		}
		if resp.StatusCode != 200 {
			return nil
		}
		if path != "/client/v1/signing-keys" && (path != "/client/v1/config" || mode == "" || mode == "poll" || mode == "silent") {
			return nil
		}
		raw, e := io.ReadAll(resp.Body)
		resp.Body.Close()
		if e != nil {
			return e
		}
		if path == "/client/v1/signing-keys" {
			var keys struct{ Keys []stackfix.SigningKey }
			if e = json.Unmarshal(raw, &keys); e != nil {
				return e
			}
			k := r.testKey
			if mode == "fingerprint" {
				k.Fingerprint = strings.Repeat("0", 64)
			}
			keys.Keys = append(keys.Keys, stackfix.SigningKey{KID: k.KID, Alg: "Ed25519", PublicKey: k.PublicKey, Fingerprint: k.Fingerprint})
			if mode == "changed" {
				keys.Keys[0].KID += "changed"
			}
			raw, e = json.Marshal(keys)
		} else {
			var env envelope
			if e = json.Unmarshal(raw, &env); e != nil {
				return e
			}
			payload, e := b64.DecodeString(env.Payload)
			if e != nil {
				return e
			}
			if mode == "byte" {
				payload[0] ^= 1
			} else {
				var data map[string]any
				if e = json.Unmarshal(payload, &data); e != nil {
					return e
				}
				switch mode {
				case "schema":
					data["schema"] = 2
				case "user":
					data["user_id"] = uuid.NewString()
				case "device":
					data["device_id"] = uuid.NewString()
				case "rollback":
					data["version"] = data["version"].(float64) - 1
				}
				payload, e = json.Marshal(data)
				if e != nil {
					return e
				}
				signer := r.key
				env.KID = r.testKey.KID
				if mode == "unknown" {
					env.KID = "unlisted"
					signer = unlisted
				}
				env.Signature = b64.EncodeToString(ed25519.Sign(signer, payload))
			}
			env.Payload = b64.EncodeToString(payload)
			raw, e = json.Marshal(env)
		}
		if e != nil {
			return e
		}
		resp.Body = io.NopCloser(bytes.NewReader(raw))
		resp.ContentLength = int64(len(raw))
		resp.Header.Set("Content-Length", fmt.Sprint(len(raw)))
		return nil
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if r.getMode() == "offline" {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				conn.Close()
			}
			return
		}
		switch req.URL.Path {
		case "/client/v1/config/ack":
			var ack wireAck
			raw, _ := io.ReadAll(req.Body)
			_ = json.Unmarshal(raw, &ack)
			req.Body = io.NopCloser(bytes.NewReader(raw))
			r.Lock()
			r.acks = append(r.acks, ack)
			r.Unlock()
		case "/client/v1/config":

			r.Lock()
			r.gets = append(r.gets, req.Header.Get("If-None-Match"))
			fail := r.failCatchUp
			r.failCatchUp = false
			r.Unlock()
			if fail {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		case "/client/v1/events":
			ctx, cancel := context.WithCancel(req.Context())
			defer cancel()
			req = req.WithContext(ctx)
			r.Lock()
			r.disconnect = cancel
			r.resumes = append(r.resumes, req.Header.Get("Last-Event-ID"))
			mode := r.mode
			r.Unlock()
			if mode == "silent" {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(200)
				w.(http.Flusher).Flush()
				<-ctx.Done()
				close(r.silentClosed)
				return
			}
			if mode == "poll" {
				w.WriteHeader(503)
				return
			}
		case "/client/v1/heartbeat":
			raw, _ := io.ReadAll(req.Body)
			req.Body = io.NopCloser(bytes.NewReader(raw))
			r.Lock()
			var beat wireBeat
			_ = json.Unmarshal(raw, &beat)
			r.beats = append(r.beats, beat)
			r.Unlock()
		}
		p.ServeHTTP(w, req)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, r
}
func options(f *stackfix.Fixture, base string) port.Options {
	o := port.Options{Device: port.Device{Name: "CC1", OS: "linux", Arch: "amd64", ClientVersion: "cc1-test"}, Server: port.ServerDefaults{BaseURL: base}}
	for _, k := range f.SigningKeys {
		o.Server.Keys = append(o.Server.Keys, port.ServerKey{KID: k.KID, PublicKey: k.PublicKey, Fingerprint: k.Fingerprint})
	}
	return o
}
func startClient(t *testing.T, o port.Options) *Client {
	t.Helper()
	s, e := OpenStore(o.DataDir)
	check(t, e)
	t.Cleanup(func() { s.Close() })
	c, e := New(s, o)
	check(t, e)
	return c
}

// All stack clients share the API tunnel's source IP. A deliberate login
// refusal in one case can delay the next case, even for a different user.
func stackLogin(ctx context.Context, c *Client, req port.LoginRequest) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	for {
		err := c.Login(ctx, req)
		var limited *port.Error
		if !errors.As(err, &limited) || limited.Code != port.ErrRateLimited || limited.RetryAfter <= 0 {
			return err
		}
		select {
		case <-time.After(limited.RetryAfter):
		case <-ctx.Done():
			return fmt.Errorf("waiting for login Retry-After %s: %w", limited.RetryAfter, ctx.Err())
		}
	}
}

func signIn(t *testing.T, c *Client, u stackfix.User, remember bool) string {
	t.Helper()
	ctx := t.Context()
	check(t, stackLogin(ctx, c, port.LoginRequest{Login: u.Username, Password: u.Password, Remember: remember}))
	if c.State().Session.Status != port.SessionPasswordChangeRequired {
		t.Fatal("initial password change missing")
	}
	pass := "CC1-" + uuid.NewString()
	check(t, c.ChangePassword(ctx, u.Password, pass))
	return pass
}
func TestTrustBundleAndOfflineCache(t *testing.T) {
	f := stackfix.Load(t)
	base, r := makeProxy(t, f)
	o := options(f, f.APIURL)
	o.Server.Keys = append(o.Server.Keys, r.testKey)
	o.DataDir = t.TempDir()
	o.Secrets = testSecrets{}
	clock := &manualClock{at: time.Now()}
	o.Clock = clock
	c := startClient(t, o)
	ctx := t.Context()
	if !c.State().Server.BuiltIn || c.State().Server.Trust != port.TrustTrusted {
		t.Fatal("missing built-in trust")
	}
	r.set("fingerprint")
	if err := c.SetServer(ctx, base); !errors.Is(err, port.ErrServerUntrusted) || c.State().Server.Trust != port.TrustUnknown {
		t.Fatal("invalid fingerprint accepted", err)
	}
	r.set("")
	check(t, c.SetServer(ctx, base+"/"))
	state := c.State().Server
	if state.Trust != port.TrustPending {
		t.Fatal(state.Trust)
	}
	var prints []string
	for _, k := range state.Pending {
		prints = append(prints, k.Fingerprint)
	}
	if !errors.Is(c.ConfirmServer(ctx, nil), port.ErrInvalidState) {
		t.Fatal("confirmed wrong keys")
	}
	check(t, c.ConfirmServer(ctx, prints))
	u := f.User(t, "u1")
	pass := signIn(t, c, u, true)
	// Before there is an applied version, only the response ETag identifies a rejected bundle.
	r.set("byte")
	if err := c.Fetch(ctx, false, nil); !errors.Is(err, port.ErrConfigRejected) {
		t.Fatal(err)
	}
	first := c.State()
	r.Lock()
	firstAck := r.acks[len(r.acks)-1]
	r.Unlock()
	if first.Bundle != nil || first.Rejected == nil || firstAck.Version < 1 || firstAck.Status != "rejected" || firstAck.Code != port.ProblemConfigSignature {
		t.Fatal("bad first rejection", firstAck)
	}
	logs, err := c.store.Logs(ctx, port.LogQuery{Kind: port.LogApp, Limit: 1})
	check(t, err)
	if len(logs) != 1 || !strings.HasPrefix(logs[0].Message, "ack_failed") {
		t.Fatal("missing failed ack log")
	}
	r.set("")
	check(t, c.Fetch(ctx, false, nil))
	old := c.State().Bundle
	if old.Version != firstAck.Version || len(old.Allocations) == 0 || old.Allocations[0].Node.Credential.UUID == "" || old.Version <= 1 {
		t.Fatal("expected allocated fixture")
	}
	for _, tc := range []struct {
		mode string
		p    port.ProblemCode
	}{{"byte", port.ProblemConfigSignature}, {"unknown", port.ProblemConfigUnknownKey}, {"schema", port.ProblemConfigSchema}, {"user", port.ProblemConfigWrongOwner}, {"device", port.ProblemConfigWrongOwner}, {"rollback", port.ProblemConfigRollback}} {
		r.set(tc.mode)
		err := c.Fetch(ctx, false, nil)
		var pe *port.Error
		if !errors.As(err, &pe) || pe.Code != port.ErrConfigRejected || pe.Problem.Code != tc.p {
			t.Fatalf("%s: %v", tc.mode, err)
		}
		if c.State().Bundle != old {
			t.Fatal("rejection replaced applied bundle")
		}
		r.Lock()
		ack := r.acks[len(r.acks)-1]
		r.Unlock()
		want := old.Version
		if tc.mode == "rollback" {
			want--
		}
		if ack.Version != want || ack.Status != "rejected" || ack.Code != tc.p {
			t.Fatalf("%s: %+v", tc.mode, ack)
		}
	}
	r.set("")
	a := old.Allocations[0]
	scanFiles(t, o.DataDir, []byte(pass), []byte(c.tokens.Refresh), []byte(c.tokens.Access), c.key.Seed(), []byte(a.Node.Credential.UUID), []byte(a.Node.Credential.Password))
	check(t, c.store.Close())
	c = startClient(t, o)
	if !c.State().Valid || c.State().Bundle.Version != old.Version || c.tokens.Access != "" {
		t.Fatal("offline restore failed")
	}
	// A transport refusal while authenticated keeps the verified lease.
	r.set("offline")
	if err := c.Fetch(ctx, false, nil); !errors.Is(err, port.ErrServerUnreachable) || !c.State().Valid || !c.State().Sync.Offline {
		t.Fatalf("offline: %v", err)
	}
	clock.set(old.LeaseExpiresAt)
	if c.State().Valid {
		t.Fatal("expired lease valid")
	}
	clock.set(old.IssuedAt)
	if c.State().Valid {
		t.Fatal("clock rollback revived lease")
	}
	check(t, c.Logout(ctx))
	check(t, c.store.Close())
	c = startClient(t, o)
	if c.State().Bundle != nil || c.signed() {
		t.Fatal("restored after logout")
	}
	for k := range o.Secrets.(testSecrets) {
		if !strings.HasSuffix(k, "/device") {
			t.Fatal("session secret retained")
		}
	}
	r.set("changed")
	if e := c.SetServer(ctx, base); !errors.Is(e, port.ErrServerKeyChanged) || c.State().Server.Trust != port.TrustUnknown {
		t.Fatal("changed pins accepted", e)
	}
}

func createUser(t *testing.T, f *stackfix.Fixture) stackfix.User {
	t.Helper()
	var created struct {
		User    stackfix.User
		Initial string `json:"initial_password"`
	}
	f.AdminClient().Must(t, "POST", "/users", map[string]any{"username": "cc1-" + uuid.NewString()[:16], "device_limit": 1}, &created, 201)
	created.User.Password = created.Initial
	return created.User
}
func TestSessionErrorsAndRotation(t *testing.T) {
	f := stackfix.Load(t)
	ctx := t.Context()
	admin := f.AdminClient()
	for _, kind := range []string{"device", "disabled", "expired"} {
		t.Run(kind, func(t *testing.T) {
			u := createUser(t, f)
			o := options(f, f.APIURL)
			o.DataDir = t.TempDir()
			clock := &manualClock{at: time.Now()}
			o.Clock = clock
			c := startClient(t, o)
			if err := c.Login(ctx, port.LoginRequest{Login: u.Username, Password: u.Password, Remember: true}); !errors.Is(err, port.ErrRememberUnavailable) {
				t.Fatal(err)
			}
			pass := signIn(t, c, u, false)
			check(t, c.Fetch(ctx, false, nil))
			var n int
			check(t, c.store.QueryRow("SELECT count(*) FROM config_cache").Scan(&n))
			if n != 0 {
				t.Fatal("cached without SecretStore")
			}
			req := port.LoginRequest{Login: u.Username, Password: pass}
			var code port.ErrorCode
			switch kind {
			case "device":
				old := c.tokens
				clock.set(old.Expires.Add(-time.Second))
				check(t, c.Fetch(ctx, true, nil))
				if c.tokens.Refresh == old.Refresh || c.tokens.Access == "" {
					t.Fatal("refresh did not rotate")
				}
				other := o
				other.DataDir = t.TempDir()
				another := startClient(t, other)
				if err := stackLogin(ctx, another, port.LoginRequest{Login: u.Username, Password: "wrong-password"}); !errors.Is(err, port.ErrInvalidCredentials) {
					t.Fatal(err)
				}
				err := stackLogin(ctx, another, req)
				var pe *port.Error
				if !errors.As(err, &pe) || pe.Code != port.ErrDeviceLimitReached || pe.DeviceLimit == nil || *pe.DeviceLimit != (port.DeviceLimit{Limit: 1, Used: 1}) {
					t.Fatalf("device limit: %v", err)
				}
				admin.Must(t, "POST", "/devices/"+c.State().Session.DeviceID+"/disable", nil, nil, 200)
				code = port.ErrDeviceDisabled
			case "disabled":
				admin.DisableUser(t, u.ID, "CC1")
				code = port.ErrAccountDisabled
			case "expired":
				resp, e := http.Get(f.APIURL + "/client/v1/signing-keys")
				check(t, e)
				resp.Body.Close()
				serverTime, e := http.ParseTime(resp.Header.Get("Date"))
				check(t, e)
				var user struct{ Version int }
				admin.Must(t, "GET", "/users/"+u.ID, nil, &user, 200)
				admin.Must(t, "PATCH", "/users/"+u.ID, map[string]any{"version": user.Version, "expires_at": serverTime.Add(time.Second)}, nil, 200)
				code = port.ErrServiceExpired
			}
			deadline := time.Now().Add(2 * time.Minute)
			for {
				err := c.Fetch(ctx, false, nil)
				if errors.Is(err, code) {
					break
				}
				if kind != "expired" || err != nil || time.Now().After(deadline) {
					t.Fatalf("want %s, got %v", code, err)
				}
				time.Sleep(time.Second)
			}
			if c.State().Bundle != nil || c.tokens.Refresh != "" {
				t.Fatal("terminal error retained credentials")
			}
			check(t, c.Logout(ctx))
			if err := stackLogin(ctx, c, req); !errors.Is(err, code) || c.State().Session.Status != port.SessionSignedOut {
				t.Fatalf("login refusal %v", err)
			}
		})
	}
}
func until(t *testing.T, p func() bool) {
	t.Helper()
	deadline := time.Now().Add(25 * time.Second)
	for !p() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for synchronization")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// RunSync arms its next timer after processing the current request/event.
// The independent SSE idle timer is 75 seconds.
func waitSyncTimer(t *testing.T, clock *manualClock) {
	t.Helper()
	until(t, func() bool {
		clock.mu.Lock()
		defer clock.mu.Unlock()
		for _, at := range clock.timers {
			if !at.After(clock.at.Add(50 * time.Second)) {
				return true
			}
		}
		return false
	})
}
func TestSynchronization(t *testing.T) {
	f := stackfix.Load(t)
	for _, mode := range []string{"events", "poll"} {
		t.Run(mode, func(t *testing.T) {
			base, r := makeProxy(t, f)
			o := options(f, base)
			o.DataDir = t.TempDir()
			clock := &manualClock{at: time.Now()}
			o.Clock = clock
			c := startClient(t, o)
			var u stackfix.User
			if mode == "events" {
				u = f.User(t, "u2")
			} else {
				u = createUser(t, f)
				r.set("poll")
			}
			signIn(t, c, u, false)
			check(t, c.Fetch(t.Context(), false, nil))
			old := c.State().Bundle
			poll := time.Duration(old.Sync.PollSeconds) * time.Second
			// Start close enough to renewal that the normal event stream remains live
			// while the injected clock crosses its deadline.
			if mode == "events" {
				clock.set(old.LeaseExpiresAt.Add(-poll - 52*time.Second))
			}
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan struct{})
			go func() { defer close(done); c.RunSync(ctx, Hooks{}) }()
			defer func() { cancel(); <-done }()
			expected := port.ChannelEvents
			if mode == "poll" {
				expected = port.ChannelPolling
			}
			until(t, func() bool { return c.State().Sync.Channel == expected })
			until(t, func() bool { r.Lock(); defer r.Unlock(); return len(r.beats) > 0 })
			r.Lock()
			if len(r.beats) != 1 || r.beats[0].State != "disconnected" || r.beats[0].Allocation != nil || r.beats[0].Version != "cc1-test" {
				r.Unlock()
				t.Fatal("missing heartbeat fields")
			}
			r.Unlock()
			clock.set(c.State().At.Add(55 * time.Second))
			until(t, func() bool { r.Lock(); defer r.Unlock(); return len(r.beats) >= 2 })
			admin := f.AdminClient()
			var user struct{ Version int }
			admin.Must(t, "GET", "/users/"+u.ID, nil, &user, 200)
			admin.Must(t, "PATCH", "/users/"+u.ID, map[string]any{"version": user.Version, "device_limit": 7}, nil, 200)
			if mode == "poll" {
				clock.set(clock.Now().Add(poll))
			}
			until(t, func() bool { return c.State().Bundle.Version > old.Version })
			r.Lock()
			conditional := r.gets[len(r.gets)-1]
			r.Unlock()
			if conditional != fmt.Sprintf(`W/"%d"`, old.Version) {
				t.Fatal("missing previous version", conditional)
			}
			if mode == "events" {
				// The 55-second advance crossed the renewal deadline on a live stream.
				r.Lock()
				renewed := false
				for _, tag := range r.gets[1:] {
					if tag == "" {
						renewed = true
					}
				}
				r.Unlock()
				if !renewed {
					t.Fatal("missing unconditional renewal on live stream")
				}
				cursor := func() string { c.mu.Lock(); defer c.mu.Unlock(); return c.lastID }
				before := cursor()
				if before == "" {
					t.Fatal("missing live event id")
				}
				prior := c.State().Bundle.Version
				r.Lock()
				beforeDisconnect := len(r.gets)
				r.disconnect()
				r.Unlock()
				// Finish the immediate fallback poll before producing the missed event.
				until(t, func() bool {
					r.Lock()
					defer r.Unlock()
					return len(r.gets) > beforeDisconnect && c.State().Sync.Channel == port.ChannelPolling
				})
				waitSyncTimer(t, clock)
				admin.Must(t, "GET", "/users/"+u.ID, nil, &user, 200)
				admin.Must(t, "PATCH", "/users/"+u.ID, map[string]any{"version": user.Version, "device_limit": 8}, nil, 200)
				r.Lock()
				resumeGets := len(r.gets)
				r.failCatchUp = true
				r.Unlock()
				clock.set(clock.Now().Add(2 * time.Second))
				until(t, func() bool {
					state := c.State()
					if state.Sync.Channel != port.ChannelEvents || state.Bundle.Version <= prior || state.Bundle.Account.DeviceLimit != 8 || cursor() == before {
						return false
					}
					// Fail the automatic catch-up GET once, so the version change
					// can only come from the fetch triggered by the replay.
					r.Lock()
					defer r.Unlock()
					tags := r.gets[resumeGets:]
					want := fmt.Sprintf(`W/"%d"`, prior)
					return len(tags) == 2 && tags[0] == want && tags[1] == want
				})
				r.Lock()
				last := r.resumes[len(r.resumes)-1]
				r.Unlock()
				if last != before {
					t.Fatalf("resume id %q, want %q", last, before)
				}
			} else {
				b := c.State().Bundle
				r.Lock()
				count := len(r.gets)
				r.Unlock()
				clock.set(b.LeaseExpiresAt.Add(-poll + time.Second))
				until(t, func() bool {
					r.Lock()
					defer r.Unlock()
					for _, tag := range r.gets[count:] {
						if tag == "" {
							return true
						}
					}
					return false
				})
			}
			if mode == "events" {
				// Wait until the replay-triggered request has returned and the worker
				// is listening again. An outstanding request racing revocation
				// could legitimately receive a terminal 401 before the event.
				waitSyncTimer(t, clock)
				admin.ForceLogout(t, u.ID)
				select {
				case <-done:
				case <-time.After(25 * time.Second):
					t.Fatal("sync continued after closing event")
				}
				s := c.State().Session
				if s.Ended == nil || s.Ended.Reason != port.ReasonAdmin {
					t.Fatalf("wrong session end: %+v", s.Ended)
				}
				r.Lock()
				opens := len(r.resumes)
				r.Unlock()
				clock.set(clock.Now().Add(2 * poll))
				r.Lock()
				defer r.Unlock()
				if len(r.resumes) != opens {
					t.Fatal("reopened after closing event")
				}
			}
		})
	}
}

// A silent SSE response and a slow config response exercise different failure
// modes on the same session. This test owns a newly created user.
func TestSilentStreamAndSlowResponse(t *testing.T) {
	f := stackfix.Load(t)
	base, r := makeProxy(t, f)
	o := options(f, base)
	o.DataDir = t.TempDir()
	clock := &manualClock{at: time.Now()}
	o.Clock = clock
	c := startClient(t, o)
	u := createUser(t, f)
	signIn(t, c, u, false)
	check(t, c.Fetch(t.Context(), false, nil))
	prior := c.State().Bundle.Version
	r.set("silent")
	hold := r.holdNextConfig()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); c.RunSync(ctx, Hooks{}) }()
	defer func() { cancel(); <-done }()
	select {
	case <-hold.ready:
	case <-time.After(10 * time.Second):
		t.Fatal("config request did not reach proxy")
	}
	snapshot := make(chan State, 1)
	go func() { snapshot <- c.State() }()
	select {
	case s := <-snapshot:
		if s.Bundle.Version != prior {
			t.Fatal("lost previous bundle")
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatal("State blocked on config response")
	}
	close(hold.release)
	until(t, func() bool { r.Lock(); defer r.Unlock(); return len(r.beats) > 0 })
	admin := f.AdminClient()
	var user struct{ Version int }
	admin.Must(t, "GET", "/users/"+u.ID, nil, &user, 200)
	admin.Must(t, "PATCH", "/users/"+u.ID, map[string]any{"version": user.Version, "device_limit": 2}, nil, 200)
	r.set("poll")
	clock.set(c.State().At.Add(76 * time.Second))
	select {
	case <-r.silentClosed:
	case <-time.After(5 * time.Second):
		t.Fatal("silent stream remained open")
	}
	until(t, func() bool {
		s := c.State()
		return s.Sync.Channel == port.ChannelPolling && s.Bundle.Version > prior && s.Bundle.Account.DeviceLimit == 2
	})
	clock.set(clock.Now().Add(2 * time.Second))
	until(t, func() bool { r.Lock(); defer r.Unlock(); return len(r.resumes) >= 2 })
	cancel()
	<-done
	// An already signed 200 from the old session must not restore its cache
	// or update the new signed-out snapshot after logout.
	hold = r.holdNextConfig()
	result := make(chan error, 1)
	go func() { result <- c.Fetch(t.Context(), false, nil) }()
	select {
	case <-hold.ready:
	case <-time.After(10 * time.Second):
		t.Fatal("missing delayed bundle")
	}
	check(t, c.Logout(t.Context()))
	close(hold.release)
	if err := <-result; !errors.Is(err, port.ErrInvalidState) {
		t.Fatalf("obsolete response: %v", err)
	}
	if s := c.State(); s.Session.Status != port.SessionSignedOut || s.Bundle != nil {
		t.Fatal("obsolete response restored session data")
	}

}
