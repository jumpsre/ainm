package client

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

var b64 = base64.RawURLEncoding.Strict()

func failure(code port.ErrorCode) *port.Error { return &port.Error{Code: code} }

type wallClock struct{}
type timer struct{ *time.Timer }

func (t timer) C() <-chan time.Time                   { return t.Timer.C }
func (wallClock) Now() time.Time                      { return time.Now() }
func (wallClock) NewTimer(d time.Duration) port.Timer { return timer{time.NewTimer(d)} }

// trustedClock shares the high-water mark with snapshot readers without
// taking the session lock (a bundle may be undergoing kernel validation).
type trustedClock struct {
	port.Clock
	mu     sync.Mutex
	latest time.Time
}

func (c *trustedClock) advance(at time.Time) time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if at.After(c.latest) {
		c.latest = at
	}
	return c.latest
}
func (c *trustedClock) Now() time.Time { return c.advance(c.Clock.Now()) }

// Client serializes changes to a session, including refresh-token rotation.
// Published sessions, servers and bundles are immutable.
type Client struct {
	mu                     sync.Mutex
	store                  *Store
	opts                   port.Options
	http                   *http.Client
	Clock                  port.Clock
	server                 port.ServerState
	session                port.SessionState
	syncState              port.SyncState
	key                    ed25519.PrivateKey
	secrets                port.SecretStore
	tokens                 tokenPair
	cacheKey               []byte
	probe                  ProbeConfig
	bundle                 *Bundle
	rejected               *port.RejectedConfig
	trusted, written       time.Time
	lastID                 string
	generation             uint64
	worker                 *syncWorker
	rotation               *rotation
	loggingIn              bool
	fetchSeq, appliedFetch uint64
	changes                chan struct{}
}
type State struct {
	Probe                    ProbeConfig
	Generation               uint64
	Server                   port.ServerState
	Session                  port.SessionState
	Sync                     port.SyncState
	Bundle                   *Bundle
	Rejected                 *port.RejectedConfig
	At                       time.Time
	Valid, RememberAvailable bool
}

