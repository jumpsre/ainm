package users

import (
	"encoding/base64"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jumpsre/ainm/services/api/internal/allocation"
	"github.com/jumpsre/ainm/services/api/internal/auth"
)

const userList = `SELECT u.id,u.username,u.email,u.display_name,u.status,u.disabled_reason,u.expires_at,
 coalesce(u.expires_at<=now(),false) AS expired,u.device_limit,
 (SELECT count(*) FROM devices d WHERE d.user_id=u.id AND d.status<>'unbound') AS device_count,
 u.traffic_quota_bytes,(SELECT count(*) FROM ip_allocations a WHERE a.user_id=u.id AND a.status='active') AS allocation_count,
 u.note,u.version,u.created_at,u.last_login_at FROM users u`

const deviceList = `SELECT d.id,d.user_id,u.username,d.name,d.os,d.arch,d.client_version,d.status,
 (d.status='active' AND u.status='active' AND coalesce(d.last_seen_at>=request_time-interval '5 minutes',false)) AS online,
 d.last_seen_at,d.created_at FROM devices d JOIN users u ON u.id=d.user_id`

const allocationList = allocation.Projection

// Bind the same request instant for every row in an administrative device view.
func viewArgs(r *request, query string, args ...any) (string, []any) {
	if strings.Contains(query, "request_time") {
		query = strings.ReplaceAll(query, "request_time", "$"+strconv.Itoa(len(args)+1)+"::timestamptz")
		args = append(args, r.Now)
	}
	return query, args
}

func getUser(r *request) (any, error) {
	id, err := target(r)
	if err != nil {
		return nil, err
	}
	return record(r, userList, "u.id=$1", id)
}

func children(source string) auth.Handler {
	return func(r *request) (any, error) {
		id, err := target(r)
		if err != nil {
			return nil, err
		}
		// A missing parent is distinct from an existing parent with zero children.
		var parent uuid.UUID
		if err = r.Tx.QueryRow(r, "SELECT id FROM users WHERE id=$1 FOR KEY SHARE", id).Scan(&parent); err != nil {
			return nil, dbError(err)
		}
		query := "SELECT row_to_json(v) FROM (" + source + ") v WHERE v.user_id=$1"
		if source == allocationList {
			query += " AND v.status IN ('active','revoking','revoked','expired')"
		}
		query, args := viewArgs(r, query+" ORDER BY v.id DESC", id)
		rows, err := r.Tx.Query(r, query, args...)
		if err != nil {
			return nil, err
		}
		items, err := pgx.CollectRows(rows, pgx.RowTo[json.RawMessage])
		return gin.H{"items": items}, err
	}
}

func page(source string) auth.Handler {
	return func(r *request) (any, error) {
		size, err := strconv.Atoi(r.C.DefaultQuery("page_size", "20"))
		term, status := r.C.Query("q"), r.C.Query("status")
		statuses := []string{"active", "disabled"}
		search := "strpos(lower(v.display_name),lower($2))>0 OR strpos(lower(v.email),lower($2))>0"
		if source == deviceList {
			statuses = append(statuses, "unbound")
			search = "strpos(lower(v.name),lower($2))>0"
		}
		if err != nil || size < 1 || size > 100 || strings.ContainsRune(term, 0) || utf8.RuneCountInString(term) > 100 || (r.C.Request.URL.Query().Has("status") && !slices.Contains(statuses, status)) {
			return nil, invalid
		}
		var cursor *uuid.UUID
		if raw, ok := r.C.GetQuery("cursor"); ok {
			if len(raw) > 512 {
				return nil, invalid
			}
			data, err := base64.RawURLEncoding.DecodeString(raw)
			if err != nil {
				return nil, invalid
			}
			id, err := uuid.FromBytes(data)
			if err != nil {
				return nil, invalid
			}
			cursor = &id
		}
		query := "SELECT v.id,row_to_json(v) FROM (" + source + ") v WHERE ($1='' OR v.status=$1) AND (strpos(lower(v.username),lower($2))>0 OR " + search + ") AND ($3::uuid IS NULL OR v.id<$3) ORDER BY v.id DESC LIMIT $4"
		query, args := viewArgs(r, query, status, term, cursor, size+1)
		rows, err := r.Tx.Query(r, query, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		items := make([]json.RawMessage, 0, size)
		var last uuid.UUID
		var next *string
		for rows.Next() {
			var id uuid.UUID
			var item json.RawMessage
			if err = rows.Scan(&id, &item); err != nil {
				return nil, err
			}
			if len(items) == size {
				token := base64.RawURLEncoding.EncodeToString(last[:])
				next = &token
				break
			}
			items = append(items, item)
			last = id
		}
		return gin.H{"items": items, "next_cursor": next}, rows.Err()
	}
}
