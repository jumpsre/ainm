// Package inventory manages exit IPs, proxy nodes and manual credentials.
package inventory

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jumpsre/ainm/services/api/internal/allocation"
	"github.com/jumpsre/ainm/services/api/internal/auth"
	"github.com/jumpsre/ainm/services/api/internal/secret"
)

type request = auth.Request
type resource struct{ name, table, path, selectSQL, search string }

const holder = "(SELECT json_build_object('allocation_id',a.id,'user_id',u.id,'username',u.username) FROM ip_allocations a JOIN users u ON u.id=a.user_id WHERE a.status IN ('pending','active','revoking') AND "

var ips = resource{"ip", "ip_resources", "/ips", `SELECT i.id,host(i.address) AS address,i.ip_version,i.label,i.country,i.region,i.city,i.asn,i.isp,i.ip_type,i.node_id,n.name AS node_name,i.status,i.allocation_mode,` + holder + `a.ip_id=i.id) AS allocated_to,i.expires_at,i.note,i.version,i.created_at FROM ip_resources i LEFT JOIN nodes n ON i.node_id=n.id`, "concat_ws(' ',v.address,v.label,v.country,v.region,v.city,v.isp,v.node_name)"}
var nodes = resource{"node", "nodes", "/nodes", `SELECT n.id,n.name,n.group_name,CASE WHEN n.kind='xui' THEN 'xui' ELSE 'manual' END AS source,n.panel_id,p.name AS panel_name,n.upstream_state,n.protocol,n.server_address,n.server_port,n.transport,n.status,n.expires_at,n.note,n.version,n.created_at,
 (SELECT count(*) FROM proxy_credentials c WHERE c.node_id=n.id) AS credential_count,
 (SELECT count(*) FROM ip_resources i WHERE i.node_id=n.id) AS ip_count FROM nodes n LEFT JOIN panels p ON p.id=n.panel_id WHERE NOT n.retired`, "concat_ws(' ',v.name,v.group_name,v.server_address)"}
var credentials = resource{"credential", "proxy_credentials", "/credentials", `SELECT c.id,c.node_id,n.name AS node_name,c.label,c.source,'********' AS secret_masked,c.username,CASE WHEN c.source='xui' THEN coalesce(p.last_sync_at,c.last_synced_at) END AS upstream_checked_at,c.upstream_expires_at,c.upstream_state,` + holder + `a.credential_id=c.id) AS allocated_to,c.note,c.version,c.created_at FROM proxy_credentials c JOIN nodes n ON n.id=c.node_id LEFT JOIN panels p ON p.id=n.panel_id WHERE c.deleted_at IS NULL`, "concat_ws(' ',v.label,v.username,v.node_name)"}
var invalid = auth.Problem(400, "VALIDATION_FAILED")
var missing = auth.Problem(404, "NOT_FOUND")
var duplicate = auth.Problem(409, "ALREADY_EXISTS")
var stale = auth.Problem(409, "VERSION_CONFLICT")
var inUse = auth.Problem(409, "RESOURCE_IN_USE")
var transition = auth.Problem(409, "INVALID_STATE_TRANSITION")

func Register(e *gin.Engine, s *auth.Service, secrets *secret.Envelope) {
	g := e.Group("/admin/v1")
	registerRoutes(secrets, func(method, path, permission string, fresh bool, status int, h auth.Handler) {
		g.Handle(method, path, s.Protected(permission, fresh, status, h))
	})
}

func registerRoutes(secrets *secret.Envelope, handle func(string, string, string, bool, int, auth.Handler)) {
	for _, k := range []resource{ips, nodes, credentials} {
		route := func(method, path, perm string, status int, h auth.Handler) {
			handle(method, k.path+path, k.name+":"+perm, false, status, h)
		}
		route("GET", "", "read", 200, k.page)
		route("POST", "", "write", 201, k.create(secrets))
		if k != credentials {
			route("GET", "/:id", "read", 200, byID(k.get))
		}
		route("PATCH", "/:id", "write", 200, byID(k.edit(secrets)))
		route("DELETE", "/:id", "write", 204, byID(k.remove))
	}
	handle("POST", "/ips/:id/status", "ip:write", false, 200, byID(changeStatus))
	handle("GET", "/ips/:id/history", "ip:read", false, 200, byID(history))
	handle("POST", "/ips/import", "ip:write", false, 200, ips.batch(secrets))
	handle("POST", "/nodes/import/links", "node:write", false, 200, nodes.batch(secrets))
	handle("POST", "/credentials/:id/reveal-secret", "credential:reveal", true, 200, byID(reveal(secrets)))
}

