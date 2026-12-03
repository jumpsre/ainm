package xui

import (
	"context"
	"errors"
	"net/url"
	"regexp"
)

// Account describes one platform allocation. SubID stays stable across retries.
type Account struct {
	Email      string `json:"email"`
	UUID       string `json:"uuid,omitempty"`
	Password   string `json:"password,omitempty"`
	SubID      string `json:"subId"`
	Enable     bool   `json:"enable"`
	ExpiryTime int64  `json:"expiryTime"`
	TotalGB    int64  `json:"totalGB"` // Panel uses bytes despite the field name.
}
type Record struct {
	Client     Account
	InboundIDs []int
}

var managed = regexp.MustCompile(`^anm-[A-Za-z0-9_-]+$`)

func (p *Panel) Account(ctx context.Context, email string) (Record, error) {
	var got Record
	if !managed.MatchString(email) {
		return got, errors.New("invalid allocation email")
	}
	err := p.get(ctx, "clients/get/"+url.PathEscape(email), &got)
	if err == nil && got.Client.Email != email {
		return got, ErrMismatch
	}
	return got, err
}
