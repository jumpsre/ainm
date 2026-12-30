package client

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

type Hooks struct {
	LoadProbe         bool
	Apply             Apply
	Connection        func() port.ConnectionStatus
	AllocationRevoked func(string)
}
type event struct{ name, id, data string }

func readEvents(ctx context.Context, body io.ReadCloser, out chan<- event) {
	defer close(out)
	defer body.Close()
	var e event
	s := bufio.NewScanner(body)
	for s.Scan() {
		line := s.Text()
		if line == "" {
			if e.name != "" {
				select {
				case out <- e:
				case <-ctx.Done():
					return
				}
			}
			e = event{}
			continue
		}
		field, val, _ := strings.Cut(line, ":")
		val = strings.TrimPrefix(val, " ")
		switch field {
		case "id":
			e.id = val
		case "event":
			e.name = val
		case "data":
			e.data = val
		}
	}
}

// superviseStream closes a silent connection even if the sync worker is busy
// processing a configuration response. A complete event, including ping,
// starts a new idle interval.
func superviseStream(ctx context.Context, clock port.Clock, body io.ReadCloser) chan event {
	ctx, cancel := context.WithCancel(ctx)
	input := make(chan event)
	output := make(chan event, 16)
	idle := clock.NewTimer(75 * time.Second)
	go readEvents(ctx, body, input)
	go func() {
		defer close(output)
		defer cancel()
		defer body.Close()
		defer func() { idle.Stop() }()
		for {
			select {
			case <-ctx.Done():
				return
			case <-idle.C():
				return
			case e, ok := <-input:
				if !ok {
					return
				}
				idle.Stop()
				idle = clock.NewTimer(75 * time.Second)
				select {
				case output <- e:
				case <-ctx.Done():
					return
				case <-idle.C():
					return
				}
			}
		}
	}()
	return output
}

// openStream requires the caller to cancel ctx when this synchronization ends.
func (c *Client) openStream(ctx context.Context, w *syncWorker) (io.ReadCloser, error) {
	if e := c.ensureToken(ctx); e != nil {
		return nil, e
	}
	h := http.Header{"Accept": []string{"text/event-stream"}}
	if c.lastID != "" {
		h.Set("Last-Event-ID", c.lastID)
	}
	for i := 0; i < 2; i++ {
		gen, base, access := c.generation, c.server.BaseURL, c.tokens.Access
		w.opening = true
		c.mu.Unlock()
		r, e := c.send(ctx, base, "GET", "/events", access, nil, h)
		if e == nil {
			typ, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if r.StatusCode != 200 || typ != "text/event-stream" {
				e = decodeError(r)
				r.Body.Close()
			}
		}
		c.mu.Lock()
		w.opening = false
		if c.generation != gen {
			// The server may already have subscribed this request before a
			// concurrent 403. Only finishSync may consume that response.
			if e == nil && c.awaitingBlock(w, gen) {
				return r.Body, nil
			}
			if e == nil {
				r.Body.Close()
			}
			return nil, staleResponse
		}
		if e == nil {
			c.observe(nil)
			return r.Body, nil
		}
		if i == 0 && (errors.Is(e, port.ErrUnauthenticated) || errors.Is(e, port.ErrorCode("TOKEN_EXPIRED"))) {
			if access == c.tokens.Access {
				if e = c.refresh(ctx); e != nil {
					return nil, e
				}
			}
			continue
		}
		return nil, c.handle(e)
	}
	return nil, failure(port.ErrInternal)
}
func accountEvent(e event) *port.AccountBlock {
	var b port.AccountBlock
	switch e.name {
	case "account.disabled":
		b.Kind = port.BlockDisabled
	case "account.expired":
		b.Kind = port.BlockExpired
	default:
		return nil
	}
	var data struct {
		Reason    *string
		ExpiredAt *time.Time `json:"expired_at"`
	}
	if json.Unmarshal([]byte(e.data), &data) != nil {
		return nil
	}
	if b.Kind == port.BlockExpired {
		b.ExpiredAt = data.ExpiredAt
	} else {
		b.Reason = data.Reason
	}
	return &b
}

