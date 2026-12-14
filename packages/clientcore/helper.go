package clientcore

import (
	"context"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// The helper and TUN mode (docs/plan/M4b-plan.md 4.4). Placeholders until
// M4b-CC implements them: the helper is unsupported everywhere for now.

func (c *core) SetConnectionMode(ctx context.Context, mode port.ConnectionMode) error {
	_, end, err := c.begin(ctx)
	if err != nil {
		return err
	}
	defer end()
	if mode == port.ModeSystemProxy {
		return nil
	}
	return &port.Error{Code: port.ErrInvalidState, Message: "TUN mode is not available yet"}
}

func (c *core) InstallHelper(ctx context.Context) error {
	_, end, err := c.begin(ctx)
	if err != nil {
		return err
	}
	defer end()
	return &port.Error{Code: port.ErrInvalidState, Message: "the helper is not available yet"}
}

func (c *core) UninstallHelper(ctx context.Context) error {
	_, end, err := c.begin(ctx)
	if err != nil {
		return err
	}
	defer end()
	return &port.Error{Code: port.ErrInvalidState, Message: "the helper is not available yet"}
}
