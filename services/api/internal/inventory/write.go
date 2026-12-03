package inventory

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jumpsre/ainm/services/api/internal/audit"
	"github.com/jumpsre/ainm/services/api/internal/auth"
	"github.com/jumpsre/ainm/services/api/internal/db"
	"github.com/jumpsre/ainm/services/api/internal/secret"
)

func (k resource) create(env *secret.Envelope) auth.Handler {
	return func(r *request) (any, error) {
		raw, e := body(r)
		if e != nil {
			return nil, e
		}
		f, e := k.parse(raw, true)
		if e != nil {
			return nil, e
		}
		keys := r.C.Request.Header.Values("Idempotency-Key")
		if k != ips || len(keys) == 0 {
			return k.insert(r, env, f)
		}
		if len(keys) != 1 || utf8.RuneCountInString(keys[0]) < 8 || !textOK(keys[0], 128) {
			return nil, invalid
		}
		data, e := json.Marshal(raw)
		if e != nil {
			return nil, e
		}
		hash := sha256.Sum256(data)
		var op string
		var stored []byte
		var response json.RawMessage
		e = r.Tx.QueryRow(r, "SELECT operation,request_hash,response_body FROM idempotency_keys WHERE admin_id=$1 AND key=$2", r.Admin.ID, keys[0]).Scan(&op, &stored, &response)
		if e == nil {
			if op == "createIp" && bytes.Equal(stored, hash[:]) {
				return response, nil
			}
			return nil, auth.ProblemWithDetails(409, "ALREADY_EXISTS", map[string]string{"field": "Idempotency-Key"})
		}
		if !errors.Is(e, pgx.ErrNoRows) {
			return nil, e
		}
		result, e := k.insert(r, env, f)
		if e != nil {
			return nil, e
		}
		_, e = r.Tx.Exec(r, "INSERT INTO idempotency_keys(admin_id,key,operation,request_hash,response_status,response_body) VALUES($1,$2,'createIp',$3,201,$4)", r.Admin.ID, keys[0], hash[:], result)
		return result, sqlError(e)
	}
}
func (k resource) insert(r *request, env *secret.Envelope, f fields) (any, error) {
	id := uuid.Must(uuid.NewV7())
	if err := k.add(r, env, id, f); err != nil {
		return nil, err
	}
	return k.get(r, id)
}

