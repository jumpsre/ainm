package allocation

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jumpsre/ainm/services/api/internal/audit"
	"github.com/jumpsre/ainm/services/api/internal/auth"
	"github.com/jumpsre/ainm/services/api/internal/db"
	"github.com/jumpsre/ainm/services/api/internal/httpx"
)

type input struct {
	User, IP, Credential        uuid.UUID
	Default                     bool
	Expires                     *time.Time
	Country, City, Type, Reason string
}

func decode(r *request, required, optional string) (input, map[string]json.RawMessage, error) {
	var f input
	raw, ok := httpx.Decode[map[string]json.RawMessage](r.C)
	if !ok {
		return f, nil, invalid
	}
	allowed := strings.Fields(required + " " + optional)
	for _, k := range strings.Fields(required) {
		if (*raw)[k] == nil {
			return f, nil, invalid
		}
	}
	for k, b := range *raw {
		if !slices.Contains(allowed, k) || string(b) == "null" && k != "expires_at" {
			return f, nil, invalid
		}
		var dst any
		switch k {
		case "user_id":
			dst = &f.User
		case "ip_id":
			dst = &f.IP
		case "credential_id":
			dst = &f.Credential
		case "is_default":
			dst = &f.Default
		case "expires_at":
			dst = &f.Expires
		case "country":
			dst = &f.Country
		case "city":
			dst = &f.City
		case "ip_type":
			dst = &f.Type
		case "reason":
			dst = &f.Reason
		}
		if json.Unmarshal(b, dst) != nil {
			return f, nil, invalid
		}
	}
	if (*raw)["country"] != nil && utf8.RuneCountInString(f.Country) != 2 || utf8.RuneCountInString(f.City) > 100 || (*raw)["ip_type"] != nil && !slices.Contains([]string{"residential", "datacenter", "mobile", "other"}, f.Type) || (*raw)["reason"] != nil && (f.Reason == "" || utf8.RuneCountInString(f.Reason) > 500) || strings.ContainsRune(f.City+f.Country+f.Reason, 0) {
		return f, nil, invalid
	}
	return f, *raw, nil
}
func create(r *request, op string) (any, error) {
	required, optional := "user_id ip_id credential_id", "expires_at is_default"
	switch op {
	case "auto":
		required = "user_id"
		optional += " country city ip_type"
	case "replace":
		required = "ip_id credential_id"
		optional = "expires_at"
	}
	f, raw, err := decode(r, required, optional)
	if err != nil {
		return nil, err
	}
	var old *uuid.UUID
	operation := "allocation." + op
	if op == "replace" {
		id, e := target(r)
		if e != nil {
			return nil, e
		}
		old = &id
		operation += "/" + id.String()
		f.Default = true
	}
	keys := r.C.Request.Header.Values("Idempotency-Key")
	if len(keys) == 0 {
		return allocate(r, &f, op, old)
	}
	if len(keys) != 1 || utf8.RuneCountInString(keys[0]) < 8 || utf8.RuneCountInString(keys[0]) > 128 || strings.ContainsRune(keys[0], 0) {
		return nil, invalid
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	hash := sha256.Sum256(data)
	// The primary key serializes even simultaneous first uses of this key.
	tag, err := r.Tx.Exec(r, `INSERT INTO idempotency_keys(admin_id,key,operation,request_hash) VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, r.Admin.ID, keys[0], operation, hash[:])
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		var saved string
		var digest []byte
		var body json.RawMessage
		err = r.Tx.QueryRow(r, "SELECT operation,request_hash,response_body FROM idempotency_keys WHERE admin_id=$1 AND key=$2", r.Admin.ID, keys[0]).Scan(&saved, &digest, &body)
		if err != nil {
			return nil, err
		}
		if saved != operation || !bytes.Equal(hash[:], digest) {
			return nil, auth.Problem(409, "ALREADY_EXISTS")
		}
		return body, nil
	}
	body, err := allocate(r, &f, op, old)
	if err != nil {
		return nil, err
	}
	_, err = r.Tx.Exec(r, "UPDATE idempotency_keys SET response_status=201,response_body=$3 WHERE admin_id=$1 AND key=$2", r.Admin.ID, keys[0], body)
	return body, err
}

const usableCredential = `c.deleted_at IS NULL AND c.purpose='user' AND c.upstream_state IN ('ok','unknown')
 AND c.upstream_enabled IS DISTINCT FROM false AND (c.upstream_expires_at IS NULL OR c.upstream_expires_at>now())`
const freeCredential = `NOT EXISTS(SELECT FROM ip_allocations a WHERE a.credential_id=c.id AND a.status IN ('pending','active','revoking'))`

const candidateIPs = ` FROM ip_resources i JOIN nodes n ON n.id=i.node_id
            WHERE i.status='available' AND i.allocation_mode='exclusive' AND (i.expires_at IS NULL OR i.expires_at>now())
            AND n.status='enabled' AND (n.expires_at IS NULL OR n.expires_at>now())
            AND NOT EXISTS(SELECT FROM ip_allocations a WHERE a.ip_id=i.id AND a.status IN ('pending','active','revoking'))
            AND ($1='' OR upper(i.country)=upper($1)) AND ($2='' OR i.city=$2) AND ($3='' OR i.ip_type=$3)`

func pick(r *request, f *input) error {
	// Lock a single IP before looking for a credential. Locking a joined
	// cross product can hold several IPs while searching for one free pair.
	triedNodes := []uuid.UUID{}
	for {
		var node uuid.UUID
		err := r.Tx.QueryRow(r, `SELECT i.id,i.node_id`+candidateIPs+` AND NOT (i.node_id=ANY($4::uuid[]))
            AND EXISTS(SELECT FROM proxy_credentials c WHERE c.node_id=i.node_id AND `+usableCredential+" AND "+freeCredential+`)
            ORDER BY i.id LIMIT 1 FOR UPDATE OF i SKIP LOCKED`, f.Country, f.City, f.Type, triedNodes).Scan(&f.IP, &node)
		if errors.Is(err, pgx.ErrNoRows) {
			// Recheck with a fresh snapshot. A free credential on a tried node
			// may still be locked, or the competing allocation may now be
			// committed. Only the former is still a credential conflict.
			var blocked bool
			err = r.Tx.QueryRow(r, `SELECT EXISTS(SELECT 1`+candidateIPs+` AND EXISTS(
                SELECT FROM proxy_credentials c WHERE c.node_id=i.node_id AND c.deleted_at IS NULL AND c.purpose='user'
                AND (i.node_id=ANY($4::uuid[]) OR c.upstream_state NOT IN ('ok','unknown')) AND `+freeCredential+`)
                FOR UPDATE OF i SKIP LOCKED)`, f.Country, f.City, f.Type, triedNodes).Scan(&blocked)
			if err != nil {
				return err
			}
			if blocked {
				return credentialUnavailable
			}
			return unavailable
		}
		if err != nil {
			return err
		}
		// A credential can become occupied between the SELECT snapshot and
		// acquiring its row lock. Check again in a fresh statement.
		for {
			err = r.Tx.QueryRow(r, `SELECT c.id FROM proxy_credentials c WHERE c.node_id=$1 AND `+usableCredential+" AND "+freeCredential+`
                ORDER BY c.id LIMIT 1 FOR UPDATE SKIP LOCKED`, node).Scan(&f.Credential)
			if errors.Is(err, pgx.ErrNoRows) {
				break
			}
			if err != nil {
				return err
			}
			var free bool
			err = r.Tx.QueryRow(r, "SELECT "+freeCredential+" FROM proxy_credentials c WHERE c.id=$1", f.Credential).Scan(&free)
			if err != nil {
				return err
			}
			if free {
				return nil
			}
		}
		// Another writer claimed this node's last credential. Other nodes
		// matching the same filter can still supply a pair.
		triedNodes = append(triedNodes, node)
	}
}
func resources(r *request, f input) (*uuid.UUID, error) {
	var node *uuid.UUID
	var status string
	var eligible bool
	err := r.Tx.QueryRow(r, `SELECT node_id,status,allocation_mode='exclusive' AND (expires_at IS NULL OR expires_at>now()) FROM ip_resources WHERE id=$1 FOR UPDATE`, f.IP).Scan(&node, &status, &eligible)
	if err != nil {
		return nil, missingRow(err)
	}
	if status == "allocated" {
		return nil, held
	}
	if !eligible || status != "available" || node == nil {
		return nil, unavailable
	}
	err = r.Tx.QueryRow(r, `SELECT status='enabled' AND (expires_at IS NULL OR expires_at>now()) FROM nodes WHERE id=$1 FOR SHARE`, node).Scan(&eligible)
	if err != nil {
		return nil, missingRow(err)
	}
	if !eligible {
		return nil, unavailable
	}
	err = r.Tx.QueryRow(r, "SELECT node_id=$2 AND "+usableCredential+" FROM proxy_credentials c WHERE c.id=$1 FOR UPDATE", f.Credential, node).Scan(&eligible)
	if err != nil {
		return nil, missingRow(err)
	}
	if !eligible {
		return nil, credentialUnavailable
	}
	// Take a fresh snapshot after waiting for a concurrent credential holder.
	err = r.Tx.QueryRow(r, "SELECT "+freeCredential+" FROM proxy_credentials c WHERE c.id=$1", f.Credential).Scan(&eligible)
	if err != nil {
		return nil, err
	}
	if !eligible {
		return nil, credentialUnavailable
	}
	return node, nil
}
func allocate(r *request, f *input, op string, old *uuid.UUID) (json.RawMessage, error) {
	if op == "auto" {
		if err := pick(r, f); err != nil {
			return nil, err
		}
	}
	if old != nil {
		err := r.Tx.QueryRow(r, "SELECT user_id FROM ip_allocations WHERE id=$1", old).Scan(&f.User)
		if err != nil {
			return nil, missingRow(err)
		}
	}
	node, err := resources(r, *f)
	if err != nil {
		return nil, err
	}
	var enabled bool
	err = r.Tx.QueryRow(r, "SELECT status='active' AND (expires_at IS NULL OR expires_at>clock_timestamp()) FROM users WHERE id=$1 FOR UPDATE", f.User).Scan(&enabled)
	if err != nil {
		return nil, missingRow(err)
	}
	if !enabled {
		return nil, transition
	}
	if old != nil {
		var active bool
		err = r.Tx.QueryRow(r, "SELECT status='active' FROM ip_allocations WHERE id=$1 FOR UPDATE", old).Scan(&active)
		if err != nil {
			return nil, missingRow(err)
		}
		if !active {
			return nil, transition
		}
	}
	if f.Default {
		if err = clearDefault(r, f.User); err != nil {
			return nil, err
		}
	}
	id := uuid.Must(uuid.NewV7())
	_, err = r.Tx.Exec(r, `INSERT INTO ip_allocations(id,user_id,ip_id,node_id,credential_id,is_default,status,expires_at,allocated_by,replaces_allocation_id)
 VALUES($1,$2,$3,$4,$5,$6,'active',$7,$8,$9)`, id, f.User, f.IP, node, f.Credential, f.Default, f.Expires, r.Admin.ID, old)
	if err != nil {
		var p *pgconn.PgError
		if errors.As(err, &p) && p.Code == "23505" {
			switch p.ConstraintName {
			case "uq_alloc_exclusive", "uq_alloc_user_ip":
				return nil, held
			case "uq_alloc_credential":
				return nil, credentialUnavailable
			}
		}
		return nil, err
	}
	_, err = r.Tx.Exec(r, "UPDATE ip_resources SET status='allocated',version=version+1,updated_at=now() WHERE id=$1", f.IP)
	if err != nil {
		return nil, err
	}
	return finish(r, id, f.User, "allocation."+op, nil, &audit.Changes{Status: "active", Default: &f.Default})
}
func clearDefault(r *request, user uuid.UUID) error {
	var previous uuid.UUID
	err := r.Tx.QueryRow(r, "UPDATE ip_allocations SET is_default=false,updated_at=now(),version=version+1 WHERE user_id=$1 AND is_default AND status='active' RETURNING id", user).Scan(&previous)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	wasDefault, noLongerDefault := true, false
	return r.Audit("allocation.clear-default", "allocation", previous.String(), "success", &audit.Changes{Default: &wasDefault}, &audit.Changes{Default: &noLongerDefault})
}
func finish(r *request, id, user uuid.UUID, action string, before, after *audit.Changes) (json.RawMessage, error) {
	if err := db.BumpConfig(r, r.Tx, user, action); err != nil {
		return nil, err
	}
	if err := r.Audit(action, "allocation", id.String(), "success", before, after); err != nil {
		return nil, err
	}
	return record(r, id)
}
