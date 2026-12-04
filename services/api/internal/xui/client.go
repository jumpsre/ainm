// Package xui implements the read-only subset of the 3x-ui panel API.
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
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
)

var (
	ErrAuth       = errors.New("invalid panel token")
	ErrForbidden  = errors.New("insufficient token scope")
	ErrMissing    = errors.New("panel record missing")
	ErrPanel      = errors.New("panel rejected request")
	ErrResponse   = errors.New("invalid panel response")
	ErrConnection = errors.New("panel connection failed")
)

// Panel reads from a single authenticated endpoint.
type Panel struct {
	base, token string
	http        *http.Client
}

func New(base, token string) (*Panel, error) {
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.ForceQuery || strings.Contains(base, "#") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || token == "" {
		return nil, errors.New("invalid panel URL or empty token")
	}
	if !strings.HasPrefix(base, u.Scheme+"://") {
		return nil, errors.New("invalid panel URL")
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

func (p *Panel) get(ctx context.Context, path string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.base+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+p.token)

	var received atomic.Bool
	trace := &httptrace.ClientTrace{GotFirstResponseByte: func() { received.Store(true) }}
	resp, err := p.http.Do(req.WithContext(httptrace.WithClientTrace(ctx, trace)))
	if err != nil {
		var timeout net.Error
		if received.Load() && !(errors.As(err, &timeout) && timeout.Timeout()) {
			return ErrResponse
		}
		return ErrConnection
	}
	defer resp.Body.Close()
	return decode(resp.StatusCode, resp.Body, dst)
}

func decode(status int, r io.Reader, dst any) error {
	switch status {
	case http.StatusUnauthorized, http.StatusNotFound:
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
		return ErrPanel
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
	ClientStats                        []Traffic
}

func (p *Panel) Inbounds(ctx context.Context) ([]Inbound, error) {
	var v []Inbound
	err := p.get(ctx, "inbounds/list", &v)
	return v, err
}
