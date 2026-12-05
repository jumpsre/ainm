package view

import (
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// Recall is what the interface remembers between snapshots in this run:
// the facts a single snapshot cannot tell. It is a value; Remember returns
// the next one.
type Recall struct {
	// Labels are the allocation names seen in this run, by ID.
	Labels map[string]string
	// InUse is the allocation the previous snapshot used or had selected,
	// and InUseLive whether it was connected or reconnecting through it.
	InUse     string
	InUseLive bool
	// Revoked is the allocation of the latest revocation (config_invalid
	// with allocation_revoked), its name when it was known ("" otherwise)
	// and whether the client was connected through it then.
	Revoked      string
	RevokedLabel string
	RevokedLive  bool
	// StepStarts is when each connecting step was first seen in the current
	// connection attempt (absent for steps not reached); StepsOf is that
	// attempt's ConnectionStatus.Since.
	StepStarts map[port.ConnectStep]time.Time
	StepsOf    time.Time
	// Dismissed are the banners the user closed with "知道了"; a banner
	// leaves the set once its condition is gone, so it shows again when the
	// condition comes back.
	Dismissed map[string]bool
}

// Remember returns the recall after s.
func Remember(r Recall, s port.Snapshot) Recall {
	next := Recall{
		Labels:     map[string]string{},
		StepStarts: map[port.ConnectStep]time.Time{},
		Dismissed:  map[string]bool{},
	}
	for id, l := range r.Labels {
		next.Labels[id] = l
	}
	for _, a := range s.Config.Allocations {
		next.Labels[a.ID] = a.Label
	}

	c := s.Connection
	revoked := c.State == port.StateConfigInvalid && c.Problem != nil && c.Problem.Code == port.ProblemAllocationRevoked
	switch {
	case revoked && r.Revoked == "" && r.InUse != "":
		next.Revoked, next.RevokedLabel, next.RevokedLive = r.InUse, next.Labels[r.InUse], r.InUseLive
	case revoked:
		next.Revoked, next.RevokedLabel, next.RevokedLive = r.Revoked, r.RevokedLabel, r.RevokedLive
	}

	switch {
	case c.AllocationID != "":
		next.InUse = c.AllocationID
		next.InUseLive = c.State == port.StateConnected || c.State == port.StateReconnecting
	case s.Config.Selected != "":
		next.InUse = s.Config.Selected
	case !revoked:
		next.InUse = r.InUse
	}

	if c.State == port.StateConnecting {
		next.StepsOf = c.Since
		if r.StepsOf.Equal(c.Since) {
			for k, v := range r.StepStarts {
				next.StepStarts[k] = v
			}
		}
		if _, ok := next.StepStarts[c.Step]; !ok && c.Step != "" {
			next.StepStarts[c.Step] = s.At
		}
	}

	active := map[string]bool{}
	for _, b := range Banners(s, next) {
		active[b.ID] = true
	}
	for id := range r.Dismissed {
		if active[id] {
			next.Dismissed[id] = true
		}
	}
	return next
}

// Dismiss returns the recall with banner id closed.
func Dismiss(r Recall, id string) Recall {
	next := r
	next.Dismissed = map[string]bool{id: true}
	for k := range r.Dismissed {
		next.Dismissed[k] = true
	}
	return next
}
