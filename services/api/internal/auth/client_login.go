package auth

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"math/big"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jumpsre/ainm/services/api/internal/db"
	"golang.org/x/crypto/curve25519"
)

type deviceInfo struct {
	install                 uuid.UUID
	key                     []byte
	name, os, arch, version string
}

// Check the public Edwards point through its Montgomery coordinate.
// Both possible x signs have the same membership and order.
func validDeviceKey(raw []byte) bool {
	if len(raw) != ed25519.PublicKeySize {
		return false
	}
	b := bytes.Clone(raw)
	b[31] &= 127
	slices.Reverse(b)
	y := new(big.Int).SetBytes(b)
	one := big.NewInt(1)
	p := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 255), big.NewInt(19))
	if y.Cmp(p) >= 0 || y.Cmp(one) == 0 {
		return false
	}
	// u=(1+y)/(1-y), v²=u(u²+486662u+1).
	inv := new(big.Int).ModInverse(new(big.Int).Sub(one, y), p)
	u := new(big.Int).Add(one, y)
	u.Mul(u, inv).Mod(u, p)
	rhs := new(big.Int).Add(u, big.NewInt(486662))
	rhs.Mul(rhs, u).Add(rhs, one).Mul(rhs, u)
	if big.Jacobi(rhs, p) != 1 {
		return false
	}
	u.FillBytes(b)
	slices.Reverse(b)
	// X25519 rejects small-order inputs. Only public values are used here.
	_, err := curve25519.X25519(make([]byte, 32), b)
	return err == nil
}
func parseDevice(raw json.RawMessage) (deviceInfo, bool) {
	var d deviceInfo
	var f fields
	if json.Unmarshal(raw, &f) != nil || !f.matches("install_id", "public_key", "name", "os", "arch", "client_version") {
		return d, false
	}
	id, i := f.id("install_id")
	name, n := f.str("name", 1, 100)
	version, v := f.str("client_version", 0, 64)
	os, _ := f.str("os", 1, 7)
	arch, _ := f.str("arch", 1, 5)
	encoded, k := f.str("public_key", 43, 43)
	key, err := url64.DecodeString(encoded)
	return deviceInfo{id, key, name, os, arch, version}, i && n && v && k && err == nil && validDeviceKey(key) && slices.Contains([]string{"darwin", "windows", "linux"}, os) && slices.Contains([]string{"amd64", "arm64"}, arch)
}
func randomToken() string {
	var b [32]byte
	rand.Read(b[:])
	return url64.EncodeToString(b[:])
}

func (s *ClientService) clientLogin(r *clientRequest) (any, error) {
	f, err := r.body("login", "password", "device", "remember")
	if err != nil {
		return nil, err
	}
	login, l := f.str("login", 1, 254)
	password, p := f.str("password", 1, 256)
	dev, d := parseDevice(f["device"])
	var remember *bool
	if !l || !p || !d || json.Unmarshal(f["remember"], &remember) != nil || remember == nil {
		return nil, invalid
	}
	select {
	case s.workers <- struct{}{}:
		defer func() { <-s.workers }()
	default:
		return nil, limited
	}
	release, err := s.limits.acquire(r, login, r.c.ClientIP())
	if err != nil {
		return nil, err
	}
	defer release()
	if delay := s.limits.deadline(login, r.c.ClientIP()).Sub(r.now); delay > 0 {
		r.retryAfter = delay
		return nil, limited
	}
	var user uuid.UUID
	var hash, username, display, status string
	var mustChange bool
	var expires *time.Time
	var limit int
	err = r.tx.QueryRow(r, `SELECT id,password_hash,username,display_name,status,expires_at,must_change_password,device_limit FROM users
 WHERE lower(username)=lower($1) OR lower(email)=lower($1) FOR UPDATE`, login).Scan(&user, &hash, &username, &display, &status, &expires, &mustChange, &limit)
	missing := errors.Is(err, pgx.ErrNoRows)
	if missing {
		hash = s.dummyHash
	} else if err != nil {
		return nil, err
	}
	logAttempt := func(reason string) error {
		result := "success"
		if reason != "" {
			result = "failure"
		}
		var id *uuid.UUID
		if !missing {
			id = &user
		}
		_, err := r.tx.Exec(r, `INSERT INTO login_logs(id,occurred_at,subject_type,subject_id,login_name,result,reason,source_ip,user_agent)
 VALUES($1,$2,'user',$3,$4,$5,$6,$7,$8)`, uuid.New(), r.now, id, login, result, reason, r.c.ClientIP(), r.c.Request.UserAgent())
		return err
	}
	deny := func(p problem) (any, error) {
		s.limits.failure(login, r.c.ClientIP(), r.now)
		if err := logAttempt(p.code); err != nil {
			return nil, err
		}
		return nil, p
	}
	valid, upgrade := verifyPassword(hash, password)
	if missing || !valid {
		return deny(credentials)
	}
	if e := accountState(status, expires, r.now); e != nil {
		return deny(e.(problem))
	}
	var device uuid.UUID
	var oldKey []byte
	var state string
	err = r.tx.QueryRow(r, "SELECT id,public_key,status FROM devices WHERE user_id=$1 AND install_id=$2 FOR UPDATE", user, dev.install.String()).Scan(&device, &oldKey, &state)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		var count int
		if err = r.tx.QueryRow(r, "SELECT count(*) FROM devices WHERE user_id=$1 AND status<>'unbound'", user).Scan(&count); err != nil {
			return nil, err
		}
		if count >= limit {
			r.details = gin.H{"device_limit": limit, "device_count": count}
			return deny(problem{403, "DEVICE_LIMIT_REACHED"})
		}
		device = uuid.New()
		_, err = r.tx.Exec(r, "INSERT INTO devices(id,user_id,install_id,public_key,name,os,arch,client_version) VALUES($1,$2,$3,$4,$5,$6,$7,$8)", device, user, dev.install.String(), dev.key, dev.name, dev.os, dev.arch, dev.version)
	case err != nil:
		return nil, err
	case state != "active":
		return deny(deviceDisabled)
	default:
		if !bytes.Equal(oldKey, dev.key) {
			if err = db.RevokeClientSessions(r, r.tx, "device", device, nil, "device_rebound", r.now); err != nil {
				return nil, err
			}
		}
		_, err = r.tx.Exec(r, "UPDATE devices SET name=$2,os=$3,arch=$4,client_version=$5,public_key=$6,updated_at=$7,version=version+1 WHERE id=$1", device, dev.name, dev.os, dev.arch, dev.version, dev.key, r.now)
	}
	if err != nil {
		return nil, err
	}
	if upgrade {
		hash = HashPassword(password)
	}
	if _, err = r.tx.Exec(r, "UPDATE users SET last_login_at=$2,password_hash=$3 WHERE id=$1", user, r.now, hash); err != nil {
		return nil, err
	}
	session := uuid.New()
	refresh := randomToken()
	_, err = r.tx.Exec(r, `INSERT INTO user_sessions(id,user_id,device_id,refresh_token_hash,family_id,generation,created_at,expires_at)
 VALUES($1,$2,$3,$4,$1,0,$5,$6)`, session, user, device, digest(refresh), r.now, r.now.Add(refreshTTL))
	if err != nil {
		return nil, err
	}
	if err = logAttempt(""); err != nil {
		return nil, err
	}
	s.limits.success(login)
	result := s.pair(user, device, session, refresh, s.now())
	result["device_id"] = device
	result["user"] = gin.H{"id": user, "username": username, "display_name": display, "must_change_password": mustChange}
	return result, nil
}
