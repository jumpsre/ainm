package auth

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jumpsre/ainm/services/api/internal/db"
)

func (s *ClientService) clientMe(r *clientRequest) (any, error) {
	var me json.RawMessage
	err := r.tx.QueryRow(r, `SELECT jsonb_build_object('id',u.id,'username',u.username,'display_name',u.display_name,
 'email',u.email,'status',u.status,'expires_at',u.expires_at,'must_change_password',u.must_change_password,
 'device_limit',u.device_limit,'device_count',(SELECT count(*) FROM devices WHERE user_id=u.id AND status<>'unbound'),
 'device',jsonb_build_object('id',d.id,'name',d.name)) FROM users u JOIN devices d ON d.user_id=u.id
 WHERE u.id=$1 AND d.id=$2`, r.User, r.Device).Scan(&me)
	return me, err
}

func (s *ClientService) clientPassword(r *clientRequest) (any, error) {
	f, err := r.body("current_password", "new_password")
	if err != nil {
		return nil, err
	}
	current, c := f.str("current_password", 1, 256)
	next, n := f.str("new_password", 12, 256)
	if !c || !n || !strong(next) || current == next {
		return nil, invalid
	}
	var hash, name string
	err = r.tx.QueryRow(r, "SELECT password_hash,username FROM users WHERE id=$1", r.User).Scan(&hash, &name)
	if err != nil {
		return nil, err
	}
	if strings.EqualFold(name, next) {
		return nil, invalid
	}
	if !s.quota.allow("password/"+r.User.String(), r.now) {
		return nil, limited
	}
	select {
	case s.workers <- struct{}{}:
		defer func() { <-s.workers }()
	default:
		return nil, limited
	}
	if ok, _ := verifyPassword(hash, current); !ok {
		return nil, credentials
	}
	_, err = r.tx.Exec(r, "UPDATE users SET password_hash=$2,must_change_password=false,updated_at=$3,version=version+1 WHERE id=$1", r.User, HashPassword(next), r.now)
	if err != nil {
		return nil, err
	}
	return nil, db.RevokeClientSessions(r, r.tx, "user", r.User, &r.Session, "password_changed", r.now)
}
func (s *ClientService) heartbeat(r *clientRequest) (any, error) {
	f, err := r.body("state", "client_version", "allocation_id")
	if err != nil {
		return nil, err
	}
	state, _ := f.str("state", 1, 16)
	version, ok := f.str("client_version", 0, 64)
	if !ok || !slices.Contains([]string{"disconnected", "connecting", "connected", "reconnecting", "failed", "blocked", "config_invalid", "offline"}, state) {
		return nil, invalid
	}
	var allocation *uuid.UUID
	if string(f["allocation_id"]) != "null" {
		id, ok := f.id("allocation_id")
		if !ok {
			return nil, invalid
		}
		allocation = &id
	}
	tag, err := r.tx.Exec(r, `UPDATE devices SET last_seen_at=$2,last_ip=$3,client_version=$4
 WHERE id=$1 AND ($5::uuid IS NULL OR EXISTS(SELECT FROM ip_allocations WHERE id=$5 AND user_id=$6))`, r.Device, r.now, r.c.ClientIP(), version, allocation, r.User)
	if err == nil && tag.RowsAffected() == 0 {
		return nil, invalid
	}
	return nil, err
}