func (c *Client) onEvent(ctx context.Context, e event, h Hooks) bool {
	if n, err := strconv.ParseInt(e.id, 10, 64); err == nil && n > 0 {
		c.lastID = e.id
	}
	if block := accountEvent(e); block != nil {
		c.end("", block)
		return true
	}
	var d struct {
		Reason       *string
		AllocationID string `json:"allocation_id"`
	}
	if json.Unmarshal([]byte(e.data), &d) != nil {
		return false
	}
	switch e.name {
	case "config.changed":
		c.fetch(ctx, true, h.Apply)
	case "allocation.revoked":
		if h.AllocationRevoked != nil {
			h.AllocationRevoked(d.AllocationID)
		}
	case "session.revoked":
		reason := port.ReasonRevoked
		if d.Reason != nil {
			reason = port.EndReason(*d.Reason)
		}
		c.end(reason, nil)
		return true
	}
	return false
}
func (c *Client) heartbeat(ctx context.Context, h Hooks) {
	state := port.ConnectionStatus{State: port.StateDisconnected}
	if h.Connection != nil {
		state = h.Connection()
	}
	if state.State == port.StateDisconnecting {
		state.State = port.StateDisconnected
	}
	var id any
	if state.AllocationID != "" {
		id = state.AllocationID
	}
	c.api(ctx, "POST", "/heartbeat", map[string]any{"state": state.State, "allocation_id": id, "client_version": c.opts.Device.ClientVersion}, nil, nil)
}

type syncWorker struct {
	stopStream, stopRequests context.CancelFunc
	blockUntil               time.Time // protected by Client.mu, set only on a terminal 403
	blockWait                sync.WaitGroup
	opening                  bool
	streamCtx                context.Context
}

func (c *Client) awaitingBlock(w *syncWorker, gen uint64) bool {
	return c.worker == w && c.generation == gen+1 && c.session.Blocked != nil &&
		w.streamCtx.Err() == nil && c.opts.Clock.Now().Before(w.blockUntil)
}

// finishSync consumes only the matching closing event on the existing stream.
// first is an event selected concurrently with the request that blocked us.
func (c *Client) finishSync(ctx context.Context, w *syncWorker, gen uint64, events <-chan event, first event) {
	c.mu.Lock()
	defer func() {
		if c.worker == w {
			c.worker = nil
		}
		c.mu.Unlock()
		w.stopStream()
		// No new deadline can start after detaching the worker under mu.
		w.blockWait.Wait()
	}()
	for events != nil && c.awaitingBlock(w, gen) {
		if block := accountEvent(first); block != nil && block.Kind == c.session.Blocked.Kind {
			c.session.Blocked = block
			c.changed()
			return
		}
		c.mu.Unlock()
		select {
		case <-ctx.Done():
		case e, ok := <-events:
			first = e
			if !ok {
				events = nil
			}
		}
		c.mu.Lock()
	}
}

