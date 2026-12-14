package main

import (
	"context"
	"encoding/json"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jumpsre/ainm/packages/mihomo"
)

type logEntry struct {
	Seq     uint64    `json:"seq"`
	At      time.Time `json:"at"`
	Level   string    `json:"level"`
	Message string    `json:"message"`
}
type telemetry struct {
	mu      sync.Mutex
	secrets *strings.Replacer
	logs    []logEntry
	seq     uint64
	names   []string
	traffic mihomo.Traffic
}

func redactor(allocs []mihomo.Allocation) *strings.Replacer {
	var keys []string
	for _, a := range allocs {
		c, t := a.Node.Credential, a.Node.Transport
		for _, s := range []string{c.UUID, c.Username, c.Password, t.RealityPublicKey, t.RealityShortID} {
			if s != "" {
				keys = append(keys, s)
			}
		}
	}
	// Longest first so overlapping credentials are fully masked.
	slices.SortFunc(keys, func(a, b string) int { return len(b) - len(a) })
	var pairs []string
	for _, s := range keys {
		pairs = append(pairs, s, "***")
	}
	return strings.NewReplacer(pairs...)
}

var dnsAnswer = regexp.MustCompile(`^\[DNS\] (?:cache hit )?([A-Za-z0-9.-]{1,254}) (?:\([^)]*\) )?--> `)

func normalizeName(s string) string { return strings.ToLower(strings.TrimSuffix(s, ".")) }
func (t *telemetry) record(l mihomo.Log) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if a := dnsAnswer.FindStringSubmatch(l.Message); a != nil {
		name := normalizeName(a[1])
		if i := slices.Index(t.names, name); i >= 0 {
			t.names = slices.Delete(t.names, i, i+1)
		}
		if len(t.names) == 256 {
			t.names = slices.Delete(t.names, 0, 1)
		}
		t.names = append(t.names, name)
	}
	level := strings.ToLower(l.Level)
	switch level {
	case "warn":
		level = "warning"
	case "fatal":
		level = "error"
	case "info", "warning", "error":
	default:
		return nil
	}
	message := l.Message
	for _, f := range l.Fields {
		message += " " + f.Key + "=" + f.Value
	}
	message = t.secrets.Replace(message)
	at, err := time.Parse(time.RFC3339Nano, l.Time)
	if err != nil {
		at = time.Now().UTC()
	}
	if len(t.logs) == 2000 {
		t.logs = slices.Delete(t.logs, 0, 1)
	}
	t.seq++
	t.logs = append(t.logs, logEntry{t.seq, at, level, clip(message, 1000)})
	return nil
}
func clip(s string, n int) string {
	for i := range s {
		if n == 0 {
			return s[:i]
		}
		n--
	}
	return s
}
func (t *telemetry) readLogs(after json.Number) object {
	t.mu.Lock()
	defer t.mu.Unlock()
	entries := []logEntry{}
	next := after
	cursor, ok := new(big.Int).SetString(after.String(), 10)
	if ok && cursor.IsUint64() {
		for _, e := range t.logs {
			if e.Seq > cursor.Uint64() {
				entries = append(entries, e)
				next = json.Number(strconv.FormatUint(e.Seq, 10))
				if len(entries) == 200 {
					break
				}
			}
		}
	}
	return object{"entries": entries, "next": next}
}
func (t *telemetry) seen(n string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return slices.Contains(t.names, normalizeName(n))
}
func (t *telemetry) rates() object {
	t.mu.Lock()
	defer t.mu.Unlock()
	return object{"upload": max(t.traffic.Up, 0), "download": max(t.traffic.Down, 0)}
}
func retryStream(ctx context.Context, fn func() error) {
	for ctx.Err() == nil {
		_ = fn()
		select {
		case <-ctx.Done():
			return
		case <-time.After(150 * time.Millisecond):
		}
	}
}
func (t *telemetry) subscribe(ctx context.Context, k kernel) {
	go retryStream(ctx, func() error { return k.StreamLogs(ctx, t.record) })
	go retryStream(ctx, func() error {
		return k.StreamTraffic(ctx, func(s mihomo.Traffic) error { t.mu.Lock(); t.traffic = s; t.mu.Unlock(); return nil })
	})
}