type identified func(*request, uuid.UUID) (any, error)

func byID(h identified) auth.Handler {
	return func(r *request) (any, error) {
		id, e := uuid.Parse(r.C.Param("id"))
		if e != nil {
			return nil, missing
		}
		return h(r, id)
	}
}
func sqlError(e error) error {
	if errors.Is(e, pgx.ErrNoRows) {
		return missing
	}
	var p *pgconn.PgError
	if errors.As(e, &p) {
		switch p.Code {
		case "23505":
			return duplicate
		case "23503":
			return inUse
		}
	}
	return e
}
func (k resource) get(r *request, id uuid.UUID) (any, error) {
	var result json.RawMessage
	err := r.Tx.QueryRow(r, "SELECT row_to_json(v) FROM ("+k.selectSQL+") v WHERE v.id=$1", id).Scan(&result)
	return result, sqlError(err)
}
func (k resource) page(r *request) (any, error) {
	q := r.C.Request.URL.Query()
	size, e := strconv.Atoi(r.C.DefaultQuery("page_size", "20"))
	term := q.Get("q")
	if e != nil || size < 1 || size > 100 || !textOK(term, 100) {
		return nil, invalid
	}
	args := []any{size + 1, term}
	filters := []string{"strpos(lower(" + k.search + "),lower($2))>0"}
	add := func(expr string, value any) {
		args = append(args, value)
		filters = append(filters, fmt.Sprintf(expr, len(args)))
	}
	if q.Has("cursor") {
		if len(q.Get("cursor")) > 512 {
			return nil, invalid
		}
		b, e := base64.RawURLEncoding.DecodeString(q.Get("cursor"))
		id, err := uuid.FromBytes(b)
		if e != nil || err != nil {
			return nil, invalid
		}
		add("v.id<$%d", id)
	}
	if k != nodes && q.Has("node_id") {
		id, e := uuid.Parse(q.Get("node_id"))
		if e != nil {
			return nil, invalid
		}
		add("v.node_id=$%d", id)
	}
	if k == ips {
		if q.Has("country") {
			c := strings.ToUpper(q.Get("country"))
			if !countryCode.MatchString(c) {
				return nil, invalid
			}
			add("v.country=$%d", c)
		}
		if q.Has("status") {
			s := q.Get("status")
			if !adminState(s) && s != "expired" && s != "allocated" {
				return nil, invalid
			}
			add("v.status=$%d", s)
		}
	}
	if k == credentials && q.Has("allocated") {
		v, e := boolean(q.Get("allocated"))
		if e != nil {
			return nil, e
		}
		add("(v.allocated_to IS NOT NULL)=$%d", v)
	}
	rows, e := r.Tx.Query(r, "SELECT v.id,row_to_json(v) FROM ("+k.selectSQL+") v WHERE "+strings.Join(filters, " AND ")+" ORDER BY v.id DESC LIMIT $1", args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	items := make([]json.RawMessage, 0, size)
	var last uuid.UUID
	var next *string
	for rows.Next() {
		if len(items) == size {
			v := base64.RawURLEncoding.EncodeToString(last[:])
			next = &v
			break
		}
		var item json.RawMessage
		if e = rows.Scan(&last, &item); e != nil {
			return nil, e
		}
		items = append(items, item)
	}
	return gin.H{"items": items, "next_cursor": next}, rows.Err()
}
func history(r *request, id uuid.UUID) (any, error) {
	var exists int
	if e := r.Tx.QueryRow(r, "SELECT 1 FROM ip_resources WHERE id=$1", id).Scan(&exists); e != nil {
		return nil, sqlError(e)
	}
	rows, e := r.Tx.Query(r, "SELECT row_to_json(v) FROM ("+allocation.Projection+") v WHERE v.ip_id=$1 AND v.status IN ('active','revoking','expired','revoked') ORDER BY v.id DESC", id)
	if e != nil {
		return nil, e
	}
	items, e := pgx.CollectRows(rows, pgx.RowTo[json.RawMessage])
	return gin.H{"items": items}, e
}
func boolean(s string) (bool, error) {
	switch s {
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, invalid
}
