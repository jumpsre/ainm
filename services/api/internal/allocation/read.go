package allocation

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jumpsre/ainm/services/api/internal/auth"
)

type request = auth.Request

var invalid = auth.Problem(400, "VALIDATION_FAILED")
var missing = auth.Problem(404, "NOT_FOUND")
var transition = auth.Problem(409, "INVALID_STATE_TRANSITION")
var unavailable = auth.Problem(409, "IP_NOT_AVAILABLE")
var held = auth.Problem(409, "IP_ALREADY_ALLOCATED")
var credentialUnavailable = auth.Problem(409, "CREDENTIAL_NOT_AVAILABLE")

func Register(engine *gin.Engine, s *auth.Service) {
	g := engine.Group("/admin/v1/allocations")
	g.GET("", s.Protected("allocation:read", false, 200, page))
	g.GET("/:id", s.Protected("allocation:read", false, 200, func(r *request) (any, error) {
		id, err := target(r)
		if err != nil {
			return nil, err
		}
		return record(r, id)
	}))
	allocate := func(path, op string) {
		g.POST(path, s.Protected("allocation:write", false, 201, func(r *request) (any, error) { return create(r, op) }))
	}
	update := func(method, path, op string) {
		g.Handle(method, path, s.Protected("allocation:write", false, 200, func(r *request) (any, error) { return change(r, op) }))
	}
	allocate("", "create")
	allocate("/auto", "auto")
	allocate("/:id/replace", "replace")
	update("PATCH", "/:id", "update")
	update("POST", "/:id/revoke", "revoke")
	update("POST", "/:id/set-default", "set-default")
	update("POST", "/:id/confirm-upstream-disabled", "confirm-upstream-disabled")
}
func target(r *request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.C.Param("id"))
	if err != nil {
		return uuid.Nil, missing
	}
	return id, nil
}
func missingRow(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return missing
	}
	return err
}
func record(r *request, id uuid.UUID) (json.RawMessage, error) {
	var out json.RawMessage
	err := r.Tx.QueryRow(r, "SELECT row_to_json(v) FROM ("+Projection+" WHERE a.id=$1 AND a.status IN ('active','revoking','expired','revoked')) v", id).Scan(&out)
	return out, missingRow(err)
}
func page(r *request) (any, error) {
	q := r.C.Request.URL.Query()
	size, e := strconv.Atoi(r.C.DefaultQuery("page_size", "20"))
	term, status := q.Get("q"), q.Get("status")
	if e != nil || size < 1 || size > 100 || utf8.RuneCountInString(term) > 100 || strings.ContainsRune(term, 0) || q.Has("status") && !slices.Contains([]string{"active", "revoking", "revoked", "expired"}, status) {
		return nil, invalid
	}
	var cursor, user, ip *uuid.UUID
	if q.Has("cursor") {
		if len(q.Get("cursor")) > 512 {
			return nil, invalid
		}
		b, e := base64.RawURLEncoding.DecodeString(q.Get("cursor"))
		id, err := uuid.FromBytes(b)
		if e != nil || err != nil {
			return nil, invalid
		}
		cursor = &id
	}
	for key, dst := range map[string]**uuid.UUID{"user_id": &user, "ip_id": &ip} {
		if q.Has(key) {
			id, e := uuid.Parse(q.Get(key))
			if e != nil {
				return nil, invalid
			}
			*dst = &id
		}
	}
	rows, e := r.Tx.Query(r, `SELECT v.id,row_to_json(v) FROM (`+Projection+`) v
 WHERE v.status IN ('active','revoking','revoked','expired') AND ($1='' OR v.status=$1)
 AND ($2::uuid IS NULL OR v.user_id=$2) AND ($3::uuid IS NULL OR v.ip_id=$3)
 AND ($4::uuid IS NULL OR v.id<$4) AND strpos(lower(concat_ws(' ',v.username,v.ip_address,v.node_name,v.credential_label)),lower($5))>0
 ORDER BY v.id DESC LIMIT $6`, status, user, ip, cursor, term, size+1)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	items := []json.RawMessage{}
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
