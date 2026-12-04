package auth

import (
	"crypto/ed25519"
	"errors"
	"regexp"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jumpsre/ainm/services/api/internal/db"
)

const refreshTTL = 30 * 24 * time.Hour

var proofInvalid = problem{401, "PROOF_INVALID"}
var signatureFormat = regexp.MustCompile(`^[A-Za-z0-9_-]{86}$`)

func (s *ClientService) challenge(r *clientRequest) (any, error) {
	f, err := r.body("device_id")
	if err != nil {
		return nil, err
	}
	device, ok := f.id("device_id")
	if !ok {
		return nil, invalid
	}
	if !s.quota.allow("challenge/"+r.c.ClientIP(), r.now) {
		return nil, limited
	}
	token := randomToken()
	expires := r.now.Add(time.Minute)
	if _, err = r.tx.Exec(r, "DELETE FROM refresh_challenges WHERE expires_at<=$1", r.now); err != nil {
		return nil, err
	}
	_, err = r.tx.Exec(r, "INSERT INTO refresh_challenges VALUES ($1,$2,$3)", digest(token), device, expires)
	return gin.H{"challenge": token, "expires_at": expires}, err
}

func (s *ClientService) refresh(r *clientRequest) (any, error) {
	f, schemaErr := r.body("device_id", "refresh_token", "challenge", "signature")
	var err error
	device, d := f.id("device_id")
	raw, t := f.str("refresh_token", 1, 512)
	challenge, c := f.str("challenge", 1, 128)
	signature, _ := f.str("signature", 86, 86)
	var issuedFor uuid.UUID
	var exp time.Time
	if c {
		err = r.tx.QueryRow(r, "DELETE FROM refresh_challenges WHERE challenge_hash=$1 RETURNING device_id,expires_at", digest(challenge)).Scan(&issuedFor, &exp)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
	}
	if schemaErr != nil || !d || !t || !c || !signatureFormat.MatchString(signature) {
		return nil, invalid
	}
	if !s.quota.allow("refresh/"+r.c.ClientIP(), r.now) {
		return nil, limited
	}
	if err != nil || issuedFor != device || !r.now.Before(exp) {
		return nil, proofInvalid
	}
	// Determine the immutable owner, then lock user, device and session in
	// that order so a concurrent key change or admin action is serialized.
	var user uuid.UUID
	err = r.tx.QueryRow(r, "SELECT user_id FROM devices WHERE id=$1", device).Scan(&user)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, proofInvalid
	}
	if err != nil {
		return nil, err
	}
	var status, deviceState string
	var accountExpiry *time.Time
	err = r.tx.QueryRow(r, "SELECT status,expires_at FROM users WHERE id=$1 FOR UPDATE", user).Scan(&status, &accountExpiry)
	if err != nil {
		return nil, err
	}
	var pub []byte
	err = r.tx.QueryRow(r, "SELECT status,public_key FROM devices WHERE id=$1 FOR UPDATE", device).Scan(&deviceState, &pub)
	if err != nil {
		return nil, err
	}
	sig, e := url64.DecodeString(signature)
	if e != nil || len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, []byte("ainm-refresh-v1\n"+challenge+"\n"+device.String()), sig) {
		return nil, proofInvalid
	}
	hash := digest(raw)
	var session, family uuid.UUID
	var ended, used bool
	err = r.tx.QueryRow(r, `SELECT s.id,s.family_id,s.revoked_at IS NOT NULL,s.refresh_token_hash<>$1 FROM user_sessions s
 WHERE s.device_id=$2 AND s.expires_at>$3 AND (s.refresh_token_hash=$1 OR s.id IN
 (SELECT session_id FROM rotated_refresh_tokens WHERE token_hash=$1 AND expires_at>$3)) FOR UPDATE`, hash, device, r.now).Scan(&session, &family, &ended, &used)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, unauthorized
	}
	if err != nil {
		return nil, err
	}
	if err = accountState(status, accountExpiry, r.now); err != nil {
		return nil, err
	}
	if deviceState != "active" {
		return nil, deviceDisabled
	}
	if used {
		if err = db.RevokeClientSessions(r, r.tx, "family", family, nil, "reuse_detected", r.now); err != nil {
			return nil, err
		}
		return nil, revoked
	}
	if ended {
		return nil, revoked
	}
	if _, err = r.tx.Exec(r, "DELETE FROM rotated_refresh_tokens WHERE expires_at<=$1", r.now); err != nil {
		return nil, err
	}
	_, err = r.tx.Exec(r, "INSERT INTO rotated_refresh_tokens SELECT refresh_token_hash,id,expires_at FROM user_sessions WHERE id=$1", session)
	if err != nil {
		return nil, err
	}
	next := randomToken()
	_, err = r.tx.Exec(r, "UPDATE user_sessions SET generation=generation+1,refresh_token_hash=$2,expires_at=$3 WHERE id=$1", session, digest(next), r.now.Add(refreshTTL))
	return s.pair(user, device, session, next, s.now()), err
}