func New(s *Store, o port.Options) (*Client, error) {
	if o.Clock == nil {
		o.Clock = wallClock{}
	}
	c := &Client{opts: o, store: s, Clock: o.Clock, secrets: o.Secrets, changes: make(chan struct{}, 1), http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 10 * time.Second
	c.http.Transport = transport
	c.session.Status = port.SessionSignedOut
	c.syncState.Channel = port.ChannelNone
	if _, err := s.load("time", &c.trusted); err != nil {
		return nil, err
	}
	c.Clock = &trustedClock{Clock: c.Clock, latest: c.trusted}
	c.written = c.trusted
	if err := c.initTrust(); err != nil {
		return nil, err
	}
	seed, err := c.getSecret("device")
	if err != nil && !errors.Is(err, port.ErrSecretNotFound) {
		c.secrets = nil
	}
	if len(seed) != ed25519.SeedSize {
		_, key, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		seed = key.Seed()
		if c.secrets != nil {
			c.setSecret("device", seed)
		}
	}
	c.key = ed25519.NewKeyFromSeed(seed)
	var saved rememberedSession
	ok, err := s.load("session", &saved)
	if err != nil {
		return nil, err
	}
	if ok && c.secrets != nil && saved.Server == c.server.BaseURL && saved.Session.User != nil && saved.Session.Remembered && c.server.Trust == port.TrustTrusted {
		refresh, e := c.getSecret("refresh")
		key, k := c.getSecret("cache")
		if e == nil && k == nil && len(refresh) > 0 && len(key) == 32 {
			c.session = saved.Session
			if _, err = s.load("probe", &c.probe); err != nil {
				return nil, err
			}
			c.tokens.Refresh = string(refresh)
			c.cacheKey = key
			if _, err = s.load("lastSync", &c.syncState.LastSync); err != nil {
				return nil, err
			}
			if err = c.restoreBundle(); err != nil {
				return nil, err
			}
			return c, nil
		}
	}
	if ok && c.secrets != nil {
		return c, c.forgetSession()
	}
	return c, s.clearSession()
}
func (c *Client) getSecret(k string) ([]byte, error) {
	if c.secrets == nil {
		return nil, port.ErrSecretNotFound
	}
	v, err := c.secrets.Get(c.store.InstallID + "/" + k)
	if err != nil && !errors.Is(err, port.ErrSecretNotFound) {
		c.secrets = nil
	}
	return v, err
}
func (c *Client) setSecret(k string, v []byte) error {
	if c.secrets == nil {
		return failure(port.ErrRememberUnavailable)
	}
	if err := c.secrets.Set(c.store.InstallID+"/"+k, v); err != nil {
		c.secrets = nil
		return failure(port.ErrRememberUnavailable)
	}
	return nil
}
func (c *Client) now() time.Time {
	if t := c.Clock.Now(); t.After(c.trusted) {
		c.trusted = t
	}
	if c.trusted.Sub(c.written) >= time.Minute {
		if c.store.save("time", c.trusted) == nil {
			c.written = c.trusted
		}
	}
	return c.trusted
}
func (c *Client) State() State {
	c.mu.Lock()
	defer c.mu.Unlock()
	at := c.now()
	return State{Probe: c.probe, Generation: c.generation, Server: c.server, Session: c.session, Sync: c.syncState, Bundle: c.bundle, Rejected: c.rejected, At: at, Valid: c.bundle != nil && at.Before(c.bundle.LeaseExpiresAt), RememberAvailable: c.secrets != nil}
}
func (c *Client) Changes() <-chan struct{} { return c.changes }
func (c *Client) changed() {
	select {
	case c.changes <- struct{}{}:
	default:
	}
}
func (c *Client) signed() bool {
	return c.session.Status == port.SessionSignedIn || c.session.Status == port.SessionPasswordChangeRequired
}
func (c *Client) end(reason port.EndReason, block *port.AccountBlock) error {
	if c.worker != nil {
		c.worker.stopRequests()
		if c.worker.blockUntil.IsZero() || block == nil {
			c.worker.stopStream()
		}
	}
	if c.signed() {
		c.record("logout", nil)
	}
	old := c.session
	c.session = port.SessionState{Status: port.SessionSignedOut}
	if block != nil {
		c.session = port.SessionState{Status: port.SessionBlocked, User: old.User, DeviceID: old.DeviceID, Blocked: block}
	} else if reason != "" {
		c.session.Ended = &port.SessionEnd{At: c.now(), Reason: reason}
	}
	c.generation++
	c.loggingIn = false
	c.rotation = nil
	c.tokens = tokenPair{}
	c.bundle = nil
	c.probe = ProbeConfig{}
	c.cacheKey = nil
	c.rejected = nil
	c.lastID = ""
	c.syncState = port.SyncState{Channel: port.ChannelNone}
	c.changed()
	return c.forgetSession()
}
func (c *Client) forgetSession() error {
	err := c.store.clearSession()
	if c.opts.Secrets != nil {
		for _, k := range []string{"refresh", "cache"} {
			err = errors.Join(err, c.opts.Secrets.Delete(c.store.InstallID+"/"+k))
		}
	}
	return err
}
func (c *Client) Logout(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session.Status == port.SessionSignedOut && c.session.Ended == nil && !c.loggingIn {
		return nil
	}
	gen := c.generation
	if c.signed() {
		_ = c.ensureToken(ctx)
	}
	if gen != c.generation && (c.signed() || c.loggingIn) {
		return staleResponse
	}
	base, access := c.server.BaseURL, c.tokens.Access
	err := c.end("", nil)
	if access != "" {
		c.mu.Unlock()
		_, _ = c.requestAt(ctx, base, "POST", "/auth/logout", access, nil, nil, nil)
		c.mu.Lock()
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// Flush records the clock high-water mark at graceful shutdown.
func (c *Client) Flush() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.http.CloseIdleConnections()
	return c.store.save("time", c.now())
}
func (c *Client) record(event string, fields map[string]int64) {
	_ = c.store.Record(c.now(), port.LogApp, "info", event, fields)
}

// ProbeConfig retrieves the authenticated probe endpoint for the connection layer.
type ProbeConfig struct {
	EgressURL string `json:"egress_url"`
	ProbeHost string `json:"probe_host"`
}

func (c *Client) ProbeConfig(ctx context.Context) (ProbeConfig, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fetchProbe(ctx)
}
func (c *Client) fetchProbe(ctx context.Context) (ProbeConfig, error) {
	var probe ProbeConfig
	err := c.api(ctx, "GET", "/probe/config", nil, nil, &probe)
	if err == nil {
		c.probe = probe
		c.changed()
		if c.session.Remembered {
			err = c.store.save("probe", probe)
		}
	}
	return probe, err
}
