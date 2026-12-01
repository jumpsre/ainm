package main

import "time"

// connState is the connection state the console shows. In this feasibility
// build the transitions are driven by a local timer and nothing else: no
// kernel is started and no connection is made. The interface says so.
type connState int

const (
	stateDisconnected connState = iota
	stateConnecting
	stateConnected
	stateDisconnecting
)

const (
	demoConnectDelay    = 1200 * time.Millisecond
	demoDisconnectDelay = 600 * time.Millisecond
)

// demoMachine is the demonstration state machine.
type demoMachine struct {
	state    connState
	deadline time.Time // when a transitional state ends
	since    time.Time // when the connected state began
}

// press is the main button: connect, cancel a connection attempt, or disconnect.
func (m *demoMachine) press(now time.Time) {
	switch m.state {
	case stateDisconnected:
		m.state, m.deadline = stateConnecting, now.Add(demoConnectDelay)
	case stateConnecting:
		m.state = stateDisconnected
	case stateConnected:
		m.state, m.deadline = stateDisconnecting, now.Add(demoDisconnectDelay)
	}
}

// advance completes a transitional state whose time has come. It is
// idempotent, so the view may call it on every build.
func (m *demoMachine) advance(now time.Time) {
	switch {
	case m.state == stateConnecting && !now.Before(m.deadline):
		m.state, m.since = stateConnected, m.deadline
	case m.state == stateDisconnecting && !now.Before(m.deadline):
		m.state = stateDisconnected
	}
}

// pending is how long until the current transitional state ends, or 0.
func (m *demoMachine) pending(now time.Time) time.Duration {
	if m.state == stateConnecting || m.state == stateDisconnecting {
		if d := m.deadline.Sub(now); d > 0 {
			return d
		}
	}
	return 0
}

func (s connState) messageKey() string {
	return [...]string{"state.disconnected", "state.connecting", "state.connected", "state.disconnecting"}[s]
}

func (s connState) actionKey() string {
	return [...]string{"action.connect", "action.cancel", "action.disconnect", "action.wait"}[s]
}
