package users

import (
	"crypto/rand"
	"encoding/json"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jumpsre/ainm/services/api/internal/audit"
	"github.com/jumpsre/ainm/services/api/internal/auth"
	"github.com/jumpsre/ainm/services/api/internal/db"
	"github.com/jumpsre/ainm/services/api/internal/httpx"
)

var username = regexp.MustCompile("^[a-z0-9][a-z0-9._-]{2,31}$")

type fields struct {
	Username string
	Version  int64
	Email    *string
	Display  string
	Expires  *time.Time
	Limit    int
	Quota    *int64
	Note     string
}

func decode(r *request, creating bool) (fields, map[string]json.RawMessage, error) {
	raw, ok := httpx.Decode[map[string]json.RawMessage](r.C)
	f := fields{Limit: 3}
	if !ok {
		return f, nil, invalid
	}
	for k, b := range *raw {
		var dest any
		switch k {
		case "username":
			if !creating {
				return f, nil, invalid
			}
			dest = &f.Username
		case "version":
			if creating {
				return f, nil, invalid
			}
			dest = &f.Version
		case "email":
			dest = &f.Email
		case "display_name":
			dest = &f.Display
		case "expires_at":
			dest = &f.Expires
		case "device_limit":
			dest = &f.Limit
		case "traffic_quota_bytes":
			dest = &f.Quota
		case "note":
			dest = &f.Note
		default:
			return f, nil, invalid
		}
		if string(b) == "null" && k != "email" && k != "expires_at" && k != "traffic_quota_bytes" {
			return f, nil, invalid
		}
		if json.Unmarshal(b, dest) != nil {
			return f, nil, invalid
		}
	}
	if creating && !username.MatchString(f.Username) || !creating && (*raw)["version"] == nil {
		return f, nil, invalid
	}
	if utf8.RuneCountInString(f.Display) > 100 || utf8.RuneCountInString(f.Note) > 1000 || strings.ContainsRune(f.Display, 0) || strings.ContainsRune(f.Note, 0) {
		return f, nil, invalid
	}
	if f.Limit < 1 || f.Limit > 100 || (f.Quota != nil && *f.Quota < 0) {
		return f, nil, invalid
	}
	if f.Email != nil {
		addr, err := mail.ParseAddress(*f.Email)
		if err != nil || addr.Address != *f.Email || utf8.RuneCountInString(*f.Email) > 254 {
			return f, nil, invalid
		}
	}
	return f, *raw, nil
}

func lock(r *request, table string, id uuid.UUID) (audit.Changes, error) {
	var state audit.Changes
	err := r.Tx.QueryRow(r, "SELECT status,version FROM "+table+" WHERE id=$1 FOR UPDATE", id).Scan(&state.Status, &state.Version)
	return state, dbError(err)
}
func update(r *request) (any, error) {
	f, raw, err := decode(r, false)
	if err != nil {
		return nil, err
	}
	id, err := target(r)
	if err != nil {
		return nil, err
	}
	var before audit.Changes
	var expiry *time.Time
	err = r.Tx.QueryRow(r, "SELECT status,version,display_name,device_limit,expires_at FROM users WHERE id=$1 FOR UPDATE", id).Scan(&before.Status, &before.Version, &before.DisplayName, &before.DeviceLimit, &expiry)
	before.ExpiresAt = &expiry
	err = dbError(err)
	if err != nil {
		return nil, err
	}
	if before.Version != f.Version {
		return nil, stale
	}
	_, err = r.Tx.Exec(r, `UPDATE users SET email=CASE WHEN $2 THEN $3 ELSE email END,
 display_name=CASE WHEN $4 THEN $5 ELSE display_name END,
 processed_expiry=CASE WHEN $6 AND expires_at IS DISTINCT FROM $7 THEN NULL ELSE processed_expiry END,expires_at=CASE WHEN $6 THEN $7 ELSE expires_at END,
 device_limit=CASE WHEN $8 THEN $9 ELSE device_limit END,traffic_quota_bytes=CASE WHEN $10 THEN $11 ELSE traffic_quota_bytes END,
 note=CASE WHEN $12 THEN $13 ELSE note END,version=version+1,updated_at=now() WHERE id=$1`,
		id, raw["email"] != nil, f.Email, raw["display_name"] != nil, f.Display, raw["expires_at"] != nil, f.Expires, raw["device_limit"] != nil, f.Limit,
		raw["traffic_quota_bytes"] != nil, f.Quota, raw["note"] != nil, f.Note)
	if err != nil {
		return nil, dbError(err)
	}
	var changed bool
	if err = r.Tx.QueryRow(r, "SELECT (expires_at,device_limit) IS DISTINCT FROM ($2::timestamptz,$3::integer) FROM users WHERE id=$1", id, expiry, *before.DeviceLimit).Scan(&changed); err != nil {
		return nil, err
	}
	if changed {
		if err = db.BumpConfig(r, r.Tx, id, "user.update"); err != nil {
			return nil, err
		}
	}
	after := before
	after.Version++
	if raw["display_name"] != nil {
		after.DisplayName = &f.Display
	}
	if raw["expires_at"] != nil {
		after.ExpiresAt = &f.Expires
	}
	if raw["device_limit"] != nil {
		after.DeviceLimit = &f.Limit
	}
	if err = r.Audit("user.update", "user", id.String(), "success", &before, &after); err != nil {
		return nil, err
	}
	return record(r, userList, "u.id=$1", id)
}

func insertUser(r *request, id uuid.UUID, f fields) (any, error) {
	password := rand.Text()
	_, err := r.Tx.Exec(r, `INSERT INTO users(id,username,password_hash,email,display_name,expires_at,device_limit,traffic_quota_bytes,note)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, id, f.Username, auth.HashPassword(password), f.Email, f.Display, f.Expires, f.Limit, f.Quota, f.Note)
	if err != nil {
		return nil, dbError(err)
	}
	user, err := record(r, userList, "u.id=$1", id)
	if err != nil {
		return nil, err
	}
	return gin.H{"user": user, "initial_password": password}, r.Audit("user.create", "user", id.String(), "success", nil, &audit.Changes{Status: "active", Version: 1})
}
