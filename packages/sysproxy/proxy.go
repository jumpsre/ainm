package sysproxy

import (
	"context"
	"errors"
	"fmt"
	"log"
	"maps"
	"os/exec"
	"strings"
	"time"
)

var (
	ErrUnsupported   = errors.New("system proxy backend unsupported")
	ErrChanged       = errors.New("system proxy was changed externally")
	errMissing       = errors.New("recorded network service is gone")
	errAuthenticated = errors.New("network service uses proxy authentication")
)

// Value stores the effective value and whether it was explicitly set.
type Value struct {
	Set  bool   `json:"set"`
	Text string `json:"text"`
}
type Settings map[string]Value

func value(s string) Value { return Value{true, s} }

// Record is one ownership unit. Persist all records before calling Apply.
// Target identifies a macOS service or the original KDE configuration file.
type Record struct {
	Backend  string   `json:"backend"`
	Target   string   `json:"target,omitempty"`
	Original Settings `json:"original"`
	Written  Settings `json:"written"`
}

type Manager struct{ backend string }

func New() *Manager                { return &Manager{backend: detectBackend()} }
func (m *Manager) Supported() bool { return m.backend != "" }

type driver interface {
	targets(context.Context) ([]string, error)
	read(context.Context, string) (Settings, error)
	write(context.Context, string, Settings, Settings) error // current, selected changes
}
type singleTarget struct{}

func (singleTarget) targets(context.Context) ([]string, error) { return []string{""}, nil }

func (m *Manager) Prepare(ctx context.Context, port int, hosts []string) ([]Record, error) {
	if port < 1 || port > 65535 {
		return nil, errors.New("invalid mixed port")
	}
	d, err := backendFor(m.backend)
	if err != nil {
		return nil, err
	}
	targets, err := d.targets(ctx)
	if err != nil {
		return nil, err
	}
	wanted := desired(m.backend, port, hosts)
	var records []Record
	for _, target := range targets {
		original, err := d.read(ctx, target)
		if errors.Is(err, errAuthenticated) {
			log.Print("sysproxy: skipping network service with proxy authentication")
			continue
		}
		if err != nil {
			return nil, err
		}
		written := maps.Clone(wanted)
		// Keep an explicitly empty PAC URL as reported by WinINet.
		if m.backend == "wininet" && original["pac"].Text == "" {
			written["pac"] = original["pac"]
		}
		records = append(records, Record{m.backend, target, original, written})
	}
	if len(records) == 0 {
		return nil, errors.New("no eligible network service")
	}
	return records, nil
}

type Status string

const (
	Applied  Status = "applied"
	Mixed    Status = "mixed"
	Original Status = "original"
	Changed  Status = "changed"
	Missing  Status = "missing"
	Restored Status = "restored"
)

// For disabled macOS protocols without a previous server, networksetup
// can restore the disabled state but cannot clear the stored host or port.
func (r Record) unclearableEndpoint(key string) bool {
	protocol, field, ok := strings.Cut(key, ".")
	return r.Backend == "networksetup" && ok && (field == "host" || field == "port") &&
		r.Original[protocol+".enabled"] == value("off") && r.Original[protocol+".host"] == value("")
}

// An originally empty endpoint counts as original only while disabled.
func (r Record) matchesOriginal(now Settings, key string) bool {
	current, ok := now[key]
	if !ok {
		return false
	}
	if r.unclearableEndpoint(key) {
		protocol, _, _ := strings.Cut(key, ".")
		return now[protocol+".enabled"] == value("off")
	}
	return current == r.Original[key]
}

func (r Record) inspect(ctx context.Context, rollback bool) (driver, Settings, Status, error) {
	d, err := backendFor(r.Backend)
	if err != nil {
		return nil, nil, "", err
	}
	var now Settings
	if rb, ok := d.(interface {
		rollbackSnapshot(context.Context, Record) (driver, Settings, error)
	}); rollback && ok {
		d, now, err = rb.rollbackSnapshot(ctx, r)
	} else {
		now, err = d.read(ctx, r.Target)
	}
	if errors.Is(err, errMissing) {
		return d, nil, Missing, nil
	}
	if errors.Is(err, errAuthenticated) {
		return d, nil, Changed, nil
	}
	if err != nil {
		return d, nil, "", err
	}
	status, err := r.ownership(now)
	return d, now, status, err
}

