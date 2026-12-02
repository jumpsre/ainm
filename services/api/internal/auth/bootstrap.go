package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jumpsre/ainm/services/api/internal/audit"
	"github.com/jumpsre/ainm/services/api/internal/db"
	"golang.org/x/crypto/argon2"
)

var ErrSuperadminExists = errors.New("a super administrator already exists")
var usernamePattern = regexp.MustCompile("^[a-z0-9][a-z0-9._-]{2,31}$")

func HashPassword(password string) string {
	var salt [16]byte
	rand.Read(salt[:])
	hash := argon2.IDKey([]byte(password), salt[:], 3, 64*1024, 1, 32)
	return fmt.Sprintf("$argon2id$v=%d$m=65536,t=3,p=1$%s$%s", argon2.Version, base64.RawStdEncoding.EncodeToString(salt[:]), base64.RawStdEncoding.EncodeToString(hash))
}

func CreateSuperadmin(ctx context.Context, pool *pgxpool.Pool, username string) (string, error) {
	if !usernamePattern.MatchString(username) {
		return "", errors.New("invalid administrator username")
	}
	var password string
	err := db.Transaction(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(1768043092)"); err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT FROM admin_roles ar JOIN roles r ON r.id=ar.role_id WHERE r.name='super_admin')").Scan(&exists); err != nil {
			return err
		}
		if exists {
			return ErrSuperadminExists
		}
		id, err := uuid.NewV7()
		if err != nil {
			return err
		}
		password = rand.Text()
		if _, err = tx.Exec(ctx, "INSERT INTO admins(id,username,display_name,password_hash,must_change_password) VALUES ($1,$2,$2,$3,true)", id, username, HashPassword(password)); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, "INSERT INTO admin_roles(admin_id,role_id) VALUES ($1,(SELECT id FROM roles WHERE name='super_admin'))", id); err != nil {
			return err
		}
		resource := id.String()
		return audit.Write(ctx, tx, audit.Event{
			ActorType: "system", ActorName: "anm-api", Action: "admin.create_superadmin",
			ResourceType: "admin", ResourceID: &resource, RequestID: uuid.Must(uuid.NewV7()).String(),
			Result: "success", After: &audit.Changes{Role: "super_admin", Status: "active"},
		})
	})
	if err != nil {
		return "", err
	}
	return password, nil
}
