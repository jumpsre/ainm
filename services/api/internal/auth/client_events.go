package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type subscription struct {
	user   uuid.UUID
	wake   chan struct{}
	ctx    context.Context
	cancel context.CancelFunc
}
type streamHub struct {
	ctx      context.Context
	pool     *pgxpool.Pool
	start    sync.Once
	mu       sync.Mutex
	sessions map[uuid.UUID][]*subscription
}

func newStreamHub(ctx context.Context, pool *pgxpool.Pool) *streamHub {
	if ctx == nil {
		ctx = context.Background()
	}
	return &streamHub{ctx: ctx, pool: pool, sessions: make(map[uuid.UUID][]*subscription)}
}
func (h *streamHub) subscribe(ctx context.Context, user, session uuid.UUID) (*subscription, func()) {
	ctx, cancel := context.WithCancel(ctx)
	stopShutdown := context.AfterFunc(h.ctx, cancel)
	sub := &subscription{user, make(chan struct{}, 1), ctx, cancel}
	h.mu.Lock()
	list := h.sessions[session]
	if len(list) == 5 {
		list[0].cancel()
		list = list[1:]
	}
	h.sessions[session] = append(list, sub)
	h.mu.Unlock()
	h.start.Do(func() { go h.listen() })
	return sub, func() {
		stopShutdown()
		cancel()
		h.mu.Lock()
		defer h.mu.Unlock()
		list := h.sessions[session]
		if i := slices.Index(list, sub); i >= 0 {
			list = slices.Delete(list, i, i+1)
			if len(list) == 0 {
				delete(h.sessions, session)
			} else {
				h.sessions[session] = list
			}
		}
	}
}
func (h *streamHub) signal(user uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, list := range h.sessions {
		for _, sub := range list {
			if user == uuid.Nil || sub.user == user {
				select {
				case sub.wake <- struct{}{}:
				default:
				}
			}
		}
	}
}

// Notifications are hints. After reconnecting, wake readers to cover every
// commit between the last notification and the new LISTEN registration.
func (h *streamHub) listen() {
	for h.ctx.Err() == nil {
		conn, err := pgx.ConnectConfig(h.ctx, h.pool.Config().ConnConfig)
		if err == nil {
			_, err = conn.Exec(h.ctx, "LISTEN anm_client_events")
			if err == nil {
				h.signal(uuid.Nil)
			}
			for err == nil {
				n, e := conn.WaitForNotification(h.ctx)
				err = e
				if e == nil {
					if user, e := uuid.Parse(n.Payload); e == nil {
						h.signal(user)
					}
				}
			}
			conn.Close(context.Background())
		}
		select {
		case <-h.ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func resumeID(headers []string) int64 {
	if len(headers) != 1 {
		return 0
	}
	s := headers[0]
	if len(s) == 0 || len(s) > 19 || s[0] == '0' {
		return 0
	}
	for _, b := range []byte(s) {
		if b < '0' || b > '9' {
			return 0
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func (s *ClientService) openStream(r *clientRequest) (any, error) {
	var live, cursor int64
	err := r.tx.QueryRow(r, `SELECT coalesce(max(id),0),coalesce(max(id) FILTER(WHERE id=$2),0) FROM client_events WHERE user_id=$1`,
		r.User, resumeID(r.c.Request.Header.Values("Last-Event-ID"))).Scan(&live, &cursor)
	if err != nil {
		return nil, err
	}
	if cursor == 0 {
		cursor = live
	}
	return afterCommit(func() { s.stream(r, live, cursor) }), nil
}

type clientEvent struct {
	id   int64
	name string
	data []byte
}

func (s *ClientService) batch(r *clientRequest, live, after int64) ([]clientEvent, error) {
	rows, err := s.pool.Query(r, `SELECT id,event,data FROM client_events WHERE user_id=$1 AND id>$2 AND
 (event IN ('allocation.revoked','config.changed') OR (id>$3 AND (session_id IS NULL OR session_id=$4))) ORDER BY id LIMIT 64`, r.User, after, live, r.Session)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (clientEvent, error) {
		var e clientEvent
		err := row.Scan(&e.id, &e.name, &e.data)
		return e, err
	})
}
func (s *ClientService) stream(r *clientRequest, live, cursor int64) {
	sub, remove := s.streams.subscribe(r.Context, r.User, r.Session)
	defer remove()
	r.Context = sub.ctx
	// Gin's Flush method discards write errors. Flush the underlying HTTP
	// writer after Gin has committed its headers.
	var writer http.ResponseWriter = r.c.Writer
	if wrapped, ok := writer.(interface{ Unwrap() http.ResponseWriter }); ok {
		writer = wrapped.Unwrap()
	}
	controller := http.NewResponseController(writer)
	write := func(frame string) bool {
		select {
		case <-r.Done():
			return false
		default:
		}
		if err := controller.SetWriteDeadline(time.Now().Add(30 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return false
		}
		r.c.Writer.WriteHeaderNow()
		if frame != "" {
			if _, err := r.c.Writer.WriteString(frame); err != nil {
				return false
			}
		}
		return controller.Flush() == nil
	}
	r.c.Header("Content-Type", "text/event-stream")
	r.c.Status(200)
	if !write("") {
		return
	}
	interval := s.settings.PingInterval
	if interval <= 0 || interval > 30*time.Second {
		interval = 30 * time.Second
	}
	ping := time.NewTicker(interval)
	defer ping.Stop()
	for {
		// Read expiry first: a concurrent revocation after this query must still
		// be drained from the outbox before closing.
		var expiry time.Time
		if err := s.pool.QueryRow(r, "SELECT expires_at FROM user_sessions WHERE id=$1", r.Session).Scan(&expiry); err != nil {
			return
		}
		batch, err := s.batch(r, live, cursor)
		if err != nil {
			return
		}
		for _, e := range batch {
			var compact bytes.Buffer
			if err = json.Compact(&compact, e.data); err != nil || !write(fmt.Sprintf("id: %d\nevent: %s\ndata: %s\n\n", e.id, e.name, compact.Bytes())) {
				return
			}
			cursor = e.id
			if e.name == "session.revoked" || e.name == "account.disabled" || e.name == "account.expired" {
				return
			}
		}
		if len(batch) == 64 {
			select {
			case <-ping.C:
				if !write("event: ping\ndata: {}\n\n") {
					return
				}
			default:
			}
			continue
		}
		remaining := expiry.Sub(s.now())
		if remaining <= 0 {
			return
		}
		timer := time.NewTimer(remaining)
		select {
		case <-r.Done():
			timer.Stop()
			return
		case <-sub.wake:
		case <-timer.C:
		case <-ping.C:
			if !write("event: ping\ndata: {}\n\n") {
				timer.Stop()
				return
			}
		}
		timer.Stop()
	}
}