// RunSync services one signed-in session until cancellation or a terminal
// event. The owner cancels and joins this worker at logout/close.
func (c *Client) RunSync(ctx context.Context, h Hooks) {
	streamCtx, stopStream := context.WithCancel(ctx)
	ctx, stopRequests := context.WithCancel(streamCtx)
	defer stopRequests()
	c.mu.Lock()
	if ctx.Err() != nil || c.session.Status != port.SessionSignedIn {
		c.mu.Unlock()
		stopStream()
		return
	}
	w := &syncWorker{streamCtx: streamCtx, stopStream: stopStream, stopRequests: stopRequests}
	c.worker = w
	gen := c.generation
	c.mu.Unlock()
	var events chan event
	var first event
	defer func() { c.finishSync(streamCtx, w, gen, events, first) }()
	probeRead := false
	var pollAt, beatAt, reconnectAt, renewAfter, probeAt time.Time
	for ctx.Err() == nil {
		c.mu.Lock()
		if c.generation != gen || c.session.Status != port.SessionSignedIn {
			c.mu.Unlock()
			return
		}
		now := c.now()
		poll := time.Minute
		if c.bundle != nil {
			poll = time.Duration(c.bundle.Sync.PollSeconds) * time.Second
		}
		// Closing events are live-only. Subscribe before requesting probe
		// metadata, which can itself return ACCOUNT_DISABLED on restore.
		opened := false
		if events == nil && !now.Before(reconnectAt) {
			body, e := c.openStream(streamCtx, w)
			if e == nil {
				events = superviseStream(streamCtx, c.Clock, body)
				if c.generation != gen {
					c.mu.Unlock()
					return
				}
				c.syncState.Channel = port.ChannelEvents
				opened = true
			} else if c.generation == gen && c.signed() {
				c.syncState.Channel = port.ChannelPolling
			}
			reconnectAt = now.Add(poll)
			c.changed()
		}
		if c.generation != gen {
			c.mu.Unlock()
			return
		}
		if h.LoadProbe && (!probeRead || c.probe.EgressURL == "" || c.bundle != nil && !strings.EqualFold(c.bundle.ControlPlane.ProbeHost, c.probe.ProbeHost)) && !now.Before(probeAt) {
			probeRead = true
			c.fetchProbe(ctx)
			probeAt = now.Add(poll)
			if ctx.Err() != nil || c.generation != gen || c.session.Status != port.SessionSignedIn {
				c.mu.Unlock()
				return
			}
		}
		if opened {
			c.fetch(ctx, true, h.Apply)
			if c.generation != gen {
				c.mu.Unlock()
				return
			}
		}
		var renewAt time.Time
		if c.bundle != nil {
			poll = time.Duration(c.bundle.Sync.PollSeconds) * time.Second
			renewAt = c.bundle.LeaseExpiresAt.Add(-poll)
			if renewAt.Before(renewAfter) {
				renewAt = renewAfter
			}
		}
		renew := !renewAt.IsZero() && !now.Before(renewAt)
		if renew || (events == nil && !now.Before(pollAt)) {
			c.fetch(ctx, !renew, h.Apply)
			pollAt = now.Add(poll)
			if renew {
				renewAfter = now.Add(poll)
			}
		}
		if c.generation != gen || c.session.Status != port.SessionSignedIn {
			c.mu.Unlock()
			return
		}
		if !now.Before(beatAt) {
			c.heartbeat(ctx, h)
			beatAt = now.Add(50 * time.Second)
		} else if !now.Add(time.Second).Before(c.tokens.Expires) {
			c.refresh(ctx)
		}
		if c.generation != gen {
			c.mu.Unlock()
			return
		}
		next := beatAt
		if events == nil {
			next = earlier(next, pollAt)
			next = earlier(next, reconnectAt)
		}
		if c.bundle != nil {
			renewAt = c.bundle.LeaseExpiresAt.Add(-time.Duration(c.bundle.Sync.PollSeconds) * time.Second)
			if renewAt.Before(renewAfter) {
				renewAt = renewAfter
			}
			next = earlier(next, renewAt)
		}
		tokenAt := c.tokens.Expires.Add(-time.Second)
		if tokenAt.Before(now.Add(time.Second)) {
			tokenAt = now.Add(time.Second * 5)
		}
		next = earlier(next, tokenAt)
		delay := next.Sub(c.now())
		if delay <= 0 {
			c.mu.Unlock()
			continue
		}
		wait := c.Clock.NewTimer(delay)
		if !c.now().Before(next) {
			wait.Stop()
			c.mu.Unlock()
			continue
		}
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			wait.Stop()
			return
		case <-wait.C():
		case e, ok := <-events:
			wait.Stop()
			c.mu.Lock()
			if c.generation != gen {
				first = e
				c.mu.Unlock()
				return
			}
			if !ok {
				events = nil
				reconnectAt = c.now().Add(time.Second)
				pollAt = time.Time{}
				c.syncState.Channel = port.ChannelPolling
				c.changed()
			} else if c.onEvent(ctx, e, h) {
				c.mu.Unlock()
				return
			}
			c.mu.Unlock()
		}
	}
}
func earlier(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}
