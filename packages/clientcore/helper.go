package clientcore

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
	"github.com/jumpsre/ainm/packages/clientcore/internal/client"
)

func (c *core) SetConnectionMode(ctx context.Context, mode port.ConnectionMode) error {
	ctx, end, err := c.begin(ctx)
	if err != nil {
		return err
	}
	defer end()
	a, b, err := c.prepareModeSwitch(ctx, mode)
	if err != nil || a == nil {
		return err
	}
	err = c.runConnect(ctx, a, b)
	if errors.Is(err, port.ErrConnectFailed) {
		return nil
	}
	return err
}

func (c *core) prepareModeSwitch(ctx context.Context, mode port.ConnectionMode) (*attempt, *client.Bundle, error) {
	c.modeMu.Lock()
	defer c.modeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if mode != port.ModeSystemProxy && mode != port.ModeTUN {
		return nil, nil, fail(port.ErrValidationFailed)
	}
	if mode == port.ModeTUN && c.helper == nil {
		return nil, nil, fail(port.ErrInvalidState)
	}
	c.mu.Lock()
	retryTUN := mode == port.ModeTUN && c.s.ActiveMode == port.ModeSystemProxy && c.s.Helper.State == port.HelperReady
	if c.s.ConnectionMode == mode && !retryTUN {
		c.mu.Unlock()
		return nil, nil, nil
	}
	if err := c.store.SetConnectionMode(mode); err != nil {
		c.mu.Unlock()
		return nil, nil, public(err)
	}
	c.s.ConnectionMode = mode
	live := c.active != nil && c.s.Connection.State != port.StateDisconnecting
	id := c.s.Connection.AllocationID
	if c.s.Helper.Problem != nil && (c.s.Helper.Problem.Code == port.ProblemHelperUnavailable || c.s.Helper.Problem.Code == port.ProblemTUNFailed) {
		c.s.Helper.Problem = nil
	}
	c.changed()
	c.mu.Unlock()
	if !live {
		return nil, nil, nil
	}
	if err := c.Disconnect(ctx); err != nil {
		return nil, nil, err
	}
	return c.admit(id)
}

func pkexec(ctx context.Context, argv []string) error {
	err := exec.CommandContext(ctx, "pkexec", argv...).Run()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 126 {
		return fail(port.ErrHelperCancelled)
	}
	return err
}

func (c *core) InstallHelper(ctx context.Context) error   { return c.changeHelper(ctx, true) }
func (c *core) UninstallHelper(ctx context.Context) error { return c.changeHelper(ctx, false) }

func (c *core) changeHelper(ctx context.Context, install bool) error {
	ctx, end, err := c.begin(ctx)
	if err != nil {
		return err
	}
	defer end()
	c.modeMu.Lock()
	defer c.modeMu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if c.helper == nil {
		return fail(port.ErrInvalidState)
	}
	h := c.opts.Helper
	argv := []string{installedHelper, "uninstall"}
	problem, want := port.ProblemHelperUninstall, port.HelperNotInstalled
	var resume func()
	if install {
		argv = []string{h.Path, "install", "--user", strconv.Itoa(os.Getuid()), "--sha256", h.SHA256}
		problem, want = port.ProblemHelperInstall, port.HelperReady
	} else {
		resume, err = c.disconnectForRemoval(ctx)
		if err != nil {
			return err
		}
	}
	elevate := h.Elevate
	if elevate == nil {
		elevate = pkexec
	}
	err = elevate(ctx, argv)
	if errors.Is(err, port.ErrHelperCancelled) {
		if resume != nil && ctx.Err() == nil {
			resume()
		}
		return fail(port.ErrHelperCancelled)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	state, _ := c.helper.status(wait, h.Version)
	for err == nil && install && state.State != want && wait.Err() == nil {
		select {
		case <-wait.Done():
		case <-time.After(100 * time.Millisecond):
			state, _ = c.helper.status(wait, h.Version)
		}
	}
	if err != nil {
		detail := "administrator command failed"
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			detail = fmt.Sprintf("administrator command exited with status %d", exit.ExitCode())
		}
		state.Problem = &port.Problem{Code: problem, Detail: detail}
	} else if state.State != want {
		state.Problem = &port.Problem{Code: problem, Detail: "unexpected service status after administrator command"}
	}
	c.mu.Lock()
	c.s.Helper = state
	if state.Problem == nil && c.s.ConnectionMode == port.ModeTUN && c.s.ActiveMode == port.ModeSystemProxy {
		c.s.Helper.Problem = reason(port.ProblemHelperUnavailable)
	}
	c.changed()
	c.mu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if state.Problem != nil {
		return fail(port.ErrHelperFailed)
	}
	return nil
}

// Removal must stop the TUN before invoking the administrator command. If
// approval is dismissed, restore the connection unless the user disconnected
// or changed sessions while the prompt was open. The caller holds modeMu.
func (c *core) disconnectForRemoval(ctx context.Context) (func(), error) {
	c.mu.Lock()
	a := c.active
	tun := a != nil && (c.s.ActiveMode == port.ModeTUN || c.s.ActiveMode == "" && c.s.ConnectionMode == port.ModeTUN)
	id := c.s.Connection.AllocationID
	generation, disconnect := c.generation, c.disconnects+1
	c.mu.Unlock()
	if !tun {
		return nil, nil
	}
	if err := c.Disconnect(ctx); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		c.mu.Lock()
		c.s.Helper.Problem = &port.Problem{Code: port.ProblemHelperUninstall, Detail: "could not stop the tunnel before removing the service"}
		c.changed()
		c.mu.Unlock()
		return nil, fail(port.ErrHelperFailed)
	}
	return func() {
		c.mu.Lock()
		resume := !c.closed && generation == c.generation && disconnect == c.disconnects && c.s.Config.Selected == id
		c.mu.Unlock()
		if !resume {
			return
		}
		a, b, err := c.admit(id)
		if err != nil || a == nil {
			return
		}
		c.mu.Lock()
		if disconnect != c.disconnects || generation != c.generation {
			a.cancel()
		}
		c.mu.Unlock()
		_ = c.runConnect(ctx, a, b)
	}, nil
}
