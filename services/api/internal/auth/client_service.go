package auth

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jumpsre/ainm/services/api/internal/config"
	"github.com/jumpsre/ainm/services/api/internal/db"
	"github.com/jumpsre/ainm/services/api/internal/httpx"
)

type ClientService struct {
	settings       config.Service
	streams        *streamHub
	quota          requestQuota
	pool           *pgxpool.Pool
	access, config signingKey
	ttl            time.Duration
	now            func() time.Time
	limits         limiter
	workers        chan struct{}
	dummyHash      string
}

func RegisterClient(router *gin.Engine, pool *pgxpool.Pool, cfg config.Service, clock func() time.Time) (*ClientService, error) {
	s := &ClientService{settings: cfg, pool: pool, now: clock, ttl: time.Duration(cfg.AccessTokenSeconds) * time.Second, workers: make(chan struct{}, 2)}
	if pool != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := s.loadKeys(ctx, cfg.Secrets); err != nil {
			return nil, errors.New("client signing key initialization failed")
		}
		s.dummyHash = HashPassword(rand.Text())
	}
	g := router.Group("/client/v1")
	g.Use(func(c *gin.Context) { c.Header("Cache-Control", "no-store"); c.Next() })
	s.streams = newStreamHub(cfg.StreamContext, pool)
	g.GET("/config", s.protected(false, s.getConfig))
	g.GET("/events", s.protected(false, s.openStream))
	g.POST("/config/ack", s.protected(false, s.ackConfig))
	g.GET("/probe/config", s.protected(false, s.probeConfig))
	g.GET("/signing-keys", s.keys)
	g.POST("/auth/login", s.wrap(s.clientLogin))
	g.POST("/auth/refresh/challenge", s.wrap(s.challenge))
	g.POST("/auth/refresh", s.wrap(s.refresh))
	g.POST("/auth/logout", s.wrap(s.clientLogout))
	g.POST("/auth/password", s.protected(true, s.clientPassword))
	g.GET("/me", s.protected(true, s.clientMe))
	g.POST("/heartbeat", s.protected(false, s.heartbeat))
	return s, nil
}
func (s *ClientService) keys(c *gin.Context) {
	pub := s.config.key.Public().(ed25519.PublicKey)
	fp := sha256.Sum256(pub)
	c.JSON(200, gin.H{"keys": []gin.H{{"kid": s.config.id, "alg": "Ed25519", "public_key": url64.EncodeToString(pub), "fingerprint": hex.EncodeToString(fp[:])}}})
}

type clientRequest struct {
	context.Context
	c   *gin.Context
	tx  pgx.Tx
	now time.Time
	accessClaims
	details    gin.H
	retryAfter time.Duration
}
type afterCommit func()

type clientHandler func(*clientRequest) (any, error)

func (s *ClientService) wrap(h clientHandler) gin.HandlerFunc {
	return func(c *gin.Context) {
		r := &clientRequest{Context: c.Request.Context(), c: c, now: s.now().UTC()}
		var body any
		var denial problem
		err := db.Transaction(r, s.pool, func(tx pgx.Tx) error {
			r.tx = tx
			var err error
			body, err = h(r)
			// A contract denial commits deliberate security effects (a consumed
			// challenge, a revoked family, or a sign-in log). Storage errors roll back.
			if errors.As(err, &denial) {
				return nil
			}
			return err
		})
		if err != nil {
			httpx.Error(c, 500, "INTERNAL", "Request failed.")
			return
		}
		if denial.code != "" {
			if denial.status == 429 {
				seconds := max(1, int((r.retryAfter+time.Second-1)/time.Second))
				c.Header("Retry-After", strconv.Itoa(seconds))
			}
			e := gin.H{"code": denial.code, "message": http.StatusText(denial.status), "request_id": c.GetString(httpx.RequestIDHeader)}
			if r.details != nil {
				e["details"] = r.details
			}
			c.JSON(denial.status, gin.H{"error": e})
			return
		}
		if send, ok := body.(afterCommit); ok {
			send()
			return
		}
		if body == nil {
			c.Status(204)
		} else {
			c.JSON(200, body)
		}
	}
}

