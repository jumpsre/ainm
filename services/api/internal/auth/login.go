package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jumpsre/ainm/services/api/internal/db"
	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/argon2"
)

type penalty struct {
	count     int
	until     time.Time
	notBefore time.Time
}
type limiter struct {
	mu      sync.Mutex
	entries map[string]penalty
	active  map[string]chan struct{}
	sweep   time.Time
}

const maxCredentialDelay = 1600 * time.Millisecond

// Snapshot the deadline once. Later failures apply to new arrivals and
// cannot keep moving the deadline of a caller who is already waiting.
func (l *limiter) deadline(account, ip string) time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	accountDeadline := l.entries["account/"+strings.ToLower(account)].notBefore
	ipDeadline := l.entries["ip/"+ip].notBefore
	if ipDeadline.After(accountDeadline) {
		return ipDeadline
	}
	return accountDeadline
}

// Serialize password attempts sharing either dimension. The service-wide
// admission bound also covers requests waiting on the expensive hash workers.
func (l *limiter) acquire(ctx context.Context, account, ip string) (func(), error) {
	keys := []string{"account/" + strings.ToLower(account), "ip/" + ip}
	for {
		l.mu.Lock()
		var busy chan struct{}
		for _, key := range keys {
			if busy = l.active[key]; busy != nil {
				break
			}
		}
		if busy == nil {
			if l.active == nil {
				l.active = make(map[string]chan struct{})
			}
			done := make(chan struct{})
			for _, key := range keys {
				l.active[key] = done
			}
			l.mu.Unlock()
			return func() {
				l.mu.Lock()
				defer l.mu.Unlock()
				for _, key := range keys {
					delete(l.active, key)
				}
				close(done)
			}, nil
		}
		l.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-busy:
		}
	}
}
func waitUntil(ctx context.Context, deadline time.Time) error {
	if delay := time.Until(deadline); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return ctx.Err()
}
func (l *limiter) begin(r *Request) error {
	return waitUntil(r, l.deadline(r.loginName, r.C.ClientIP()))
}
func (l *limiter) failure(account, ip string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.entries == nil {
		l.entries = make(map[string]penalty)
	}
	if !l.sweep.After(now) {
		for k, p := range l.entries {
			if !p.until.After(now) {
				delete(l.entries, k)
			}
		}
		l.sweep = now.Add(time.Minute)
	}
	count := 0
	for _, key := range []string{"account/" + strings.ToLower(account), "ip/" + ip} {
		p := l.entries[key]
		if !p.until.After(now) {
			p.count = 0
		}
		p.count = min(p.count+1, 6)
		p.until = now.Add(10 * time.Minute)
		p.notBefore = now.Add(min(maxCredentialDelay, 50*time.Millisecond<<(p.count-1)))
		l.entries[key] = p
		count = max(count, p.count)
	}
	return (50 * time.Millisecond) << (count - 1)
}
func (l *limiter) success(account string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, "account/"+strings.ToLower(account))
}

func verifyPassword(encoded, password string) (valid, upgrade bool) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" {
		return
	}
	var mem, rounds uint32
	var parallel uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &mem, &rounds, &parallel); err != nil || parallel < 1 || parallel > 16 || rounds < 1 || rounds > 10 || mem < 8*uint32(parallel) || mem > 256*1024 {
		return
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 8 {
		return
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) != 32 {
		return
	}
	got := argon2.IDKey([]byte(password), salt, rounds, mem, parallel, 32)
	return subtle.ConstantTimeCompare(got, want) == 1, mem < 65536 || rounds < 3
}

func length(s string, min, max int) bool {
	n := utf8.RuneCountInString(s)
	return n >= min && n <= max && !strings.ContainsRune(s, 0)
}
func strong(s string) bool {
	return length(s, 10, 256) && len(strings.TrimSpace(s)) > 0 && !slices.Contains([]string{"password123", "password1234", "1234567890", "qwerty12345", "administrator", "letmein12345", "12345678901", "123456789012", "qwertyuiop", "password12345", "admin123456", "welcome123", "iloveyou123", "changeme123", "letmein1234", "password123!"}, strings.ToLower(s))
}

