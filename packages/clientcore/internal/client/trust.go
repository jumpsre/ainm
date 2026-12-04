package client

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

func baseURL(raw string) (string, error) {
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" || u.User != nil || (u.EscapedPath() != "" && u.EscapedPath() != "/") || u.RawQuery != "" || u.ForceQuery || strings.Contains(raw, "#") {
		return "", failure(port.ErrInvalidURL)
	}
	host := strings.ToLower(u.Hostname())
	ip := net.ParseIP(host)
	if u.Scheme != "https" && !(u.Scheme == "http" && (host == "localhost" || ip.IsLoopback())) {
		return "", failure(port.ErrInvalidURL)
	}
	p := u.Port()
	if strings.HasSuffix(u.Host, ":") {
		return "", failure(port.ErrInvalidURL)
	}
	if p != "" {
		n, e := strconv.Atoi(p)
		if e != nil || n < 1 || n > 65535 {
			return "", failure(port.ErrInvalidURL)
		}
		p = strconv.Itoa(n)
	}
	if p == "443" && u.Scheme == "https" || p == "80" && u.Scheme == "http" {
		p = ""
	}
	if p != "" {
		host = net.JoinHostPort(host, p)
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return u.Scheme + "://" + host, nil
}
func validKeys(keys []port.ServerKey) bool {
	seen := map[string]bool{}
	for _, k := range keys {
		raw, e := b64.DecodeString(k.PublicKey)
		h := sha256.Sum256(raw)
		if e != nil || len(raw) != 32 || k.KID == "" || len(k.KID) > 64 || seen[k.KID] || k.Fingerprint != hex.EncodeToString(h[:]) {
			return false
		}
		seen[k.KID] = true
	}
	return len(keys) > 0
}

// ValidateServer checks the host-supplied defaults before opening or recovering an installation.
func ValidateServer(defaults port.ServerDefaults) error {
	if _, err := baseURL(defaults.BaseURL); err != nil {
		return err
	}
	if !validKeys(defaults.Keys) {
		return failure(port.ErrValidationFailed)
	}
	return nil
}
func (c *Client) initTrust() error {
	base, e := baseURL(c.opts.Server.BaseURL)
	if e != nil {
		return e
	}
	c.opts.Server.BaseURL = base
	if !validKeys(c.opts.Server.Keys) {
		return failure(port.ErrServerUntrusted)
	}
	c.server = c.builtin()
	var selected port.ServerState
	ok, e := c.store.load("server", &selected)
	if e != nil {
		return e
	}
	if ok && selected.BaseURL != base {
		c.server = port.ServerState{BaseURL: selected.BaseURL, Trust: port.TrustUnknown}
		if selected.Trust == port.TrustTrusted {
			keys, e := c.pins(selected.BaseURL)
			if e != nil {
				return e
			}
			if validKeys(keys) {
				c.server.Trust = port.TrustTrusted
				c.server.Trusted = keys
			}
		}
	}
	return nil
}
func (c *Client) builtin() port.ServerState {
	return port.ServerState{BuiltIn: true, BaseURL: c.opts.Server.BaseURL, Trust: port.TrustTrusted, Trusted: slices.Clone(c.opts.Server.Keys)}
}
func (c *Client) pins(base string) ([]port.ServerKey, error) {
	var raw []byte
	e := c.store.QueryRow("SELECT keys FROM server_trust WHERE url=?", base).Scan(&raw)
	if errors.Is(e, sql.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	var keys []port.ServerKey
	e = json.Unmarshal(raw, &keys)
	return keys, e
}
func (c *Client) pin(keys []port.ServerKey) error {
	raw, e := json.Marshal(keys)
	if e != nil {
		return e
	}
	if _, e = c.store.Exec("INSERT OR REPLACE INTO server_trust VALUES(?,?)", c.server.BaseURL, raw); e != nil {
		return e
	}
	next := port.ServerState{BaseURL: c.server.BaseURL, Trust: port.TrustTrusted, Trusted: keys}
	if e = c.store.save("server", next); e == nil {
		c.server = next
	}
	return e
}
func (c *Client) SetServer(ctx context.Context, raw string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session.Status != port.SessionSignedOut {
		return failure(port.ErrInvalidState)
	}
	base, e := baseURL(raw)
	if e != nil {
		return e
	}
	defer c.changed()
	c.generation++
	c.loggingIn = false
	c.server = port.ServerState{BaseURL: base, Trust: port.TrustUnknown}
	if base == c.opts.Server.BaseURL {
		c.server = c.builtin()
		return c.store.save("server", c.server)
	}
	if e = c.store.save("server", c.server); e != nil {
		return e
	}
	var reply struct {
		Keys []struct {
			KID, Alg, Fingerprint string
			PublicKey             string `json:"public_key"`
		}
	}
	if _, e = c.request(ctx, "GET", "/signing-keys", "", nil, nil, &reply); e != nil {
		return e
	}
	var keys []port.ServerKey
	for _, k := range reply.Keys {
		if k.Alg != "Ed25519" {
			return failure(port.ErrServerUntrusted)
		}
		keys = append(keys, port.ServerKey{KID: k.KID, PublicKey: k.PublicKey, Fingerprint: k.Fingerprint})
	}
	if !validKeys(keys) {
		return failure(port.ErrServerUntrusted)
	}
	old, e := c.pins(base)
	if e != nil {
		return e
	}
	if len(old) > 0 {
		for _, k := range keys {
			if !slices.Contains(old, k) {
				return failure(port.ErrServerKeyChanged)
			}
		}
		return c.pin(keys)
	}
	c.server.Pending = keys
	c.server.Trust = port.TrustPending
	return nil
}
func (c *Client) ConfirmServer(ctx context.Context, prints []string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var want []string
	for _, k := range c.server.Pending {
		want = append(want, k.Fingerprint)
	}
	got := slices.Clone(prints)
	sort.Strings(got)
	sort.Strings(want)
	if c.server.Trust != port.TrustPending || !slices.Equal(want, got) {
		return failure(port.ErrInvalidState)
	}
	defer c.changed()
	return c.pin(c.server.Pending)
}
