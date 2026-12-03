package xui

import (
	"context"
	"encoding/json"
)

type Traffic struct {
	Email    string
	Up, Down int64
	Enable   bool
}

func (p *Panel) Status(ctx context.Context) (json.RawMessage, error) {
	var v json.RawMessage
	err := p.get(ctx, "server/status", &v)
	return v, err
}
