package clientcore

import (
	"context"
	"slices"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/diagnostics"
	"github.com/jumpsre/ainm/packages/mihomo"
)

// kernelBackend owns one running kernel for the lifetime of a connection.
type kernelBackend interface {
	diagnostics.Backend
	Stop() error
	reload(context.Context, mihomo.Config, string) error
	Select(context.Context, string) error
	Delay(context.Context, string, string, time.Duration) (time.Duration, error)
	StreamTraffic(context.Context, func(mihomo.Traffic) error) error
	closeConnections(context.Context) error
	checkReachability(context.Context, string, string) *port.Problem
}

type systemKernel struct{ *mihomo.Manager }

func (m *systemKernel) reload(ctx context.Context, cfg mihomo.Config, _ string) error {
	return m.Reload(ctx, cfg)
}
func (m *systemKernel) checkReachability(ctx context.Context, _, host string) *port.Problem {
	return establish(ctx, m.MixedAddress(), host)
}
func (m *systemKernel) closeConnections(ctx context.Context) error {
	list, e := m.Connections(ctx)
	if e != nil {
		return e
	}
	for _, v := range list {
		if e = m.CloseConnection(ctx, v.ID); e != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// A connection can finish normally between listing it and DELETE.
			remaining, err := m.Connections(ctx)
			if err != nil {
				return err
			}
			if slices.ContainsFunc(remaining, func(candidate mihomo.Connection) bool { return candidate.ID == v.ID }) {
				return e
			}
		}
	}
	return nil
}