// add inserts allowlisted columns and appends the audit event in the same transaction.
func (k resource) add(r *request, env *secret.Envelope, id uuid.UUID, f fields) error {
	if k == nodes {
		tr, _ := f["transport"].(object)
		if e := validateTransport(f["protocol"].(string), tr); e != nil {
			return e
		}
	}
	if node := f["node_id"]; node != nil {
		var protocol string
		e := r.Tx.QueryRow(r, "SELECT protocol FROM nodes WHERE id=$1 AND NOT retired FOR KEY SHARE", node).Scan(&protocol)
		if errors.Is(e, pgx.ErrNoRows) && k == ips {
			return invalid
		}
		if e != nil {
			return sqlError(e)
		}
		if k == credentials {
			if e = validateCredential(protocol, f); e != nil {
				return e
			}
			if f["label"] == nil {
				f["label"] = ""
			}
			f["secret_enc"] = env.Encrypt(id, []byte(f["secret"].(string)))
			delete(f, "secret")
		}
	}
	f["id"] = id
	keys := slices.Sorted(maps.Keys(f))
	args := make([]any, len(keys))
	slots := make([]string, len(keys))
	for i, key := range keys {
		args[i] = f[key]
		slots[i] = fmt.Sprintf("$%d", i+1)
	}
	_, e := r.Tx.Exec(r, "INSERT INTO "+k.table+" ("+strings.Join(keys, ",")+") VALUES ("+strings.Join(slots, ",")+")", args...)
	if e != nil {
		return sqlError(e)
	}
	return r.Audit(k.name+".create", k.name, id.String(), "success", nil, &audit.Changes{Version: 1})
}
func validateCredential(protocol string, f fields) error {
	if v, ok := f["secret"].(string); ok && oneOf(protocol, "vless vmess") {
		if _, e := uuid.Parse(v); e != nil {
			return invalid
		}
	}
	if u, ok := f["username"].(string); ok && u != "" && !oneOf(protocol, "socks5 http") {
		return invalid
	}
	return nil
}
func (k resource) lock(r *request, id uuid.UUID) (audit.Changes, error) {
	status, source, extra := "status", "''", ""
	if k == credentials {
		status, source = "''", "source"
		extra = " AND deleted_at IS NULL"
	}
	if k == nodes {
		source = "CASE WHEN kind='xui' THEN 'xui' ELSE 'manual' END"
		extra = " AND NOT retired"
	}
	var current audit.Changes
	e := r.Tx.QueryRow(r, "SELECT "+status+",version,"+source+" FROM "+k.table+" WHERE id=$1"+extra+" FOR UPDATE", id).Scan(&current.Status, &current.Version, &current.Source)
	if e == nil && current.Source == "xui" {
		return current, auth.Problem(409, "SYNCED_READ_ONLY")
	}
	return current, sqlError(e)
}
func (k resource) edit(env *secret.Envelope) identified {
	return func(r *request, id uuid.UUID) (any, error) {
		raw, e := body(r)
		if e != nil {
			return nil, e
		}
		f, e := k.parse(raw, false)
		if e != nil {
			return nil, e
		}
		old, e := k.lock(r, id)
		if e != nil {
			return nil, e
		}
		if old.Version != f["version"].(int64) {
			return nil, stale
		}
		delete(f, "version")
		switch k {
		case nodes:
			if tr, ok := f["transport"].(object); ok {
				var protocol string
				if e = r.Tx.QueryRow(r, "SELECT protocol FROM nodes WHERE id=$1", id).Scan(&protocol); e != nil {
					return nil, e
				}
				if e = validateTransport(protocol, tr); e != nil {
					return nil, e
				}
			}
		case credentials:
			var protocol string
			var encrypted []byte
			var upstreamState string
			if e = r.Tx.QueryRow(r, "SELECT n.protocol,c.secret_enc,c.upstream_state FROM proxy_credentials c JOIN nodes n ON n.id=c.node_id WHERE c.id=$1", id).Scan(&protocol, &encrypted, &upstreamState); e != nil {
				return nil, e
			}
			if e = validateCredential(protocol, f); e != nil {
				return nil, e
			}
			if s, ok := f["secret"].(string); ok {
				delete(f, "secret")
				current, e := env.Decrypt(id, encrypted)
				if e != nil {
					return nil, e
				}
				defer clear(current)
				if !bytes.Equal(current, []byte(s)) {
					f["secret_enc"] = env.Encrypt(id, []byte(s))
					if upstreamState == "disabled" {
						f["upstream_enabled"] = nil
						f["upstream_state"] = "unknown"
					}
				}
			}
		case ips:
			if _, changing := f["node_id"]; changing {
				var blocked bool
				e = r.Tx.QueryRow(r, `SELECT EXISTS(SELECT FROM ip_allocations WHERE ip_id=$1 AND status IN ('pending','active','revoking') AND node_id IS DISTINCT FROM $2::uuid)`, id, f["node_id"]).Scan(&blocked)
				if e != nil {
					return nil, e
				}
				if blocked {
					return nil, inUse
				}
				if node := f["node_id"]; node != nil {
					var found uuid.UUID
					if e = r.Tx.QueryRow(r, "SELECT id FROM nodes WHERE id=$1 AND NOT retired FOR KEY SHARE", node).Scan(&found); errors.Is(e, pgx.ErrNoRows) {
						return nil, invalid
					} else if e != nil {
						return nil, e
					}
				}
			}
		}
		return k.apply(r, id, f, old, "update")
	}
}
func (k resource) bumpChangedConfigs(r *request, id uuid.UUID, f fields) error {
	columns, foreign := "name server_address server_port transport status expires_at", "node_id"
	if k == ips {
		columns, foreign = "label country region city asn isp ip_type status expires_at", "ip_id"
	}
	if k == credentials {
		columns, foreign = "username", "credential_id"
	}
	_, changed := f["secret_enc"]
	for _, col := range strings.Fields(columns) {
		value, ok := f[col]
		if !ok || changed {
			continue
		}
		err := r.Tx.QueryRow(r, "SELECT "+col+" IS DISTINCT FROM $2 FROM "+k.table+" WHERE id=$1", id, value).Scan(&changed)
		if err != nil {
			return err
		}
	}
	if !changed {
		return nil
	}
	rows, e := r.Tx.Query(r, "SELECT id FROM users WHERE id IN (SELECT user_id FROM ip_allocations WHERE "+foreign+"=$1 AND status='active') ORDER BY id FOR UPDATE", id)
	if e != nil {
		return e
	}
	ids, e := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if e != nil {
		return e
	}
	for _, user := range ids {
		if err := db.BumpConfig(r, r.Tx, user, k.name+".update"); err != nil {
			return err
		}
	}
	return nil
}
func (k resource) apply(r *request, id uuid.UUID, f fields, before audit.Changes, action string) (any, error) {
	if err := k.bumpChangedConfigs(r, id, f); err != nil {
		return nil, err
	}
	args := []any{id}
	sets := []string{"updated_at=now()", "version=version+1"}
	for _, key := range slices.Sorted(maps.Keys(f)) {
		args = append(args, f[key])
		sets = append(sets, fmt.Sprintf("%s=$%d", key, len(args)))
	}
	_, e := r.Tx.Exec(r, "UPDATE "+k.table+" SET "+strings.Join(sets, ",")+" WHERE id=$1", args...)
	if e != nil {
		return nil, sqlError(e)
	}
	after := before
	after.Version++
	if v, ok := f["status"].(string); ok {
		after.Status = v
	}
	if e = r.Audit(k.name+"."+action, k.name, id.String(), "success", &before, &after); e != nil {
		return nil, e
	}
	return k.get(r, id)
}
func adminState(s string) bool {
	return oneOf(s, "pending_check available maintenance abnormal disabled")
}
func changeStatus(r *request, id uuid.UUID) (any, error) {
	raw, e := body(r)
	if e != nil {
		return nil, e
	}
	var status string
	if json.Unmarshal(raw["status"], &status) != nil || string(raw["status"]) == "null" {
		return nil, invalid
	}
	if !adminState(status) && !oneOf(status, "expired allocated") {
		return nil, invalid
	}
	if !adminState(status) {
		return nil, transition
	}
	f := fields{"status": status}
	for k, b := range raw {
		if k == "status" {
			continue
		}
		var note string
		if k != "note" || string(b) == "null" || json.Unmarshal(b, &note) != nil || !textOK(note, 500) {
			return nil, invalid
		}
		f[k] = note
	}
	old, e := ips.lock(r, id)
	if e != nil {
		return nil, e
	}
	// Allocation and expiry have their own lifecycles. An operator can
	// disable or flag an allocated exit without releasing the allocation.
	if old.Status == "expired" {
		var renewed bool
		if e = r.Tx.QueryRow(r, "SELECT expires_at IS NULL OR expires_at>now() FROM ip_resources WHERE id=$1", id).Scan(&renewed); e != nil {
			return nil, e
		}
		if !renewed {
			return nil, transition
		}
	}
	if old.Status == "allocated" && !oneOf(status, "abnormal disabled") {
		return nil, transition
	}
	if status == "pending_check" || status == "available" {
		var held bool
		e = r.Tx.QueryRow(r, "SELECT EXISTS(SELECT FROM ip_allocations WHERE ip_id=$1 AND status IN ('pending','active','revoking'))", id).Scan(&held)
		if e != nil {
			return nil, e
		}
		if held {
			return nil, transition
		}
	}
	return ips.apply(r, id, f, old, "status")
}
func (k resource) remove(r *request, id uuid.UUID) (any, error) {
	before, e := k.lock(r, id)
	if e != nil {
		return nil, e
	}
	query := "DELETE FROM " + k.table + " WHERE id=$1"
	if k == credentials {
		var held, history bool
		e = r.Tx.QueryRow(r, `SELECT EXISTS(SELECT FROM ip_allocations WHERE credential_id=$1 AND status IN ('active','pending','revoking')), EXISTS(SELECT FROM ip_allocations WHERE credential_id=$1)`, id).Scan(&held, &history)
		if e != nil {
			return nil, e
		}
		if held {
			return nil, inUse
		}
		if history {
			query = "UPDATE proxy_credentials SET deleted_at=now(),secret_enc=''::bytea,username=NULL,note='',version=version+1,updated_at=now() WHERE id=$1"
		}
	}
	if _, e = r.Tx.Exec(r, query, id); e != nil {
		return nil, sqlError(e)
	}
	return nil, r.Audit(k.name+".delete", k.name, id.String(), "success", &before, nil)
}
func reveal(env *secret.Envelope) identified {
	return func(r *request, id uuid.UUID) (any, error) {
		var ciphertext []byte
		e := r.Tx.QueryRow(r, "SELECT secret_enc FROM proxy_credentials WHERE id=$1 AND deleted_at IS NULL FOR SHARE", id).Scan(&ciphertext)
		if e != nil {
			return nil, sqlError(e)
		}
		plain, e := env.Decrypt(id, ciphertext)
		if e != nil {
			return nil, e
		}
		defer clear(plain)
		return gin.H{"secret": string(plain)}, r.Audit("credential.reveal-secret", "credential", id.String(), "success", nil, nil)
	}
}
