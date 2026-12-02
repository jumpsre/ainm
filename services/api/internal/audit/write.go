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
	// A present outer pointer records an expiry change, including clearing it.
	ExpiresAt          **time.Time `json:"expires_at,omitempty"`
	Unchanged          bool        `json:"unchanged,omitempty"`
	Status             string      `json:"status,omitempty"`
	Version            int64       `json:"version,omitempty"`
	MustChangePassword *bool       `json:"must_change_password,omitempty"`
	Role               string      `json:"role,omitempty"`
	Default            *bool       `json:"is_default,omitempty"`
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
