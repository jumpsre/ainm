// Package client implements the management-plane side of the desktop core.
package client

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jumpsre/ainm/apps/desktop/port"
	_ "modernc.org/sqlite"
)

type Store struct {
	*sql.DB
	InstallID string
}

// SQLiteURI quotes path characters that SQLite otherwise treats as DSN options.
func SQLiteURI(path string) string {
	if !filepath.IsAbs(path) {
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
	}
	path = filepath.ToSlash(path)
	if runtime.GOOS == "windows" && !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

func OpenStore(dir string) (*Store, error) {
	db, err := sql.Open("sqlite", SQLiteURI(filepath.Join(dir, "client.sqlite")))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{DB: db}
	if err = s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}
func (s *Store) migrate() error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var v int
	if err = tx.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	switch v {
	case 0:
		_, err = tx.Exec(`
 CREATE TABLE settings(key TEXT PRIMARY KEY,value BLOB NOT NULL);
 CREATE TABLE server_trust(url TEXT PRIMARY KEY, keys BLOB NOT NULL);
 CREATE TABLE config_cache(id INTEGER PRIMARY KEY CHECK(id=1), envelope BLOB NOT NULL);
 CREATE TABLE diag_results(kind TEXT PRIMARY KEY,result BLOB NOT NULL, checked_at INTEGER NOT NULL);
 CREATE TABLE system_changes(id INTEGER PRIMARY KEY, pid INTEGER, executable TEXT, config_path TEXT);
 CREATE TABLE logs_app(at INTEGER NOT NULL, level TEXT NOT NULL,message TEXT NOT NULL);
 CREATE TABLE logs_connection(at INTEGER NOT NULL, level TEXT NOT NULL,message TEXT NOT NULL);
 CREATE TABLE logs_diag(at INTEGER NOT NULL, level TEXT NOT NULL,message TEXT NOT NULL);
 PRAGMA user_version=1;`)
		if err != nil {
			return err
		}
		if _, err = tx.Exec("INSERT INTO settings VALUES('install',?)", uuid.NewString()); err != nil {
			return err
		}
		fallthrough
	case 1:
		_, err = tx.Exec(`ALTER TABLE system_changes ADD COLUMN kind TEXT NOT NULL DEFAULT 'kernel';
 ALTER TABLE system_changes ADD COLUMN record BLOB;
 PRAGMA user_version=2;`)
		if err != nil {
			return err
		}
	case 2:
	default:
		return fmt.Errorf("unsupported client database version %d", v)
	}
	if err = tx.QueryRow("SELECT value FROM settings WHERE key='install'").Scan(&s.InstallID); err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) load(key string, v any) (bool, error) {
	var raw []byte
	err := s.QueryRow("SELECT value FROM settings WHERE key=?", key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, json.Unmarshal(raw, v)
}
func (s *Store) save(key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.Exec("INSERT OR REPLACE INTO settings VALUES(?,?)", key, raw)
	return err
}
func (s *Store) clearSession() error {
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM settings WHERE key IN ('session','lastSync','probe','revoked'); DELETE FROM config_cache; DELETE FROM diag_results"); err != nil {
		return err
	}
	return tx.Commit()
}

var logs = map[port.LogKind]string{port.LogApp: "logs_app", port.LogConnection: "logs_connection", port.LogDiagnostic: "logs_diag"}

// Record accepts only enumerated event names and numeric fields. Raw protocol and
// diagnostic messages never reach SQLite.
func (s *Store) Record(at time.Time, kind port.LogKind, level, event string, fields map[string]int64) error {
	table, ok := logs[kind]
	if !ok {
		return failure(port.ErrValidationFailed)
	}
	switch level {
	case "debug", "info", "warning", "error":
	default:
		return failure(port.ErrValidationFailed)
	}
	switch event {
	case "connecting", "connected", "disconnecting", "disconnected", "failed", "reconnecting", "config_invalid", "login", "logout", "refresh", "apply", "reject", "ack_failed", "connection", "diagnostic", "stream_closed":
	default:
		return failure(port.ErrValidationFailed)
	}
	for _, key := range []string{"version", "attempt", "count"} {
		if n, ok := fields[key]; ok {
			event += fmt.Sprintf(" %s=%d", key, n)
		}
	}
	tx, err := s.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO "+table+" VALUES(?,?,?)", at.UnixNano(), level, event); err != nil {
		return err
	}
	return trimAndCommit(tx, table, at)
}

// RecordHelperLogs accepts a page from the registered helper's redacted Logs
// stream. Commit the page and the existing retention limits atomically.
func (s *Store) RecordHelperLogs(ctx context.Context, entries []port.LogEntry) error {
	if len(entries) == 0 {
		return nil
	}
	tx, err := s.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, e := range entries {
		if _, err = tx.ExecContext(ctx, "INSERT INTO logs_connection VALUES(?,?,?)", e.At.UnixNano(), e.Level, e.Message); err != nil {
			return err
		}
	}
	return trimAndCommit(tx, "logs_connection", entries[len(entries)-1].At)
}

