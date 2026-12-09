package auth

import (
	"crypto/rand"
	"errors"
	"slices"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jumpsre/ainm/services/api/internal/audit"
)

func (s *Service) roles(r *Request) (any, error) {
	rows, err := r.Tx.Query(r, "SELECT name,role_permissions FROM roles ORDER BY name")
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (gin.H, error) {
		var name string
		var perms []string
		err := row.Scan(&name, &perms)
		return gin.H{"name": name, "permissions": perms}, err
	})
	return gin.H{"items": items}, err
}
func (s *Service) admins(r *Request) (any, error) {
	rows, err := r.Tx.Query(r, "SELECT "+adminColumns+" FROM admins a ORDER BY a.username")
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Admin, error) { return adminRecord(row) })
	return gin.H{"items": items}, err
}
func getAdmin(r *Request, id uuid.UUID) (Admin, error) {
	a, err := adminRecord(r.Tx.QueryRow(r, "SELECT "+adminColumns+" FROM admins a WHERE a.id=$1 FOR UPDATE", id))
	if errors.Is(err, pgx.ErrNoRows) {
		err = notFound
	}
	return a, err
}
func replaceRoles(r *Request, id uuid.UUID, roles []string) error {
	if len(roles) == 0 {
		return invalid
	}
	if _, err := r.Tx.Exec(r, "DELETE FROM admin_roles WHERE admin_id=$1", id); err != nil {
		return err
	}
	slices.Sort(roles)
	roles = slices.Compact(roles)
	result, err := r.Tx.Exec(r, "INSERT INTO admin_roles(admin_id,role_id) SELECT $1,id FROM roles WHERE name=ANY($2)", id, roles)
	if err != nil {
		return err
	}
	if result.RowsAffected() != int64(len(roles)) {
		return invalid
	}
	return nil
}
func (s *Service) create(r *Request) (any, error) {
	b, err := read[struct {
		Username string   `json:"username"`
		Display  string   `json:"display_name"`
		Roles    []string `json:"roles"`
	}](r)
	if err != nil {
		return nil, err
	}
	if !usernamePattern.MatchString(b.Username) || !length(b.Display, 0, 100) || len(b.Roles) == 0 {
		return nil, invalid
	}
	id := uuid.Must(uuid.NewV7())
	password := rand.Text()
	_, err = r.Tx.Exec(r, "INSERT INTO admins(id,username,display_name,password_hash) VALUES($1,$2,$3,$4)", id, b.Username, b.Display, HashPassword(password))
	var pgerr *pgconn.PgError
	if errors.As(err, &pgerr) && pgerr.Code == "23505" {
		return nil, problem{409, "ALREADY_EXISTS"}
	}
	if err != nil {
		return nil, err
	}
	if err = replaceRoles(r, id, b.Roles); err != nil {
		return nil, err
	}
	a, err := getAdmin(r, id)
	if err != nil {
		return nil, err
	}
	return gin.H{"admin": a, "initial_password": password}, r.Audit("admin.create", "admin", id.String(), "success", nil, &audit.Changes{Roles: a.Roles, Status: a.Status})
}

var selfProtected = problem{409, "SELF_PROTECTED"}

func protectLast(r *Request, a Admin) error {
	if a.Status != "active" || !slices.Contains(a.Roles, "super_admin") {
		return nil
	}
	var another bool
	err := r.Tx.QueryRow(r, `SELECT EXISTS(SELECT FROM admins a JOIN admin_roles ar ON ar.admin_id=a.id JOIN roles r ON r.id=ar.role_id WHERE a.status='active' AND r.name='super_admin' AND a.id<>$1)`, a.ID).Scan(&another)
	if err != nil {
		return err
	}
	if !another {
		return problem{409, "LAST_SUPER_ADMIN"}
	}
	return nil
}
func targetAdmin(r *Request) (Admin, error) {
	id, err := targetID(r)
	if err != nil {
		return Admin{}, err
	}
	return getAdmin(r, id)
}
func (s *Service) setRoles(r *Request) (any, error) {
	b, err := read[struct {
		Roles []*string `json:"roles"`
	}](r)
	if err != nil {
		return nil, err
	}
	if len(b.Roles) == 0 {
		return nil, invalid
	}
	// A null array element is a shape error, distinct from an unknown role name.
	roles := make([]string, len(b.Roles))
	for i, role := range b.Roles {
		if role == nil {
			return nil, invalid
		}
		roles[i] = *role
	}
	a, err := targetAdmin(r)
	if err != nil {
		return nil, err
	}
	keepsSuper := slices.Contains(roles, "super_admin")
	if a.ID == r.Admin.ID && !keepsSuper && slices.Contains(a.Roles, "super_admin") {
		return nil, selfProtected
	}
	before := &audit.Changes{Roles: a.Roles}
	if err = replaceRoles(r, a.ID, roles); err != nil {
		return nil, err
	}
	if !keepsSuper {
		if err = protectLast(r, a); err != nil {
			return nil, err
		}
	}
	if _, err = r.Tx.Exec(r, "UPDATE admins SET updated_at=now(),version=version+1 WHERE id=$1", a.ID); err != nil {
		return nil, err
	}
	a, err = getAdmin(r, a.ID)
	if err != nil {
		return nil, err
	}
	return a, r.Audit("admin.set_roles", "admin", a.ID.String(), "success", before, &audit.Changes{Roles: a.Roles})
}
func (s *Service) enable(r *Request) (any, error)  { return setStatus(r, "active") }
func (s *Service) disable(r *Request) (any, error) { return setStatus(r, "disabled") }
func setStatus(r *Request, status string) (any, error) {
	a, err := targetAdmin(r)
	if err != nil {
		return nil, err
	}
	action := "admin.enable"
	if status == "disabled" {
		if a.ID == r.Admin.ID {
			return nil, selfProtected
		}
		action = "admin.disable"
		if err = protectLast(r, a); err != nil {
			return nil, err
		}
		if err = revokeAll(r, a.ID); err != nil {
			return nil, err
		}
	}
	_, err = r.Tx.Exec(r, "UPDATE admins SET status=$2,updated_at=now(),version=version+1 WHERE id=$1", a.ID, status)
	if err != nil {
		return nil, err
	}
	before := &audit.Changes{Status: a.Status}
	a.Status = status
	return a, r.Audit(action, "admin", a.ID.String(), "success", before, &audit.Changes{Status: a.Status})
}
func (s *Service) reset(r *Request) (any, error) {
	a, err := targetAdmin(r)
	if err != nil {
		return nil, err
	}
	if a.ID == r.Admin.ID {
		return nil, selfProtected
	}
	password := rand.Text()
	if _, err = r.Tx.Exec(r, `UPDATE admins SET password_hash=$2,must_change_password=true,totp_enabled_at=NULL,totp_secret_enc=NULL,totp_last_step=NULL,updated_at=now(),version=version+1 WHERE id=$1`, a.ID, HashPassword(password)); err != nil {
		return nil, err
	}
	if _, err = r.Tx.Exec(r, "DELETE FROM admin_recovery_codes WHERE admin_id=$1", a.ID); err != nil {
		return nil, err
	}
	if err = revokeAll(r, a.ID); err != nil {
		return nil, err
	}
	enabled, change := false, true
	return gin.H{"initial_password": password}, r.Audit("admin.reset_credentials", "admin", a.ID.String(), "success", &audit.Changes{TOTPEnabled: &a.Enabled}, &audit.Changes{TOTPEnabled: &enabled, MustChangePassword: &change})
}