func (r Record) ownership(now Settings) (Status, error) {
	if len(now) != len(r.Original) || len(now) != len(r.Written) {
		return "", errors.New("incomplete proxy record")
	}
	original, applied := true, true
	for k, v := range now {
		_, ok := r.Original[k]
		want, exists := r.Written[k]
		if !ok || !exists {
			return "", errors.New("invalid proxy record keys")
		}
		matchesOld := r.matchesOriginal(now, k)
		if !matchesOld && v != want {
			return Changed, nil
		}
		original = original && matchesOld
		applied = applied && v == want
	}
	switch {
	case original:
		return Original, nil
	case applied:
		return Applied, nil
	default:
		return Mixed, nil
	}
}

// Check reads a persisted record using its backend, independently of New.
func Check(ctx context.Context, r Record) (Status, error) {
	_, _, s, err := r.inspect(ctx, false)
	return s, err
}

func writeVerified(ctx context.Context, d driver, r Record, now, target Settings, restoring bool) error {
	changes := Settings{}
	for k, v := range target {
		if now[k] != v && !(restoring && r.unclearableEndpoint(k)) {
			changes[k] = v
		}
	}
	if len(changes) == 0 {
		return nil
	}
	if err := d.write(ctx, r.Target, now, changes); err != nil {
		return err
	}
	after, err := d.read(ctx, r.Target)
	if err != nil {
		return err
	}
	for k, v := range target {
		got, ok := after[k]
		matches := ok && got == v
		if restoring {
			matches = r.matchesOriginal(after, k)
		}
		if !matches {
			return fmt.Errorf("%s: read-back mismatch at %s", r.Backend, k)
		}
	}
	return nil
}

// Restore returns Changed or Missing without touching that record. On error
// keep the record for retry. Original means no writes were necessary.
func Restore(ctx context.Context, r Record) (Status, error) {
	return restore(ctx, r, false)
}

func restore(ctx context.Context, r Record, rollback bool) (Status, error) {
	d, now, s, err := r.inspect(ctx, rollback)
	if s == Missing {
		log.Print("sysproxy: skipping missing network service")
	}
	if err != nil || s == Original || s == Changed || s == Missing {
		return s, err
	}
	if err := writeVerified(ctx, d, r, now, r.Original, true); err != nil {
		return "", err
	}
	return Restored, nil
}

// ApplyError distinguishes a failed write from an incomplete rollback.
type ApplyError struct{ Cause, Rollback error }

func (e *ApplyError) Error() string {
	if e.Rollback != nil {
		return fmt.Sprintf("apply failed (%v), rollback incomplete (%v)", e.Cause, e.Rollback)
	}
	return fmt.Sprintf("apply failed (%v), rollback complete", e.Cause)
}
func (e *ApplyError) Unwrap() error { return e.Cause }

func Apply(ctx context.Context, records []Record) error {
	var attempted []Record
	for _, r := range records {
		d, now, s, err := r.inspect(ctx, false)
		switch {
		case err != nil:
		case s == Changed:
			err = ErrChanged
		case s == Missing:
			err = errMissing
		default:
			attempted = append(attempted, r)
			err = writeVerified(ctx, d, r, now, r.Written, false)
		}
		if err == nil {
			continue
		}
		failure := &ApplyError{Cause: err}
		for i := len(attempted) - 1; i >= 0; i-- {
			s, e := restore(context.WithoutCancel(ctx), attempted[i], true)
			if s == Changed {
				e = ErrChanged
			}
			failure.Rollback = errors.Join(failure.Rollback, e)
		}
		return failure
	}
	return nil
}

// Tool arguments and output may contain previously configured proxy values.
func command(ctx context.Context, name string, args ...string) (string, error) {
	return commandWith(ctx, name, nil, args...)
}

func commandWith(ctx context.Context, name string, configure func(*exec.Cmd), args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	if configure != nil {
		configure(cmd)
	}
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", fmt.Errorf("%s: %w", name, ctx.Err())
	}
	if err != nil {
		return "", fmt.Errorf("%s: %w", name, err)
	}
	return strings.TrimSuffix(strings.TrimSuffix(string(out), "\n"), "\r"), nil
}
