// Package audit appends events in the caller's business transaction.
package audit

import (
	"context"

	"net/netip"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Changes explicitly lists fields safe to serialize. Raw request bodies,
// free-form notes, credential material and nested objects cannot be passed.
type Changes struct {
	*SystemSettings
	Export *ExportSummary `json:"export,omitempty"`
	// A present outer pointer records an expiry change, including clearing it.
	ExpiresAt          **time.Time `json:"expires_at,omitempty"`
	Unchanged          bool        `json:"unchanged,omitempty"`
	Status             string      `json:"status,omitempty"`
	Version            int64       `json:"version,omitempty"`
	MustChangePassword *bool       `json:"must_change_password,omitempty"`
	Roles              []string    `json:"roles,omitempty"`
	Source             string      `json:"source,omitempty"`
	DeviceLimit        *int        `json:"device_limit,omitempty"`
	DisplayName        *string     `json:"display_name,omitempty"`
	TOTPEnabled        *bool       `json:"totp_enabled,omitempty"`
	Role               string      `json:"role,omitempty"`
	Default            *bool       `json:"is_default,omitempty"`
}

type SystemSettings struct {
	SyncIntervalSeconds int    `json:"sync_interval_seconds"`
	SiteName            string `json:"site_name"`
	ExpiryReminderDays  int    `json:"expiry_reminder_days"`
	RevokeAlertMinutes  int    `json:"revoke_alert_minutes"`
	UserIPRetentionDays int    `json:"user_ip_retention_days"`
}
type ExportSummary struct {
	From   *string `json:"from,omitempty"`
	To     *string `json:"to,omitempty"`
	Action *string `json:"action,omitempty"`
	Rows   int     `json:"rows"`
}

type Event struct {
	ActorType     string
	ActorID       *uuid.UUID
	ActorName     string
	Action        string
	ResourceType  string
	ResourceID    *string
	Before, After *Changes
	SourceIP      *netip.Addr
	RequestID     string
	Result        string
}

func Write(ctx context.Context, tx pgx.Tx, event Event) error {
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_logs
 (id,actor_type,actor_id,actor_name,action,resource_type,resource_id,before,after,source_ip,request_id,result)
 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, id, event.ActorType, event.ActorID, event.ActorName, event.Action, event.ResourceType, event.ResourceID, event.Before, event.After, event.SourceIP, event.RequestID, event.Result)
	return err
}
