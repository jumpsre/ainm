// Package xui implements the M0 subset of the 3x-ui panel API.
package xui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

var (
	ErrAuth      = errors.New("invalid panel token")
	ErrForbidden = errors.New("insufficient token scope")
	ErrMissing   = errors.New("panel record missing")
	ErrPanel     = errors.New("panel rejected request")
	ErrResponse  = errors.New("invalid panel response")
	ErrMismatch  = errors.New("panel readback differs from requested state")
)

// Panel serializes writes. Share one instance per managed panel.
type Panel struct {
	base, token string
	http        *http.Client
	writes      sync.Mutex
}

func New(base, token string) (*Panel, error) {
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || token == "" {
		return nil, errors.New("invalid panel URL or empty token")
	}
	if u.Scheme == "http" && !net.ParseIP(u.Hostname()).IsLoopback() && u.Hostname() != "localhost" {
		return nil, errors.New("remote panel requires HTTPS")
	}
	return &Panel{
		base:  strings.TrimRight(base, "/") + "/panel/api/",
		token: token,
		http:  &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

func (p *Panel) call(ctx context.Context, method, path string, body, dst any) error {
	var r io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, p.base+path, r)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+p.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := p.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return decode(resp.StatusCode, resp.Body, dst)
}

func decode(status int, r io.Reader, dst any) error {
	switch status {
	case 401:
		return ErrAuth
	case 403:
		return ErrForbidden
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("%w: HTTP %d", ErrPanel, status)
	}
	const limit = 32 << 20
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return err
	}
	var env struct {
		Success *bool
		Msg     string
		Obj     json.RawMessage
	}
	if len(data) > limit || json.Unmarshal(data, &env) != nil || env.Success == nil {
		return ErrResponse
	}
	if !*env.Success {
		if env.Msg == "record not found" || strings.HasSuffix(env.Msg, " (record not found)") {
			return ErrMissing
		}
		return fmt.Errorf("%w: %s", ErrPanel, env.Msg)
	}
	if dst != nil {
		if len(env.Obj) == 0 || bytes.Equal(env.Obj, []byte("null")) {
			return ErrResponse
		}
		if err := json.Unmarshal(env.Obj, dst); err != nil {
			return fmt.Errorf("%w: %v", ErrResponse, err)
		}
	}
	return nil
}

// Object decodes both string-encoded settings and native JSON objects.
type Object map[string]json.RawMessage

func (o *Object) UnmarshalJSON(b []byte) error {
	if len(b) > 0 && b[0] == '"' {
		var encoded string
		if err := json.Unmarshal(b, &encoded); err != nil {
			return err
		}
		if encoded == "" {
			*o = nil
			return nil
		}
		b = []byte(encoded)
	}
	return json.Unmarshal(b, (*map[string]json.RawMessage)(o))
}

type Inbound struct {
	ID                                 int
	Remark, Tag, Listen, Protocol      string
	Port                               int
	Enable                             bool
	Settings, StreamSettings, Sniffing Object
}

func (p *Panel) Inbounds(ctx context.Context) ([]Inbound, error) {
	var v []Inbound
	err := p.call(ctx, "GET", "inbounds/list", nil, &v)
	return v, err
}
func (p *Panel) Inbound(ctx context.Context, id int) (Inbound, error) {
	var v Inbound
	err := p.call(ctx, "GET", fmt.Sprintf("inbounds/get/%d", id), nil, &v)
	return v, err
}
func (p *Panel) SetEnable(ctx context.Context, id int, on bool) error {
	p.writes.Lock()
	defer p.writes.Unlock()
	err := p.call(ctx, "POST", fmt.Sprintf("inbounds/setEnable/%d", id), map[string]bool{"enable": on}, nil)
	if err != nil {
		return err
	}
	got, err := p.Inbound(ctx, id)
	if err != nil {
		return err
	}
	if got.ID != id || got.Enable != on {
		return ErrMismatch
	}
	return nil
}
