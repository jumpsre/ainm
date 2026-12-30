package client

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"
	"unicode/utf8"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

type tokenPair struct {
	Access  string    `json:"access_token"`
	Refresh string    `json:"refresh_token"`
	Expires time.Time `json:"access_expires_at"`
}

func (t tokenPair) valid() bool { return t.Access != "" && t.Refresh != "" && !t.Expires.IsZero() }

type response struct {
	status int
	header http.Header
}

func (c *Client) send(ctx context.Context, base, method, path, token string, body any, headers http.Header) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		b, e := json.Marshal(body)
		if e != nil {
			return nil, e
		}
		reader = bytes.NewReader(b)
	}
	req, e := http.NewRequestWithContext(ctx, method, base+"/client/v1"+path, reader)
	if e != nil {
		return nil, e
	}
	for k, v := range headers {
		req.Header[k] = v
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	r, e := c.http.Do(req)
	if e != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, failure(port.ErrServerUnreachable)
	}
	return r, nil
}

var errorStatuses = map[port.ErrorCode]int{
	port.ErrValidationFailed: 400, port.ErrUnauthenticated: 401, "TOKEN_EXPIRED": 401,
	"PROOF_INVALID": 401, port.ErrInvalidCredentials: 401, port.ErrSessionRevoked: 401,
	port.ErrAccountDisabled: 403, port.ErrServiceExpired: 403, port.ErrDeviceLimitReached: 403,
	port.ErrDeviceDisabled: 403, port.ErrPasswordChangeRequired: 403, port.ErrRateLimited: 429,
	port.ErrInternal: 500, port.ErrServiceUnavailable: 503,
}

func decodeError(r *http.Response) error {
	var body struct {
		Error struct {
			Code    port.ErrorCode
			Details struct {
				Limit int `json:"device_limit"`
				Used  int `json:"device_count"`
			}
		}
	}
	err := json.NewDecoder(io.LimitReader(r.Body, 65536)).Decode(&body)
	code := body.Error.Code
	malformed := &port.Error{Code: port.ErrInternal, Message: fmt.Sprintf("HTTP %d (%q)", r.StatusCode, code)}
	if err != nil || errorStatuses[code] != r.StatusCode {
		return malformed
	}
	e := failure(code)
	switch code {
	case port.ErrDeviceLimitReached:
		details := body.Error.Details
		if details.Limit < 1 || details.Used < details.Limit {
			return malformed
		}
		e.DeviceLimit = &port.DeviceLimit{Limit: details.Limit, Used: details.Used}
	case port.ErrRateLimited:
		seconds, err := strconv.ParseUint(r.Header.Get("Retry-After"), 10, 31)
		if err != nil {
			return malformed
		}
		e.RetryAfter = time.Duration(seconds) * time.Second
	}
	return e
}

var staleResponse = failure(port.ErrInvalidState)

// request is entered and returned with mu held. The network operation uses
// only its captured destination and arguments. A concurrent logout or server
// selection invalidates both successful responses and protocol errors.
func (c *Client) request(ctx context.Context, method, path, token string, body any, headers http.Header, out any) (response, error) {
	gen, base := c.generation, c.server.BaseURL
	c.mu.Unlock()
	r, err := c.requestAt(ctx, base, method, path, token, body, headers, out)
	c.mu.Lock()
	if gen != c.generation {
		return r, staleResponse
	}
	return r, err
}

func (c *Client) requestAt(ctx context.Context, base, method, path, token string, body any, headers http.Header, out any) (response, error) {
	timed, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	r, e := c.send(timed, base, method, path, token, body, headers)
	if e != nil {
		if ctx.Err() == nil && timed.Err() != nil {
			e = failure(port.ErrServerUnreachable)
		}
		return response{}, e
	}
	defer r.Body.Close()
	meta := response{r.StatusCode, r.Header}
	if r.StatusCode == 304 {
		return meta, nil
	}
	if r.StatusCode < 200 || r.StatusCode >= 300 {
		return meta, decodeError(r)
	}
	if out != nil {
		raw, e := io.ReadAll(io.LimitReader(r.Body, (16<<20)+1))
		if e != nil {
			if ctx.Err() != nil {
				return meta, ctx.Err()
			}
			return meta, failure(port.ErrServerUnreachable)
		}
		if dest, ok := out.(*json.RawMessage); ok && len(raw) <= 16<<20 {
			*dest = raw
			return meta, nil
		}
		if len(raw) > 16<<20 || json.Unmarshal(raw, out) != nil {
			return meta, &port.Error{Code: port.ErrInternal, Message: fmt.Sprintf("HTTP %d malformed response", r.StatusCode)}
		}
	}
	return meta, nil
}
func (c *Client) observe(e error) {
	if !c.signed() {
		return
	}
	c.syncState.Offline = errors.Is(e, port.ErrServerUnreachable)
	c.syncState.Problem = nil
	if c.syncState.Offline {
		c.syncState.Problem = &port.Problem{Code: port.ProblemServerUnreachable}
	} else if e != nil {
		c.syncState.Problem = &port.Problem{Code: port.ProblemServerError}
	}
	c.changed()
}
func (c *Client) handle(e error) error {
	if e == staleResponse {
		return e
	}
	c.observe(e)
	switch {
	case errors.Is(e, port.ErrAccountDisabled):
		c.blockFromResponse(&port.AccountBlock{Kind: port.BlockDisabled})
	case errors.Is(e, port.ErrServiceExpired):
		c.blockFromResponse(&port.AccountBlock{Kind: port.BlockExpired, ExpiredAt: c.session.User.ExpiresAt})
	case errors.Is(e, port.ErrDeviceDisabled):
		c.end(port.ReasonDeviceDisabled, nil)
	case errors.Is(e, port.ErrSessionRevoked):
		c.end(port.ReasonRevoked, nil)
	case errors.Is(e, port.ErrUnauthenticated):
		c.end(port.ReasonExpired, nil)
	case errors.Is(e, port.ErrPasswordChangeRequired):
		u := *c.session.User
		u.MustChangePassword = true
		c.session.User = &u
		c.session.Status = port.SessionPasswordChangeRequired
		c.saveSession()
	}
	return e
}

