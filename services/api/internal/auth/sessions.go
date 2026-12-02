package auth

import (
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func (s *Service) logout(r *Request) (any, error) {
	if _, err := r.Tx.Exec(r, "UPDATE admin_sessions SET revoked_at=now() WHERE id=$1", r.SessionID); err != nil {
		return nil, err
	}
	s.cookie(r, sessionCookie, "", -1)
	return nil, r.event("auth.logout", "admin_session", r.SessionID)
}
func (s *Service) checkPassword(r *Request, password string) error {
	if err := s.limits.begin(r); err != nil {
		return err
	}
	var hash string
	if err := r.Tx.QueryRow(r, "SELECT password_hash FROM admins WHERE id=$1", r.Admin.ID).Scan(&hash); err != nil {
		return err
	}
	if valid, _ := verifyPassword(hash, password); !valid {
		return s.reject(r, credentials)
	}
	return nil
}
func (s *Service) password(r *Request) (any, error) {
	b, err := read[struct {
		Current *string `json:"current_password"`
		New     string  `json:"new_password"`
	}](r)
	if err != nil {
		return nil, err
	}
	if b.Current == nil || !length(*b.Current, 0, 256) || !strong(b.New) || strings.EqualFold(b.New, r.Admin.Username) || *b.Current == b.New {
		return nil, invalid
	}
	if err = s.checkPassword(r, *b.Current); err != nil {
		return nil, err
	}
	if _, err = r.Tx.Exec(r, "UPDATE admins SET password_hash=$2,updated_at=now(),version=version+1 WHERE id=$1", r.Admin.ID, HashPassword(b.New)); err != nil {
		return nil, err
	}
	if _, err = r.Tx.Exec(r, `UPDATE admin_sessions SET revoked_at=now() WHERE admin_id=$1 AND id<>$2 AND revoked_at IS NULL`, r.Admin.ID, r.SessionID); err != nil {
		return nil, err
	}
	return nil, r.event("auth.change_password", "admin", r.Admin.ID)
}
func (s *Service) reauth(r *Request) (any, error) {
	b, err := read[struct {
		Password *string `json:"password"`
		Code     *string `json:"totp_code"`
	}](r)
	if err != nil {
		return nil, err
	}
	if (b.Password == nil) == (b.Code == nil) {
		return nil, invalid
	}
	if b.Password != nil {
		if !length(*b.Password, 0, 256) {
			return nil, invalid
		}
		err = s.checkPassword(r, *b.Password)
	} else {
		if !sixDigits(*b.Code) {
			return nil, invalid
		}
		if err = s.limits.begin(r); err != nil {
			return nil, err
		}
		err = s.consumeTOTP(r, *b.Code)
		if err == badCode {
			return nil, s.reject(r, badCode)
		}
	}
	if err != nil {
		return nil, err
	}
	if _, err = r.Tx.Exec(r, "UPDATE admin_sessions SET reauthenticated_at=clock_timestamp() WHERE id=$1", r.SessionID); err != nil {
		return nil, err
	}
	return nil, r.event("auth.reauth", "admin_session", r.SessionID)
}
func (s *Service) sessions(r *Request) (any, error) {
	rows, err := r.Tx.Query(r, `SELECT id,created_at,last_seen_at,coalesce(host(source_ip),''),user_agent FROM admin_sessions WHERE admin_id=$1 AND stage='authenticated' AND revoked_at IS NULL AND expires_at>now() AND last_seen_at>now()-interval '30 minutes' ORDER BY created_at DESC,id`, r.Admin.ID)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (gin.H, error) {
		var id uuid.UUID
		var created, last time.Time
		var ip, ua string
		err := row.Scan(&id, &created, &last, &ip, &ua)
		return gin.H{"id": id, "created_at": created, "last_seen_at": last, "source_ip": ip, "user_agent": ua, "current": id == r.SessionID}, err
	})
	return gin.H{"items": items}, err
}
func (s *Service) revoke(r *Request) (any, error) {
	id, err := targetID(r)
	if err != nil {
		return nil, err
	}
	res, err := r.Tx.Exec(r, `UPDATE admin_sessions SET revoked_at=now() WHERE id=$1 AND (admin_id=$2 OR $3) AND stage='authenticated' AND revoked_at IS NULL`, id, r.Admin.ID, slices.Contains(r.Admin.Roles, "super_admin"))
	if err != nil {
		return nil, err
	}
	if res.RowsAffected() != 1 {
		return nil, notFound
	}
	if id == r.SessionID {
		s.cookie(r, sessionCookie, "", -1)
	}
	return nil, r.event("auth.revoke", "admin_session", id)
}
