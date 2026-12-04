package allocation

import (
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jumpsre/ainm/services/api/internal/audit"
	"github.com/jumpsre/ainm/services/api/internal/auth"
	"github.com/jumpsre/ainm/services/api/internal/db"
)

func change(r *request, op string) (any, error) {
	id, err := target(r)
	if err != nil {
		return nil, err
	}
	var f input
	switch op {
	case "update":
		f, _, err = decode(r, "expires_at", "")
	case "revoke":
		f, _, err = decode(r, "reason", "")
	default:
		if r.C.Request.ContentLength != 0 {
			return nil, invalid
		}
	}
	if err != nil {
		return nil, err
	}
	var user, ip, credential uuid.UUID
	err = r.Tx.QueryRow(r, "SELECT user_id,ip_id,credential_id FROM ip_allocations WHERE id=$1", id).Scan(&user, &ip, &credential)
	if err != nil {
		return nil, missingRow(err)
	}
	if op == "confirm-upstream-disabled" {
		// Lock the panel first, in the same order as a sync or panel update.
		var enabled bool
		err = r.Tx.QueryRow(r, `SELECT p.enabled FROM panels p JOIN nodes n ON n.panel_id=p.id
 JOIN proxy_credentials c ON c.node_id=n.id WHERE c.id=$1 AND c.source='xui' FOR SHARE OF p`, credential).Scan(&enabled)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if enabled {
			return nil, auth.Problem(409, "SYNCED_READ_ONLY")
		}
		if _, err = r.Tx.Exec(r, "SELECT id FROM ip_resources WHERE id=$1 FOR UPDATE", ip); err != nil {
			return nil, err
		}
		if _, err = r.Tx.Exec(r, "SELECT id FROM proxy_credentials WHERE id=$1 FOR UPDATE", credential); err != nil {
			return nil, err
		}
	}
	if _, err = r.Tx.Exec(r, "SELECT id FROM users WHERE id=$1 FOR UPDATE", user); err != nil {
		return nil, err
	}
	var status string
	var def bool
	var expiry *time.Time
	err = r.Tx.QueryRow(r, "SELECT status,is_default,expires_at FROM ip_allocations WHERE id=$1 FOR UPDATE", id).Scan(&status, &def, &expiry)
	if err != nil {
		return nil, missingRow(err)
	}
	before := audit.Changes{Status: status, Default: &def}
	after := before
	if op == "confirm-upstream-disabled" {
		if status != "revoking" {
			return nil, transition
		}
		_, err = r.Tx.Exec(r, `UPDATE ip_allocations SET status='revoked',upstream_disabled_attested_at=now(),upstream_disabled_attested_by=$2,version=version+1,updated_at=now() WHERE id=$1`, id, r.Admin.ID)
		if err != nil {
			return nil, err
		}
		// This records the operator's local attestation. Future allocations
		// must select a usable credential on the released IP's node.
		_, err = r.Tx.Exec(r, "UPDATE proxy_credentials SET upstream_enabled=false,upstream_state='disabled',updated_at=now(),version=version+1 WHERE id=$1", credential)
		if err != nil {
			return nil, err
		}
		err = db.ReleaseIP(r, r.Tx, ip)
		after.Status = "revoked"
	} else {
		if status != "active" {
			return nil, transition
		}
		switch op {
		case "update":
			var stored *time.Time
			err = r.Tx.QueryRow(r, "UPDATE ip_allocations SET expires_at=$2,version=version+1,updated_at=now() WHERE id=$1 RETURNING expires_at", id, f.Expires).Scan(&stored)
			before.ExpiresAt = &expiry
			after.ExpiresAt = &stored
		case "revoke":
			_, err = r.Tx.Exec(r, "UPDATE ip_allocations SET status='revoking',is_default=false,revoked_by=$2,revoked_at=now(),revoke_reason=$3,version=version+1,updated_at=now() WHERE id=$1", id, r.Admin.ID, f.Reason)
			after.Status = "revoking"
			after.Default = new(bool)
		case "set-default":
			if def {
				return record(r, id)
			}
			if err = clearDefault(r, user); err != nil {
				return nil, err
			}
			_, err = r.Tx.Exec(r, "UPDATE ip_allocations SET is_default=true,version=version+1,updated_at=now() WHERE id=$1", id)
			yes := true
			after.Default = &yes
		}
	}
	if err != nil {
		return nil, err
	}
	if op == "revoke" {
		if err = db.AllocationRevoked(r, r.Tx, user, id, "admin"); err != nil {
			return nil, err
		}
	}
	return finish(r, id, user, "allocation."+op, &before, &after)
}
