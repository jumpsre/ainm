// Package xui exposes the panel connector to the independent backend checks.
package xui

import "github.com/jumpsre/ainm/services/api/internal/xui"

type Panel = xui.Panel
type Account = xui.Account

var (
	ErrMissing   = xui.ErrMissing
	ErrAuth      = xui.ErrAuth
	ErrForbidden = xui.ErrForbidden
	ErrPanel     = xui.ErrPanel
	ErrResponse  = xui.ErrResponse
	ErrMismatch  = xui.ErrMismatch
)

func New(base, token string) (*Panel, error) { return xui.New(base, token) }
