package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jumpsre/ainm/services/api/internal/db"
	"github.com/jumpsre/ainm/services/api/internal/secret"
)

var url64 = base64.RawURLEncoding.Strict()

type signingKey struct {
	id  uuid.UUID
	key ed25519.PrivateKey
}

func (s *ClientService) loadKeys(ctx context.Context, envelope *secret.Envelope) error {
	return db.Transaction(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(1768043095)"); err != nil {
			return err
		}
		for _, purpose := range []string{"access", "config"} {
			var k signingKey
			var enc []byte
			err := tx.QueryRow(ctx, "SELECT kid,seed_enc FROM client_signing_keys WHERE purpose=$1", purpose).Scan(&k.id, &enc)
			if errors.Is(err, pgx.ErrNoRows) {
				k.id = uuid.New()
				_, k.key, err = ed25519.GenerateKey(rand.Reader)
				if err != nil {
					return err
				}
				seed := k.key.Seed()
				enc = envelope.Encrypt(k.id, seed)
				clear(seed)
				_, err = tx.Exec(ctx, "INSERT INTO client_signing_keys VALUES($1,$2,$3)", purpose, k.id, enc)
			} else if err == nil {
				seed, e := envelope.Decrypt(k.id, enc)
				if e != nil || len(seed) != ed25519.SeedSize {
					return errors.New("cannot load signing key")
				}
				k.key = ed25519.NewKeyFromSeed(seed)
				clear(seed)
			}
			if err != nil {
				return err
			}
			if purpose == "access" {
				s.access = k
			} else {
				s.config = k
			}
		}
		return nil
	})
}

type accessClaims struct {
	User     uuid.UUID `json:"sub"`
	Device   uuid.UUID `json:"device_id"`
	Session  uuid.UUID `json:"sid"`
	Audience string    `json:"aud"`
	Expiry   float64   `json:"exp"`
	Issued   float64   `json:"iat"`
	Nonce    uuid.UUID `json:"jti"`
}

func jsonSegment(value any) string {
	raw, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	return url64.EncodeToString(raw)
}
func (s *ClientService) header() string {
	return jsonSegment(map[string]string{"alg": "EdDSA", "kid": s.access.id.String(), "typ": "JWT"})
}
func (s *ClientService) pair(user, device, session uuid.UUID, refresh string, now time.Time) map[string]any {
	issued := now.UTC().Truncate(time.Microsecond)
	expires := issued.Add(s.ttl)
	claims := accessClaims{user, device, session, "client", float64(expires.UnixMicro()) / 1e6, float64(issued.UnixMicro()) / 1e6, uuid.New()}
	payload := s.header() + "." + jsonSegment(claims)
	return map[string]any{"access_token": payload + "." + url64.EncodeToString(ed25519.Sign(s.access.key, []byte(payload))), "access_expires_at": expires, "refresh_token": refresh}
}

func (s *ClientService) verify(header string, now time.Time) (accessClaims, error) {
	var claims accessClaims
	scheme, token, ok := strings.Cut(header, " ")
	parts := strings.Split(token, ".")
	if !ok || !strings.EqualFold(scheme, "Bearer") || len(parts) != 3 || parts[0] != s.header() {
		return claims, unauthorized
	}
	signature, err := url64.DecodeString(parts[2])
	if err != nil || url64.EncodeToString(signature) != parts[2] || !ed25519.Verify(s.access.key.Public().(ed25519.PublicKey), []byte(parts[0]+"."+parts[1]), signature) {
		return claims, unauthorized
	}
	raw, err := url64.DecodeString(parts[1])
	if err != nil || json.Unmarshal(raw, &claims) != nil || claims.Audience != "client" || claims.Session == uuid.Nil || claims.Device == uuid.Nil || claims.User == uuid.Nil || claims.Expiry <= claims.Issued {
		return claims, unauthorized
	}
	if now.UnixMicro() >= int64(math.Round(claims.Expiry*1e6)) {
		return claims, problem{401, "TOKEN_EXPIRED"}
	}
	return claims, nil
}
