package xui

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
)

type Traffic struct {
	Email    string
	Up, Down int64
	Enable   bool
}

func (p *Panel) Traffic(ctx context.Context, email string) (Traffic, error) {
	var v Traffic
	if !managed.MatchString(email) {
		return v, errors.New("invalid allocation email")
	}
	err := p.call(ctx, "GET", "clients/traffic/"+url.PathEscape(email), nil, &v)
	if err == nil && v.Email != email {
		return v, ErrMismatch
	}
	return v, err
}
func (p *Panel) Status(ctx context.Context) (json.RawMessage, error) {
	var v json.RawMessage
	err := p.call(ctx, "GET", "server/status", nil, &v)
	return v, err
}
