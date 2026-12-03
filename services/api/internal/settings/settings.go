package settings

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/jumpsre/ainm/services/api/internal/audit"
	"github.com/jumpsre/ainm/services/api/internal/auth"
	"github.com/jumpsre/ainm/services/api/internal/httpx"
)

func Register(router *gin.Engine, s interface {
	Protected(string, bool, int, auth.Handler) gin.HandlerFunc
}) {
	router.GET("/admin/v1/settings", s.Protected("system:read", false, 200, get))
	router.PATCH("/admin/v1/settings", s.Protected("system:write", false, 200, patch))
}

const columns = "site_name,expiry_reminder_days,revoke_alert_minutes,user_ip_retention_days,sync_interval_seconds"

func get(r *auth.Request) (any, error) {
	var out json.RawMessage
	err := r.Tx.QueryRow(r, "SELECT row_to_json(s) FROM (SELECT "+columns+" FROM settings WHERE id) s").Scan(&out)
	return out, err
}
func patch(r *auth.Request) (any, error) {
	invalid := auth.Problem(400, "VALIDATION_FAILED")
	fields, ok := httpx.Decode[map[string]json.RawMessage](r.C)
	if !ok || len(*fields) == 0 {
		return nil, invalid
	}
	var site *string
	nums := map[string]int{}
	for key, raw := range *fields {
		if string(raw) == "null" {
			return nil, invalid
		}
		if key == "site_name" {
			if json.Unmarshal(raw, &site) != nil || *site == "" || utf8.RuneCountInString(*site) > 100 || strings.ContainsRune(*site, 0) {
				return nil, invalid
			}
			continue
		}
		min, max := 1, 90
		switch key {
		case "expiry_reminder_days":
		case "revoke_alert_minutes":
			max = 10080
		case "sync_interval_seconds":
			min, max = 30, 3600
		case "user_ip_retention_days":
			min, max = 0, 365
		default:
			return nil, invalid
		}
		var n int
		if json.Unmarshal(raw, &n) != nil || n < min || n > max {
			return nil, invalid
		}
		nums[key] = n
	}
	before, after := audit.Changes{SystemSettings: new(audit.SystemSettings)}, audit.Changes{SystemSettings: new(audit.SystemSettings)}
	err := r.Tx.QueryRow(r, "SELECT "+columns+",version FROM settings WHERE id FOR UPDATE").Scan(&before.SiteName, &before.ExpiryReminderDays, &before.RevokeAlertMinutes, &before.UserIPRetentionDays, &before.SyncIntervalSeconds, &before.Version)
	if err != nil {
		return nil, err
	}
	err = r.Tx.QueryRow(r, `UPDATE settings SET site_name=coalesce($1,site_name),
 expiry_reminder_days=coalesce(($2::jsonb->>'expiry_reminder_days')::int,expiry_reminder_days),
 revoke_alert_minutes=coalesce(($2::jsonb->>'revoke_alert_minutes')::int,revoke_alert_minutes),
 user_ip_retention_days=coalesce(($2::jsonb->>'user_ip_retention_days')::int,user_ip_retention_days),
 sync_interval_seconds=coalesce(($2::jsonb->>'sync_interval_seconds')::int,sync_interval_seconds),
 version=version+1,updated_at=now() WHERE id RETURNING `+columns+",version", site, nums).Scan(&after.SiteName, &after.ExpiryReminderDays, &after.RevokeAlertMinutes, &after.UserIPRetentionDays, &after.SyncIntervalSeconds, &after.Version)
	if err != nil {
		return nil, err
	}
	if err = r.Audit("settings.update", "settings", "", "success", &before, &after); err != nil {
		return nil, err
	}
	return after.SystemSettings, nil
}