const logSQL = `INSERT INTO login_logs(id,subject_type,subject_id,login_name,result,reason,source_ip,user_agent) VALUES ($1,'admin',$2,$3,$4,$5,$6,$7)`

func (s *Service) reject(r *Request, reason problem) error {
	now := time.Now()
	r.failureDeadline = now.Add(s.limits.failure(r.loginName, r.C.ClientIP(), now))
	return reason
}

func (s *Service) failed(r *Request, reason string) error {
	var id *uuid.UUID
	if r.Admin.ID != uuid.Nil {
		id = &r.Admin.ID
	}
	// Log even when the caller disconnects while the failure response is delayed.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r), 3*time.Second)
	defer cancel()
	if _, err := s.pool.Exec(ctx, logSQL, uuid.Must(uuid.NewV7()), id, r.loginName, "failure", reason, r.C.ClientIP(), r.C.Request.UserAgent()); err != nil {
		return err
	}
	// A disconnected client may leave, but the next admission still sees the deadline.
	_ = waitUntil(r, r.failureDeadline)
	return nil
}

func (s *Service) login(r *Request) (any, error) {
	body, err := read[struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}](r)
	if err != nil {
		return nil, err
	}
	if !length(body.Username, 1, 64) || !length(body.Password, 1, 256) {
		return nil, invalid
	}
	select {
	case s.loginSlots <- struct{}{}:
		defer func() { <-s.loginSlots }()
	default:
		return nil, problem{429, "RATE_LIMITED"}
	}
	release, err := s.limits.acquire(r, body.Username, r.C.ClientIP())
	if err != nil {
		return nil, err
	}
	defer release()
	r.loginName = body.Username
	if err = s.limits.begin(r); err != nil {
		return nil, err
	}
	var hash string
	err = s.pool.QueryRow(r, `SELECT id,username,password_hash FROM admins WHERE lower(username)=lower($1)`, body.Username).Scan(&r.Admin.ID, &r.Admin.Username, &hash)
	missing := errors.Is(err, pgx.ErrNoRows)
	if missing {
		hash = s.dummyHash
	} else if err != nil {
		return nil, err
	}
	select {
	case s.passwordWorkers <- struct{}{}:
	case <-r.Done():
		return nil, r.Err()
	}
	ok, upgrade := verifyPassword(hash, body.Password)
	<-s.passwordWorkers
	if !ok || missing {
		return nil, s.reject(r, credentials)
	}
	var reply any
	err = db.Transaction(r, s.pool, func(tx pgx.Tx) error {
		r.Tx = tx
		var current, status string
		var initial, bound bool
		err := tx.QueryRow(r, `SELECT password_hash,status,must_change_password,totp_enabled_at IS NOT NULL FROM admins WHERE id=$1 FOR UPDATE`, r.Admin.ID).Scan(&current, &status, &initial, &bound)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && current != hash {
			return s.reject(r, credentials)
		}
		if err != nil {
			return err
		}
		if status != "active" {
			return s.reject(r, problem{403, "ACCOUNT_DISABLED"})
		}
		if upgrade {
			if _, err = r.Tx.Exec(r, "UPDATE admins SET password_hash=$2 WHERE id=$1", r.Admin.ID, HashPassword(body.Password)); err != nil {
				return err
			}
		}
		next := "totp"
		if initial {
			next = "password_change"
		} else if !bound {
			next = "totp_setup"
		}
		if err = s.issue(r, next); err != nil {
			return err
		}
		reply = gin.H{"next": next}
		return r.event("auth.password_accepted", "admin_session", r.SessionID)
	})
	return reply, err
}
func (s *Service) issue(r *Request, stage string) error {
	raw := rand.Text()
	age := 600
	name := preCookie
	var csrfHash []byte
	if stage == "authenticated" {
		age = 43200
		name = sessionCookie
		r.csrf = csrfToken(raw)
		csrfHash = digest(r.csrf)
	}
	r.SessionID = uuid.Must(uuid.NewV7())
	err := r.Tx.QueryRow(r, `INSERT INTO admin_sessions(id,admin_id,session_hash,csrf_hash,stage,source_ip,user_agent,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,clock_timestamp()+$8::integer*interval '1 second') RETURNING expires_at`, r.SessionID, r.Admin.ID, digest(raw), csrfHash, stage, r.C.ClientIP(), r.C.Request.UserAgent(), age).Scan(&r.expires)
	if err != nil {
		return err
	}
	s.cookie(r, name, raw, age)
	return nil
}
func revokeAll(r *Request, id uuid.UUID) error {
	_, err := r.Tx.Exec(r, `UPDATE admin_sessions SET revoked_at=clock_timestamp() WHERE admin_id=$1 AND revoked_at IS NULL`, id)
	return err
}
func (s *Service) initial(r *Request) (any, error) {
	body, err := read[struct {
		Password string `json:"new_password"`
	}](r)
	if err != nil {
		return nil, err
	}
	if !strong(body.Password) || strings.EqualFold(body.Password, r.Admin.Username) {
		return nil, invalid
	}
	var old string
	if err = r.Tx.QueryRow(r, "SELECT password_hash FROM admins WHERE id=$1 AND must_change_password", r.Admin.ID).Scan(&old); errors.Is(err, pgx.ErrNoRows) {
		return nil, unauthorized
	} else if err != nil {
		return nil, err
	}
	if same, _ := verifyPassword(old, body.Password); same {
		return nil, invalid
	}
	_, err = r.Tx.Exec(r, "UPDATE admins SET password_hash=$2,must_change_password=false,updated_at=now(),version=version+1 WHERE id=$1", r.Admin.ID, HashPassword(body.Password))
	if err != nil {
		return nil, err
	}
	if err = revokeAll(r, r.Admin.ID); err != nil {
		return nil, err
	}
	next := "totp_setup"
	if r.Admin.Enabled {
		next = "totp"
	}
	if err = s.issue(r, next); err != nil {
		return nil, err
	}
	return gin.H{"next": next}, r.event("auth.initial_password", "admin", r.Admin.ID)
}
func (s *Service) setup(r *Request) (any, error) {
	if r.Admin.Enabled {
		return nil, problem{409, "INVALID_STATE_TRANSITION"}
	}
	// Accept an empty JSON object from clients that always encode requests.
	if r.C.Request.ContentLength != 0 {
		if _, err := read[struct{}](r); err != nil {
			return nil, err
		}
	}
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "AI Network Manager", AccountName: r.Admin.Username, SecretSize: 20})
	if err != nil {
		return nil, err
	}
	_, err = r.Tx.Exec(r, "UPDATE admins SET totp_secret_enc=$2 WHERE id=$1", r.Admin.ID, s.secrets.Encrypt(r.Admin.ID, []byte(key.Secret())))
	if err != nil {
		return nil, err
	}
	return gin.H{"secret": key.Secret(), "otpauth_url": key.URL()}, r.event("auth.totp_setup", "admin", r.Admin.ID)
}
func (s *Service) consumeTOTP(r *Request, code string) error {
	var cipher []byte
	var last *int64
	if err := r.Tx.QueryRow(r, "SELECT totp_secret_enc,totp_last_step FROM admins WHERE id=$1", r.Admin.ID).Scan(&cipher, &last); err != nil {
		return err
	}
	if len(cipher) == 0 {
		return badCode
	}
	key, err := s.secrets.Decrypt(r.Admin.ID, cipher)
	defer clear(key)
	if err != nil {
		return err
	}
	step := s.now().Unix() / 30
	for _, candidate := range []int64{step, step - 1, step + 1} {
		want, err := totp.GenerateCode(string(key), time.Unix(candidate*30, 0))
		if err != nil {
			return err
		}
		if subtle.ConstantTimeCompare([]byte(want), []byte(code)) == 1 {
			if last != nil && candidate <= *last {
				return badCode
			}
			_, err = r.Tx.Exec(r, "UPDATE admins SET totp_last_step=$2 WHERE id=$1", r.Admin.ID, candidate)
			return err
		}
	}
	return badCode
}

