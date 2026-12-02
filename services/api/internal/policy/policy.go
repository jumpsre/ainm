// Package policy manages the versioned default network policy.
package policy

import (
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jumpsre/ainm/services/api/internal/audit"
	"github.com/jumpsre/ainm/services/api/internal/auth"
	"github.com/jumpsre/ainm/services/api/internal/httpx"
)

type check func(json.RawMessage) bool

func object(fields map[string]check) check {
	return func(b json.RawMessage) bool {
		var data map[string]json.RawMessage
		if json.Unmarshal(b, &data) != nil || len(data) != len(fields) {
			return false
		}
		for k, valid := range fields {
			v := data[k]
			if v == nil || string(v) == "null" || !valid(v) {
				return false
			}
		}
		return true
	}
}
func array(min, max int, valid check) check {
	return func(b json.RawMessage) bool {
		var data []json.RawMessage
		if json.Unmarshal(b, &data) != nil || data == nil || len(data) < min || (max >= 0 && len(data) > max) {
			return false
		}
		for _, elem := range data {
			if string(elem) == "null" || !valid(elem) {
				return false
			}
		}
		return true
	}
}
func integer(min, max int64) check {
	return func(b json.RawMessage) bool {
		var v int64
		return json.Unmarshal(b, &v) == nil && v >= min && v <= max
	}
}
func text(min, max int) check {
	return func(b json.RawMessage) bool {
		var s string
		if json.Unmarshal(b, &s) != nil {
			return false
		}
		n := utf8.RuneCountInString(s)
		return n >= min && n <= max && !strings.ContainsRune(s, 0)
	}
}
func enum(values ...string) check {
	return func(b json.RawMessage) bool {
		var s string
		return json.Unmarshal(b, &s) == nil && slices.Contains(values, s)
	}
}

var valid = object(map[string]check{
	"version": integer(math.MinInt64, math.MaxInt64),
	"mode":    enum("rule", "global", "direct"),
	"ipv6":    func(b json.RawMessage) bool { return string(b) == "true" || string(b) == "false" },
	"dns": object(map[string]check{
		"enhanced_mode": enum("fake-ip", "redir-host"),
		"nameservers":   array(1, 8, text(0, 253)),
	}),
	"rules": array(0, 2000, object(map[string]check{
		"type":   enum("DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD", "IP-CIDR", "IP-CIDR6", "GEOIP"),
		"value":  text(1, 253),
		"target": enum("PROXY", "DIRECT", "REJECT"),
	})),
	"reconnect": object(map[string]check{
		"max_attempts":    integer(0, 100),
		"backoff_seconds": array(1, 10, integer(1, 600)),
	}),
	"diagnostics": object(map[string]check{
		"critical":    array(0, -1, enum("egress", "dns", "ipv6", "direct", "webrtc")),
		"ttl_seconds": integer(60, 86400),
	}),
	"sync": object(map[string]check{
		"poll_seconds":        integer(30, 3600),
		"offline_lease_hours": integer(1, 168),
	}),
})

func Register(engine *gin.Engine, s *auth.Service) {
	engine.GET("/admin/v1/policies/default", s.Protected("policy:read", false, 200, get))
	engine.PUT("/admin/v1/policies/default", s.Protected("policy:write", false, 200, put))
}
func get(r *auth.Request) (any, error) {
	var out json.RawMessage
	err := r.Tx.QueryRow(r, `SELECT p.config || jsonb_build_object('version',p.version,'updated_at',p.updated_at,'updated_by',coalesce(a.username,'system'))
 FROM policies p LEFT JOIN admins a ON a.id=p.updated_by WHERE p.is_default`).Scan(&out)
	return out, err
}
func put(r *auth.Request) (any, error) {
	raw, ok := httpx.Decode[json.RawMessage](r.C)
	if !ok || !valid(*raw) {
		return nil, auth.Problem(400, "VALIDATION_FAILED")
	}
	var v struct{ Version int64 }
	if e := json.Unmarshal(*raw, &v); e != nil {
		return nil, e
	}
	var id uuid.UUID
	err := r.Tx.QueryRow(r, `UPDATE policies SET config=$1::jsonb-'version',version=version+1,updated_at=now(),updated_by=$2
 WHERE is_default AND version=$3 RETURNING id`, *raw, r.Admin.ID, v.Version).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, auth.Problem(409, "VERSION_CONFLICT")
	}
	if err != nil {
		return nil, err
	}
	// Materialize the affected users under ordered locks. Read their latest
	// versions in the next statement after all preceding writers have committed.
	rows, err := r.Tx.Query(r, "SELECT id FROM users ORDER BY id FOR UPDATE")
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	_, err = r.Tx.Exec(r, `INSERT INTO config_versions(user_id,version,reason)
 SELECT u.id,coalesce(max(v.version),0)+1,'policy.replace' FROM unnest($1::uuid[]) u(id) LEFT JOIN config_versions v ON v.user_id=u.id GROUP BY u.id`, ids)
	if err != nil {
		return nil, err
	}
	if err = r.Audit("policy.replace", "policy", id.String(), "success", &audit.Changes{Version: v.Version}, &audit.Changes{Version: v.Version + 1}); err != nil {
		return nil, err
	}
	return get(r)
}