// A 403 leaves only the current event request alive for its closing event.
func (c *Client) blockFromResponse(block *port.AccountBlock) {
	if w := c.worker; w != nil && (w.opening || c.syncState.Channel == port.ChannelEvents) {
		w.blockUntil = c.opts.Clock.Now().Add(2 * time.Second)
		// Bound the wait even while openStream is still waiting for headers.
		timer := c.opts.Clock.NewTimer(2 * time.Second)
		w.blockWait.Go(func() {
			defer timer.Stop()
			select {
			case <-timer.C():
				w.stopStream()
			case <-w.streamCtx.Done():
			}
		})
	}
	c.end("", block)
}

type rotation struct {
	done chan struct{}
	err  error
}

func (c *Client) refresh(ctx context.Context) (err error) {
	gen := c.generation
	if flight := c.rotation; flight != nil {
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			err = ctx.Err()
		case <-flight.done:
			err = flight.err
		}
		c.mu.Lock()
		if c.generation != gen && err == nil {
			return staleResponse
		}
		return err
	}
	flight := &rotation{done: make(chan struct{})}
	c.rotation = flight
	defer func() {
		flight.err = err
		close(flight.done)
		if c.rotation == flight {
			c.rotation = nil
		}
	}()

	id := c.session.DeviceID
	for attempt := 0; attempt < 2; attempt++ {
		var ch struct{ Challenge string }
		_, e := c.request(ctx, "POST", "/auth/refresh/challenge", "", map[string]string{"device_id": id}, nil, &ch)
		if e != nil {
			return c.handle(e)
		}
		msg := []byte("ainm-refresh-v1\n" + ch.Challenge + "\n" + id)
		sig := ed25519.Sign(c.key, msg)
		var next tokenPair
		_, e = c.request(ctx, "POST", "/auth/refresh", "", map[string]string{"device_id": id, "challenge": ch.Challenge, "signature": b64.EncodeToString(sig), "refresh_token": c.tokens.Refresh}, nil, &next)
		if errors.Is(e, port.ErrorCode("PROOF_INVALID")) {
			continue
		}
		if e != nil {
			return c.handle(e)
		}
		if !next.valid() {
			return c.handle(failure(port.ErrInternal))
		}
		c.record("refresh", nil)
		c.tokens = next
		if c.session.Remembered {
			if e = c.setSecret("refresh", []byte(next.Refresh)); e != nil {
				c.session.Remembered = false
				c.cacheKey = nil
				if err := c.forgetSession(); err != nil {
					return err
				}
			}
		}
		c.observe(nil)
		return nil
	}
	return c.handle(failure(port.ErrUnauthenticated))
}
func (c *Client) ensureToken(ctx context.Context) error {
	if !c.signed() {
		return failure(port.ErrNotSignedIn)
	}
	if c.tokens.Access == "" || !c.now().Add(time.Second).Before(c.tokens.Expires) {
		return c.refresh(ctx)
	}
	return nil
}
func (c *Client) authorized(ctx context.Context, method, path string, body any, h http.Header, out any) (response, error) {
	if e := c.ensureToken(ctx); e != nil {
		return response{}, e
	}
	access := c.tokens.Access
	r, e := c.request(ctx, method, path, access, body, h, out)
	if errors.Is(e, port.ErrUnauthenticated) || errors.Is(e, port.ErrorCode("TOKEN_EXPIRED")) {
		if access == c.tokens.Access {
			if e = c.refresh(ctx); e != nil {
				return r, e
			}
		}
		r, e = c.request(ctx, method, path, c.tokens.Access, body, h, out)
		if errors.Is(e, port.ErrorCode("TOKEN_EXPIRED")) {
			e = failure(port.ErrUnauthenticated)
		}
	}
	return r, c.handle(e)
}
func (c *Client) api(ctx context.Context, m, p string, b any, h http.Header, out any) error {
	_, e := c.authorized(ctx, m, p, b, h, out)
	return e
}

