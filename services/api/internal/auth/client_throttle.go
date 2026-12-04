package auth

import (
	"sync"
	"time"
)

type quotaWindow struct {
	count int
	end   time.Time
}
type requestQuota struct {
	mu      sync.Mutex
	windows map[string]quotaWindow
	sweep   time.Time
}

// Limit public challenge storage and proof verification per source.
func (q *requestQuota) allow(key string, now time.Time) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.windows == nil {
		q.windows = make(map[string]quotaWindow)
	}
	if !now.Before(q.sweep) {
		for k, w := range q.windows {
			if !now.Before(w.end) {
				delete(q.windows, k)
			}
		}
		q.sweep = now.Add(time.Minute)
	}
	w := q.windows[key]
	if !now.Before(w.end) {
		w = quotaWindow{end: now.Add(time.Second)}
	}
	if w.count >= 32 {
		return false
	}
	w.count++
	q.windows[key] = w
	return true
}
