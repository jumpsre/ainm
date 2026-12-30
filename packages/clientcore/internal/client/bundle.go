package client

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/mihomo"
)

type Bundle struct {
	Schema         int
	UserID         string `json:"user_id"`
	DeviceID       string `json:"device_id"`
	Version        int64
	IssuedAt       time.Time `json:"issued_at"`
	LeaseExpiresAt time.Time `json:"lease_expires_at"`
	Account        struct {
		Status      string
		ExpiresAt   *time.Time `json:"expires_at"`
		DeviceLimit int        `json:"device_limit"`
	}
	Allocations []Allocation
	Policy      struct {
		Version   int64
		Mode      string
		IPv6      bool
		DNS       mihomo.DNS
		Rules     []mihomo.Rule
		Reconnect struct {
			MaxAttempts    int   `json:"max_attempts"`
			BackoffSeconds []int `json:"backoff_seconds"`
		}
		Diagnostics struct {
			Critical   []port.DiagKind
			TTLSeconds int `json:"ttl_seconds"`
		}
	}
	ControlPlane struct {
		APIHosts  []string `json:"api_hosts"`
		ProbeHost string   `json:"probe_host"`
	} `json:"control_plane"`
	Sync struct {
		PollSeconds int `json:"poll_seconds"`
	}
}
type Allocation struct {
	ID        string     `json:"allocation_id"`
	IsDefault bool       `json:"is_default"`
	ExpiresAt *time.Time `json:"expires_at"`
	Label     string
	IP        port.IPInfo
	Node      struct {
		ID, Name string
		mihomo.Node
	}
}
type envelope struct {
	KID       string `json:"kid"`
	Payload   string `json:"payload"`
	Signature string `json:"signature"`
}