type rememberedSession struct {
	Server  string
	Session port.SessionState
}

func (c *Client) saveSession() error {
	if c.session.Remembered {
		return c.store.save("session", rememberedSession{c.server.BaseURL, c.session})
	}
	return nil
}
func (c *Client) Login(ctx context.Context, req port.LoginRequest) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session.Status == port.SessionBlocked && c.worker != nil {
		c.worker.stopStream()
	}
	if c.signed() || c.loggingIn {
		return failure(port.ErrInvalidState)
	}
	if c.server.Trust != port.TrustTrusted {
		return failure(port.ErrServerUntrusted)
	}
	if req.Login == "" || req.Password == "" {
		return failure(port.ErrValidationFailed)
	}
	if req.Remember && c.secrets == nil {
		return failure(port.ErrRememberUnavailable)
	}
	base, gen := c.server.BaseURL, c.generation
	c.loggingIn = true
	defer func() {
		if c.generation == gen {
			c.loggingIn = false
		}
	}()
	d := c.opts.Device
	dev := map[string]string{"install_id": c.store.InstallID, "public_key": b64.EncodeToString(c.key.Public().(ed25519.PublicKey)), "name": d.Name, "os": d.OS, "arch": d.Arch, "client_version": d.ClientVersion}
	var login struct {
		tokenPair
		DeviceID string `json:"device_id"`
		User     struct{ ID string }
	}
	_, e := c.request(ctx, "POST", "/auth/login", "", map[string]any{"login": req.Login, "password": req.Password, "remember": req.Remember, "device": dev}, nil, &login)
	accepted := false
	defer func() {
		if !accepted && login.Access != "" {
			c.mu.Unlock()
			_, _ = c.requestAt(context.WithoutCancel(ctx), base, "POST", "/auth/logout", login.Access, nil, nil, nil)
			c.mu.Lock()
		}
	}()
	if e != nil {
		return e
	}
	if !login.valid() || login.DeviceID == "" || login.User.ID == "" {
		return failure(port.ErrInternal)
	}
	var me struct {
		ID, Username string
		DisplayName  string `json:"display_name"`
		Email        *string
		Expires      *time.Time `json:"expires_at"`
		Must         bool       `json:"must_change_password"`
		Limit        int        `json:"device_limit"`
		Count        int        `json:"device_count"`
		Device       struct{ ID, Name string }
	}
	_, e = c.request(ctx, "GET", "/me", login.Access, nil, nil, &me)
	if e != nil {
		return e
	}
	if me.ID != login.User.ID || me.Device.ID != login.DeviceID || me.Username == "" || me.Device.Name == "" || me.Limit < 1 || me.Count < 1 {
		return failure(port.ErrInternal)
	}
	status := port.SessionSignedIn
	if me.Must {
		status = port.SessionPasswordChangeRequired
	}
	session := port.SessionState{Status: status, Remembered: req.Remember, DeviceID: me.Device.ID, User: &port.User{ID: me.ID, Username: me.Username, DisplayName: me.DisplayName, Email: me.Email, ExpiresAt: me.Expires, MustChangePassword: me.Must, DeviceLimit: me.Limit, DeviceCount: me.Count, DeviceName: me.Device.Name}}
	if req.Remember {
		key := make([]byte, 32)
		rand.Read(key)
		if e = c.setSecret("cache", key); e != nil {
			return e
		}
		if e = c.setSecret("refresh", []byte(login.Refresh)); e != nil {
			return errors.Join(e, c.forgetSession())
		}
		if e = c.store.save("session", rememberedSession{c.server.BaseURL, session}); e != nil {
			return errors.Join(e, c.forgetSession())
		}
		c.cacheKey = key
	}
	c.record("login", nil)
	c.session = session
	accepted = true
	c.loggingIn = false
	c.tokens = login.tokenPair
	c.generation++
	c.changed()
	return nil
}
func (c *Client) ChangePassword(ctx context.Context, current, next string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.signed() {
		return failure(port.ErrNotSignedIn)
	}
	if utf8.RuneCountInString(next) < 12 {
		return failure(port.ErrValidationFailed)
	}
	if e := c.api(ctx, "POST", "/auth/password", map[string]string{"current_password": current, "new_password": next}, nil, nil); e != nil {
		return e
	}
	u := *c.session.User
	u.MustChangePassword = false
	c.session.User = &u
	c.session.Status = port.SessionSignedIn
	c.changed()
	return c.saveSession()
}
