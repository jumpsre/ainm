package xui

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"slices"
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
	err := p.call(ctx, "GET", "clients/get/"+url.PathEscape(email), nil, &got)
	if err == nil && got.Client.Email != email {
		return got, ErrMismatch
	}
	return got, err
}

func (a Account) payload() map[string]any {
	body := map[string]any{"email": a.Email, "subId": a.SubID, "enable": a.Enable, "expiryTime": a.ExpiryTime, "totalGB": a.TotalGB}
	if a.UUID != "" {
		body["id"] = a.UUID
	}
	if a.Password != "" {
		body["password"] = a.Password
	}
	return body
}
func (a Account) matches(got Record, id int) bool {
	c := got.Client
	return c.Email == a.Email && c.SubID == a.SubID &&
		c.Enable == a.Enable && c.ExpiryTime == a.ExpiryTime && c.TotalGB == a.TotalGB &&
		(a.UUID == "" || a.UUID == c.UUID) && (a.Password == "" || a.Password == c.Password) &&
		slices.Equal(got.InboundIDs, []int{id})
}
func (a Account) valid(id int) bool {
	return managed.MatchString(a.Email) && a.SubID != "" && (a.UUID != "" || a.Password != "") && id > 0
}
func (p *Panel) Create(ctx context.Context, id int, a Account) error {
	p.writes.Lock()
	defer p.writes.Unlock()
	if !a.valid(id) {
		return errors.New("invalid allocation")
	}
	got, err := p.Account(ctx, a.Email)
	if err == nil {
		if a.matches(got, id) {
			return nil
		}
		return ErrMismatch
	}
	if !errors.Is(err, ErrMissing) {
		return err
	}
	err = p.call(ctx, "POST", "clients/add", map[string]any{"client": a.payload(), "inboundIds": []int{id}}, nil)
	if err != nil {
		return err
	}
	return p.verify(ctx, id, a)
}
func (p *Panel) Update(ctx context.Context, id int, a Account) error {
	p.writes.Lock()
	defer p.writes.Unlock()
	if !a.valid(id) {
		return errors.New("invalid allocation")
	}
	got, err := p.Account(ctx, a.Email)
	if err != nil {
		return err
	}
	if !slices.Equal(got.InboundIDs, []int{id}) {
		return ErrMismatch
	}
	if a.matches(got, id) {
		return nil
	}
	if err := p.call(ctx, "POST", "clients/update/"+a.Email, a.payload(), nil); err != nil {
		return err
	}
	return p.verify(ctx, id, a)
}
func (p *Panel) verify(ctx context.Context, id int, a Account) error {
	got, err := p.Account(ctx, a.Email)
	if err != nil {
		return err
	}
	if !a.matches(got, id) {
		return ErrMismatch
	}
	return nil
}
func (p *Panel) Delete(ctx context.Context, email string) error {
	p.writes.Lock()
	defer p.writes.Unlock()
	_, err := p.Account(ctx, email)
	if errors.Is(err, ErrMissing) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = p.call(ctx, "POST", "clients/del/"+email, nil, nil); err != nil {
		return err
	}
	_, err = p.Account(ctx, email)
	if errors.Is(err, ErrMissing) {
		return nil
	}
	if err != nil {
		return err
	}
	return ErrMismatch
}