func trimAndCommit(tx *sql.Tx, table string, at time.Time) error {
	if _, err := tx.Exec("DELETE FROM "+table+" WHERE at<=?", at.AddDate(0, 0, -14).UnixNano()); err != nil {
		return err
	}
	// Keep the newest 1 MiB of entry payloads in each log.
	_, err := tx.Exec("DELETE FROM " + table + " WHERE rowid IN (SELECT id FROM (SELECT rowid id,sum(length(message)+length(level)+8) OVER (ORDER BY at DESC,rowid DESC) bytes FROM " + table + ") WHERE bytes>1048576)")
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) Logs(ctx context.Context, q port.LogQuery) ([]port.LogEntry, error) {
	if q.Limit == 0 {
		q.Limit = 200
	}
	if q.Limit < 1 || q.Limit > 1000 || (q.Kind != "" && logs[q.Kind] == "") {
		return nil, failure(port.ErrValidationFailed)
	}
	var parts []string
	for k, t := range logs {
		if q.Kind == "" || q.Kind == k {
			parts = append(parts, "SELECT at,level,message,'"+string(k)+"' kind,rowid seq FROM "+t)
		}
	}
	query := "SELECT at,level,message,kind FROM (" + strings.Join(parts, " UNION ALL ") + ")"
	var args []any
	if !q.Before.IsZero() {
		query += " WHERE at<?"
		args = append(args, q.Before.UnixNano())
	}
	rows, err := s.QueryContext(ctx, query+" ORDER BY at DESC,kind,seq DESC LIMIT ?", append(args, q.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []port.LogEntry
	for rows.Next() {
		var e port.LogEntry
		var at int64
		if err := rows.Scan(&at, &e.Level, &e.Message, &e.Kind); err != nil {
			return nil, err
		}
		e.At = time.Unix(0, at)
		entries = append(entries, e)
	}
	return entries, rows.Err()
}

// Preferences have a separate namespace from installation and session metadata.
func (s *Store) Preference(key string) (string, bool) {
	var value string
	ok, err := s.load("pref/"+key, &value)
	return value, ok && err == nil
}
func (s *Store) SetPreference(key, value string) error {
	if len(key) == 0 || len(key) > 64 || len(value) > 4096 {
		return failure(port.ErrValidationFailed)
	}
	for _, r := range key {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_' || r == '.') {
			return failure(port.ErrValidationFailed)
		}
	}
	return s.save("pref/"+key, value)
}

func (s *Store) Selection(user string) string {
	var id string
	s.load("selection/"+user, &id)
	return id
}
func (s *Store) SetSelection(user, id string) error { return s.save("selection/"+user, id) }

// SaveDiagnostics replaces the complete set in one transaction. The checked
// time on each item may differ from the completion time of the run.
func (s *Store) SaveDiagnostics(d port.DiagnosticsState) error {
	tx, e := s.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("DELETE FROM diag_results"); e != nil {
		return e
	}
	for _, item := range d.Items {
		raw, e := json.Marshal(struct {
			Item      port.DiagItem
			ExpiresAt time.Time
		}{item, d.ExpiresAt})
		if e != nil {
			return e
		}
		if _, e = tx.Exec("INSERT INTO diag_results VALUES(?,?,?)", item.Kind, raw, d.CheckedAt.UnixNano()); e != nil {
			return e
		}
	}
	return tx.Commit()
}
func (s *Store) LoadDiagnostics() (port.DiagnosticsState, error) {
	var d port.DiagnosticsState
	rows, e := s.Query("SELECT result,checked_at FROM diag_results ORDER BY rowid")
	if e != nil {
		return d, e
	}
	defer rows.Close()
	for rows.Next() {
		var raw []byte
		var checked int64
		if e = rows.Scan(&raw, &checked); e != nil {
			return d, e
		}
		var row struct {
			Item      port.DiagItem
			ExpiresAt time.Time
		}
		if e = json.Unmarshal(raw, &row); e != nil {
			return d, e
		}
		d.CheckedAt = time.Unix(0, checked)
		d.ExpiresAt = row.ExpiresAt
		d.Items = append(d.Items, row.Item)
	}
	return d, rows.Err()
}

func (s *Store) Revoked() map[string]bool {
	var ids map[string]bool
	s.load("revoked", &ids)
	return ids
}
func (s *Store) SaveRevoked(ids map[string]bool) error { return s.save("revoked", ids) }

func (s *Store) SystemProxyEnabled() (bool, error) {
	enabled := true
	_, err := s.load("systemProxyEnabled", &enabled)
	return enabled, err
}
func (s *Store) SetSystemProxyEnabled(enabled bool) error {
	return s.save("systemProxyEnabled", enabled)
}

func (s *Store) ConnectionMode() (port.ConnectionMode, error) {
	mode := port.ModeSystemProxy
	_, err := s.load("connectionMode", &mode)
	return mode, err
}

func (s *Store) SetConnectionMode(mode port.ConnectionMode) error {
	return s.save("connectionMode", mode)
}