func (c *Client) verify(raw []byte) (*Bundle, int64, port.ProblemCode) {
	var env envelope
	if json.Unmarshal(raw, &env) != nil {
		return nil, 0, port.ProblemConfigSchema
	}
	var pub []byte
	for _, k := range c.server.Trusted {
		if k.KID == env.KID {
			pub, _ = b64.DecodeString(k.PublicKey)
			break
		}
	}
	if pub == nil {
		return nil, 0, port.ProblemConfigUnknownKey
	}
	payload, e := b64.DecodeString(env.Payload)
	sig, s := b64.DecodeString(env.Signature)
	if e != nil || s != nil || !ed25519.Verify(pub, payload, sig) {
		return nil, 0, port.ProblemConfigSignature
	}
	var id struct {
		User    string `json:"user_id"`
		Device  string `json:"device_id"`
		Version int64
	}
	if json.Unmarshal(payload, &id) != nil {
		return nil, 0, port.ProblemConfigSchema
	}
	if id.User != c.session.User.ID || id.Device != c.session.DeviceID {
		return nil, 0, port.ProblemConfigWrongOwner
	}
	var b Bundle
	if json.Unmarshal(payload, &b) != nil || b.Schema != 1 || b.Version <= 0 || b.IssuedAt.IsZero() || b.LeaseExpiresAt.IsZero() || b.Allocations == nil || b.Sync.PollSeconds < 30 || b.Sync.PollSeconds > 3600 || b.ControlPlane.ProbeHost == "" || len(b.ControlPlane.APIHosts) == 0 {
		return nil, id.Version, port.ProblemConfigSchema
	}
	if b.Account.Status != "active" || b.Account.DeviceLimit < 1 || !b.LeaseExpiresAt.After(b.IssuedAt) ||
		len(b.Policy.DNS.Nameservers) == 0 || b.Policy.Rules == nil || len(b.Policy.Reconnect.BackoffSeconds) == 0 ||
		b.Policy.Diagnostics.TTLSeconds < 60 || b.Policy.Diagnostics.Critical == nil {
		return nil, id.Version, port.ProblemConfigSchema
	}
	if b.Policy.Reconnect.MaxAttempts < 0 || b.Policy.Reconnect.MaxAttempts > 100 || len(b.Policy.Reconnect.BackoffSeconds) > 10 || b.Policy.Diagnostics.TTLSeconds > 86400 {
		return nil, id.Version, port.ProblemConfigSchema
	}
	for _, delay := range b.Policy.Reconnect.BackoffSeconds {
		if delay < 1 || delay > 600 {
			return nil, id.Version, port.ProblemConfigSchema
		}
	}
	if c.bundle != nil && b.Version < c.bundle.Version {
		return nil, b.Version, port.ProblemConfigRollback
	}
	switch b.Policy.Mode {
	case "rule", "direct", "global":
	default:
		return nil, b.Version, port.ProblemConfigSchema
	}
	for i := range b.Allocations {
		a := &b.Allocations[i]
		if a.ID == "" || a.Node.ID == "" || a.IP.Address == "" {
			return nil, b.Version, port.ProblemConfigSchema
		}
		t := &a.Node.Transport
		if t.Network == "" {
			t.Network = "tcp"
		}
		if t.Security == "" {
			t.Security = "none"
			if a.Node.Protocol == "trojan" {
				t.Security = "tls"
			}
		}
	}
	return &b, b.Version, ""
}
func (c *Client) aead() (cipher.AEAD, error) {
	block, e := aes.NewCipher(c.cacheKey)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCMWithRandomNonce(block)
}
func (c *Client) restoreBundle() error {
	var sealed []byte
	e := c.store.QueryRow("SELECT envelope FROM config_cache WHERE id=1").Scan(&sealed)
	if errors.Is(e, sql.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	a, e := c.aead()
	if e != nil {
		return e
	}
	raw, e := a.Open(nil, nil, sealed, []byte(c.server.BaseURL))
	if e == nil {
		b, _, p := c.verify(raw)
		if p == "" {
			c.bundle = b
			return nil
		}
	}
	_, e = c.store.Exec("DELETE FROM config_cache")
	return e
}

// Apply validates a candidate against the running kernel before publishing it.
// The callback runs under the session lock and must not call Client methods.
type Apply func(context.Context, *Bundle) *port.Problem

func (c *Client) Fetch(ctx context.Context, conditional bool, apply Apply) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.fetch(ctx, conditional, apply)
}
func (c *Client) fetch(ctx context.Context, conditional bool, apply Apply) error {
	if c.session.Status != port.SessionSignedIn {
		return failure(port.ErrNotSignedIn)
	}
	h := http.Header{}
	if conditional && c.bundle != nil {
		h.Set("If-None-Match", fmt.Sprintf(`W/"%d"`, c.bundle.Version))
	}
	c.fetchSeq++
	seq := c.fetchSeq
	var raw json.RawMessage
	r, e := c.authorized(ctx, "GET", "/config", nil, h, &raw)
	if e != nil {
		return e
	}
	c.syncState.LastSync = c.now()
	if c.session.Remembered {
		if e = c.store.save("lastSync", c.syncState.LastSync); e != nil {
			return e
		}
	}
	if r.status == 304 {
		return nil
	}
	b, v, p := c.verify(raw)
	if v <= 0 {
		if c.bundle != nil {
			v = c.bundle.Version
		} else {
			v, _ = strconv.ParseInt(strings.Trim(strings.TrimPrefix(r.header.Get("ETag"), "W/"), "\""), 10, 64)
		}
	}
	// Verify against the current owner, pins and applied version after I/O.
	// An earlier fetch can still contain a newer version. At equal version
	// keep the lease already acquired by the later request.
	if seq < c.appliedFetch && c.bundle != nil {
		if p != "" {
			problem := &port.Problem{Code: p}
			if err := c.ack(ctx, v, "rejected", problem, nil); err != nil {
				return err
			}
			return &port.Error{Code: port.ErrConfigRejected, Problem: problem}
		}
		if b.Version == c.bundle.Version {
			return staleResponse
		}
	}
	var problem *port.Problem
	status := "applied"
	if p != "" {
		problem = &port.Problem{Code: p}
		status = "rejected"
	} else if apply != nil {
		problem = apply(ctx, b)
		if problem != nil {
			status = "failed"
		}
	}
	if problem != nil {
		c.record("reject", map[string]int64{"version": v})
		c.rejected = &port.RejectedConfig{Version: v, Problem: *problem, At: c.now()}
		c.changed()
		if err := c.ack(ctx, v, status, problem, nil); err != nil {
			return err
		}
		return &port.Error{Code: port.ErrConfigRejected, Problem: problem}
	}
	c.Clock.(*trustedClock).advance(b.IssuedAt)
	c.now()
	if e = c.store.save("time", c.trusted); e != nil {
		return e
	}
	c.written = c.trusted
	if c.session.Remembered && c.secrets != nil {
		a, e := c.aead()
		if e != nil {
			return e
		}
		sealed := a.Seal(nil, nil, raw, []byte(c.server.BaseURL))
		if _, e = c.store.Exec("INSERT OR REPLACE INTO config_cache VALUES(1,?)", sealed); e != nil {
			return e
		}
	}
	c.record("apply", map[string]int64{"version": v})
	c.appliedFetch = max(seq, c.appliedFetch)
	c.bundle = b
	c.rejected = nil
	c.changed()
	return c.ack(ctx, v, status, nil, nil)
}
func (c *Client) ack(ctx context.Context, v int64, status string, p *port.Problem, ip *string) error {
	var code any
	if p != nil {
		code = p.Code
	}
	// Delivery failures are advisory, but a terminal reply has already
	// changed the session in handle. Return it to this Fetch before the
	// next request can only report NOT_SIGNED_IN.
	_, e := c.authorized(ctx, "POST", "/config/ack", map[string]any{"version": v, "status": status, "error_code": code, "measured_egress_ip": ip}, nil, nil)
	if e != nil {
		c.store.Record(c.now(), port.LogApp, "warning", "ack_failed", map[string]int64{"version": v})
		if e != staleResponse && c.session.Status != port.SessionSignedIn {
			return e
		}
	}
	return nil
}
func (c *Client) AckEgress(ctx context.Context, version int64, ip string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.signed() && c.bundle != nil && c.bundle.Version == version {
		c.ack(ctx, version, "applied", nil, &ip)
	}
}