// Client objects have a fixed set of required, case-sensitive fields.
type fields map[string]json.RawMessage

func (f fields) matches(names ...string) bool {
	if len(f) != len(names) {
		return false
	}
	for _, name := range names {
		if _, ok := f[name]; !ok {
			return false
		}
	}
	return true
}
func (f fields) str(key string, min, max int) (string, bool) {
	var s *string
	if json.Unmarshal(f[key], &s) != nil || s == nil || !length(*s, min, max) {
		return "", false
	}
	return *s, true
}
func (r *clientRequest) body(names ...string) (fields, error) {
	if err := checkMedia(r.c); err != nil {
		return nil, err
	}
	reader := http.MaxBytesReader(r.c.Writer, r.c.Request.Body, 1<<20)
	defer reader.Close()
	var f fields
	dec := json.NewDecoder(reader)
	if dec.Decode(&f) != nil || dec.Decode(new(any)) != io.EOF {
		return nil, invalid
	}
	if !f.matches(names...) {
		return f, invalid
	}
	return f, nil
}

var uuidFormat = regexp.MustCompile("(?i)^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$")

func (f fields) id(name string) (uuid.UUID, bool) {
	value, ok := f.str(name, 36, 36)
	if !ok || !uuidFormat.MatchString(value) {
		return uuid.Nil, false
	}
	id, err := uuid.Parse(value)
	return id, err == nil
}
func accountState(status string, expires *time.Time, now time.Time) error {
	if status == "disabled" {
		return problem{403, "ACCOUNT_DISABLED"}
	}
	if expires != nil && !now.Before(*expires) {
		return problem{403, "SERVICE_EXPIRED"}
	}
	return nil
}

var deviceDisabled = problem{403, "DEVICE_DISABLED"}
var revoked = problem{401, "SESSION_REVOKED"}
var limited = problem{429, "RATE_LIMITED"}

func (s *ClientService) protected(allowChange bool, h clientHandler) gin.HandlerFunc {
	return s.wrap(func(r *clientRequest) (any, error) {
		claims, err := s.verify(r.c.GetHeader("Authorization"), r.now)
		if err != nil {
			return nil, err
		}
		r.accessClaims = claims
		var status, device string
		var expires *time.Time
		var change, ended bool
		// Lock in user -> device -> session order, shared by login and refresh.
		err = r.tx.QueryRow(r, "SELECT status,expires_at,must_change_password FROM users WHERE id=$1 FOR UPDATE", r.User).Scan(&status, &expires, &change)
		if err != nil {
			return nil, err
		}
		if err = accountState(status, expires, r.now); err != nil {
			return nil, err
		}
		err = r.tx.QueryRow(r, "SELECT status FROM devices WHERE id=$1 AND user_id=$2 FOR UPDATE", r.Device, r.User).Scan(&device)
		if err != nil {
			return nil, err
		}
		if device != "active" {
			return nil, deviceDisabled
		}
		err = r.tx.QueryRow(r, "SELECT revoked_at IS NOT NULL FROM user_sessions WHERE id=$1 AND device_id=$2 AND user_id=$3 FOR UPDATE", r.Session, r.Device, r.User).Scan(&ended)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && ended {
			return nil, revoked
		}
		if err != nil {
			return nil, err
		}
		if change && !allowChange {
			return nil, problem{403, "PASSWORD_CHANGE_REQUIRED"}
		}
		return h(r)
	})
}
func (s *ClientService) clientLogout(r *clientRequest) (any, error) {
	claims, err := s.verify(r.c.GetHeader("Authorization"), r.now)
	if err != nil {
		return nil, err
	}
	if _, err = r.tx.Exec(r, "SELECT id FROM users WHERE id=$1 FOR UPDATE", claims.User); err != nil {
		return nil, err
	}
	if _, err = r.tx.Exec(r, "SELECT id FROM devices WHERE id=$1 FOR UPDATE", claims.Device); err != nil {
		return nil, err
	}
	return nil, db.RevokeClientSessions(r, r.tx, "session", claims.Session, nil, "logout", r.now)
}