type codeBody struct {
	Code string `json:"code"`
}

func sixDigits(code string) bool { return len(code) == 6 && strings.Trim(code, "0123456789") == "" }
func (s *Service) verifyInput(r *Request) error {
	b, err := read[codeBody](r)
	if err != nil {
		return err
	}
	if !sixDigits(b.Code) {
		return invalid
	}
	if err = s.limits.begin(r); err != nil {
		return err
	}
	err = s.consumeTOTP(r, b.Code)
	if errors.Is(err, badCode) {
		return s.reject(r, badCode)
	}
	return err
}
func (s *Service) confirm(r *Request) (any, error) {
	if r.Admin.Enabled {
		return nil, unauthorized
	}
	if err := s.verifyInput(r); err != nil {
		return nil, err
	}
	if _, err := r.Tx.Exec(r, "UPDATE admins SET totp_enabled_at=now() WHERE id=$1", r.Admin.ID); err != nil {
		return nil, err
	}
	codes := make([]string, 8)
	for i := range codes {
		codes[i] = rand.Text()
		_, err := r.Tx.Exec(r, "INSERT INTO admin_recovery_codes(id,admin_id,code_hash) VALUES($1,$2,$3)", uuid.Must(uuid.NewV7()), r.Admin.ID, recoveryHash(codes[i]))
		if err != nil {
			return nil, err
		}
	}
	if err := revokeAll(r, r.Admin.ID); err != nil {
		return nil, err
	}
	r.Admin.Enabled = true
	session, err := s.complete(r, "auth.totp_confirm")
	return gin.H{"recovery_codes": codes, "session": session}, err
}
func recoveryHash(code string) string {
	return base64.RawStdEncoding.EncodeToString(digest("recovery/" + code))
}
func (s *Service) verify(r *Request) (any, error) {
	if !r.Admin.Enabled {
		return nil, unauthorized
	}
	if err := s.verifyInput(r); err != nil {
		return nil, err
	}
	return s.complete(r, "auth.totp")
}
func (s *Service) recovery(r *Request) (any, error) {
	b, err := read[codeBody](r)
	if err != nil {
		return nil, err
	}
	if !length(b.Code, 8, 32) {
		return nil, invalid
	}
	if !r.Admin.Enabled {
		return nil, unauthorized
	}
	if err = s.limits.begin(r); err != nil {
		return nil, err
	}
	result, err := r.Tx.Exec(r, `UPDATE admin_recovery_codes SET used_at=now() WHERE admin_id=$1 AND code_hash=$2 AND used_at IS NULL`, r.Admin.ID, recoveryHash(b.Code))
	if err != nil {
		return nil, err
	}
	if result.RowsAffected() != 1 {
		return nil, s.reject(r, credentials)
	}
	return s.complete(r, "auth.recovery")
}
func (s *Service) complete(r *Request, action string) (any, error) {
	if _, err := r.Tx.Exec(r, "UPDATE admin_sessions SET revoked_at=now() WHERE id=$1", r.SessionID); err != nil {
		return nil, err
	}
	s.cookie(r, preCookie, "", -1)
	if err := s.issue(r, "authenticated"); err != nil {
		return nil, err
	}
	if err := r.Tx.QueryRow(r, "UPDATE admins SET last_login_at=now() WHERE id=$1 RETURNING last_login_at", r.Admin.ID).Scan(&r.Admin.LastLogin); err != nil {
		return nil, err
	}
	if _, err := r.Tx.Exec(r, logSQL, uuid.Must(uuid.NewV7()), r.Admin.ID, r.Admin.Username, "success", "", r.C.ClientIP(), r.C.Request.UserAgent()); err != nil {
		return nil, err
	}
	if err := r.event(action, "admin_session", r.SessionID); err != nil {
		return nil, err
	}
	if err := r.loadPermissions(); err != nil {
		return nil, err
	}
	r.signedIn = true
	return s.me(r)
}
func (s *Service) me(r *Request) (any, error) {
	return gin.H{"admin": r.Admin, "permissions": r.Permissions, "csrf_token": r.csrf, "expires_at": r.expires}, nil
}
