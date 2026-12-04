package users

import (
	"crypto/rand"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/jumpsre/ainm/services/api/internal/auth"
	"github.com/jumpsre/ainm/services/api/internal/db"
	"github.com/jumpsre/ainm/services/api/internal/httpx"
)

func userAction(action string) auth.Handler {
	return func(r *request) (any, error) {
		id, err := target(r)
		if err != nil {
			return nil, err
		}
		if action != "disable" && r.C.Request.ContentLength != 0 {
			return nil, invalid
		}
		var reason string
		if action == "disable" {
			b, ok := httpx.Decode[map[string]string](r.C)
			if !ok {
				return nil, invalid
			}
			reason = (*b)["reason"]
			if len(*b) != 1 || reason == "" || strings.ContainsRune(reason, 0) || utf8.RuneCountInString(reason) > 500 {
				return nil, invalid
			}
		}
		before, err := lock(r, "users", id)
		if err != nil {
			return nil, err
		}
		after := before
		var body any
		switch action {
		case "force-logout":
		case "reset-password":
			password := rand.Text()
			_, err = r.Tx.Exec(r, "UPDATE users SET password_hash=$2,must_change_password=true,version=version+1,updated_at=now() WHERE id=$1", id, auth.HashPassword(password))
			after.Version++
			body = gin.H{"initial_password": password}
		case "enable", "disable":
			after.Status = "active"
			var disabledReason *string
			if action == "disable" {
				after.Status = "disabled"
				disabledReason = &reason
			}
			if before.Status == after.Status {
				after.Unchanged = true
				if err = r.Audit("user."+action, "user", id.String(), "success", &before, &after); err != nil {
					return nil, err
				}
				return record(r, userList, "u.id=$1", id)
			}
			_, err = r.Tx.Exec(r, "UPDATE users SET status=$2,disabled_at=CASE WHEN $2='disabled' THEN now() END,disabled_reason=$3,version=version+1,updated_at=now() WHERE id=$1", id, after.Status, disabledReason)
			after.Version++
			if err == nil && action == "disable" {
				_, err = r.Tx.Exec(r, `WITH removed AS (UPDATE ip_allocations SET status='revoking',is_default=false,revoked_by=$2,revoked_at=now(),revoke_reason=$3,version=version+1,updated_at=now() WHERE user_id=$1 AND status='active' AND (SELECT user_ip_retention_days=0 FROM settings) RETURNING id,user_id)
 INSERT INTO client_events(user_id,event,data) SELECT user_id,'allocation.revoked',jsonb_build_object('allocation_id',id,'reason','user_retention') FROM removed ORDER BY id`, id, r.Admin.ID, reason)
			}
			if err == nil {
				err = db.BumpConfig(r, r.Tx, id, "user."+action)
			}
		}
		if err != nil {
			return nil, err
		}
		if action != "enable" {
			cause := "admin"
			if action == "disable" {
				cause = "account_disabled"
			}
			if err = db.RevokeClientSessions(r, r.Tx, "user", id, nil, cause, r.Now); err != nil {
				return nil, err
			}
		}
		if action == "disable" {
			if _, err = r.Tx.Exec(r, `INSERT INTO client_events(user_id,event,data) VALUES($1,'account.disabled',jsonb_build_object('reason',$2::text))`, id, reason); err != nil {
				return nil, err
			}
		}
		if err = r.Audit("user."+action, "user", id.String(), "success", &before, &after); err != nil {
			return nil, err
		}
		if action == "enable" || action == "disable" {
			return record(r, userList, "u.id=$1", id)
		}
		return body, nil
	}
}

func deviceAction(action string) auth.Handler {
	return func(r *request) (any, error) {
		id, err := target(r)
		if err != nil {
			return nil, err
		}
		if r.C.Request.ContentLength != 0 {
			return nil, invalid
		}
		if _, err = r.Tx.Exec(r, "SELECT id FROM users WHERE id=(SELECT user_id FROM devices WHERE id=$1) FOR UPDATE", id); err != nil {
			return nil, err
		}
		before, err := lock(r, "devices", id)
		if err != nil {
			return nil, err
		}
		if before.Status == "unbound" && action != "unbind" {
			return nil, auth.Problem(409, "INVALID_STATE_TRANSITION")
		}
		after := before
		switch action {
		case "enable":
			after.Status = "active"
		case "disable":
			after.Status = "disabled"
		case "unbind":
			after.Status = "unbound"
		}
		if after.Status == before.Status {
			after.Unchanged = true
			if err = r.Audit("device."+action, "device", id.String(), "success", &before, &after); err != nil {
				return nil, err
			}
			return record(r, deviceList, "d.id=$1", id)
		}
		after.Version++
		_, err = r.Tx.Exec(r, "UPDATE devices SET status=$2,version=version+1,updated_at=now() WHERE id=$1", id, after.Status)
		if err != nil {
			return nil, err
		}
		if action != "enable" {
			cause := "device_disabled"
			if action == "unbind" {
				cause = "device_unbound"
			}
			if err = db.RevokeClientSessions(r, r.Tx, "device", id, nil, cause, r.Now); err != nil {
				return nil, err
			}
		}
		if err = r.Audit("device."+action, "device", id.String(), "success", &before, &after); err != nil {
			return nil, err
		}
		return record(r, deviceList, "d.id=$1", id)
	}
}
