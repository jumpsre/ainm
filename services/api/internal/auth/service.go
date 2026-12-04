// Package auth authenticates admin requests and runs protected operations in
// the same transaction as their authorization checks.
package auth

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jumpsre/ainm/services/api/internal/audit"
	"github.com/jumpsre/ainm/services/api/internal/config"
	"github.com/jumpsre/ainm/services/api/internal/db"
	"github.com/jumpsre/ainm/services/api/internal/httpx"
	"github.com/jumpsre/ainm/services/api/internal/secret"
)

const preCookie = "anm_admin_preauth"
const sessionCookie = "anm_admin_session"

type Service struct {
	pool            *pgxpool.Pool
	secrets         *secret.Envelope
	secure          bool
	dummyHash       string
	limits          limiter
	now             func() time.Time
	loginSlots      chan struct{}
	passwordWorkers chan struct{}
}

// SetClock injects the request clock for deterministic integration tests.
func (s *Service) SetClock(clock func() time.Time) { s.now = clock }

type Admin struct {
	ID          uuid.UUID  `json:"id"`
	Username    string     `json:"username"`
	DisplayName string     `json:"display_name"`
	Status      string     `json:"status"`
	Roles       []string   `json:"roles"`
	Enabled     bool       `json:"totp_enabled"`
	Created     time.Time  `json:"created_at"`
	LastLogin   *time.Time `json:"last_login_at"`
}

const adminColumns = `a.id,a.username,a.display_name,a.status,ARRAY(SELECT r.name FROM admin_roles ar JOIN roles r ON r.id=ar.role_id WHERE ar.admin_id=a.id ORDER BY r.name),a.totp_enabled_at IS NOT NULL,a.created_at,a.last_login_at`

func adminRecord(row pgx.Row) (Admin, error) {
	var a Admin
	err := row.Scan(&a.ID, &a.Username, &a.DisplayName, &a.Status, &a.Roles, &a.Enabled, &a.Created, &a.LastLogin)
	return a, err
}

type Request struct {
	Now time.Time
	context.Context
	C               *gin.Context
	Tx              pgx.Tx
	Admin           Admin
	SessionID       uuid.UUID
	Permissions     []string
	expires         time.Time
	csrf            string
	recent          bool
	cookies         []*http.Cookie
	loginName       string
	failureDeadline time.Time
	signedIn        bool
}

// CSVRows holds a bounded result set, encoded only after the transaction commits.
type CSVRows [][]string

func (r *Request) RequireReauth() error {
	if !r.recent {
		return Problem(403, "REAUTH_REQUIRED")
	}
	return nil
}

// BetweenTransactions performs external I/O after authorization commits. The returned
// handler runs in a fresh transaction with the same authorization checks.
type BetweenTransactions func() Handler

type Handler func(*Request) (any, error)
type problem struct {
	status int
	code   string
}

func (p problem) Error() string { return p.code }

// Problem creates a contract error for a protected handler.
func Problem(status int, code string) error { return problem{status, code} }

type detailedProblem struct {
	problem
	details map[string]string
}

func (p detailedProblem) Unwrap() error { return p.problem }
func ProblemWithDetails(status int, code string, details map[string]string) error {
	return detailedProblem{problem{status, code}, details}
}

var invalid = problem{400, "VALIDATION_FAILED"}
var unauthorized = problem{401, "UNAUTHENTICATED"}
var notFound = problem{404, "NOT_FOUND"}
var credentials = problem{401, "INVALID_CREDENTIALS"}
var badCode = problem{401, "TOTP_INVALID"}

func Register(router *gin.Engine, pool *pgxpool.Pool, cfg config.Service) *Service {
	s := &Service{pool: pool, secrets: cfg.Secrets, secure: cfg.CookieSecure, dummyHash: HashPassword(rand.Text()), now: time.Now, loginSlots: make(chan struct{}, 18), passwordWorkers: make(chan struct{}, 2)}
	g := router.Group("/admin/v1")
	g.POST("/auth/login", s.wrap("public", "", false, 200, s.login))
	for _, route := range []struct {
		path, stage string
		fn          Handler
	}{
		{"password/initial", "password_change", s.initial}, {"totp/setup", "totp_setup", s.setup},
		{"totp/confirm", "totp_setup", s.confirm}, {"totp", "totp", s.verify}, {"recovery", "totp", s.recovery},
	} {
		g.POST("/auth/"+route.path, s.wrap(route.stage, "", false, 200, route.fn))
	}
	for _, route := range []struct {
		method, path string
		status       int
		fn           Handler
	}{
		{"GET", "me", 200, s.me}, {"POST", "logout", 204, s.logout}, {"POST", "password", 204, s.password},
		{"POST", "reauth", 204, s.reauth}, {"GET", "sessions", 200, s.sessions}, {"DELETE", "sessions/:id", 204, s.revoke},
	} {
		g.Handle(route.method, "/auth/"+route.path, s.Protected("authenticated", false, route.status, route.fn))
	}
	g.GET("/roles", s.Protected("admin:manage", false, 200, s.roles))
	g.GET("/admins", s.Protected("admin:manage", false, 200, s.admins))
	g.POST("/admins", s.Protected("admin:manage", true, 201, s.create))
	g.PUT("/admins/:id/roles", s.Protected("admin:manage", true, 200, s.setRoles))
	g.POST("/admins/:id/disable", s.Protected("admin:manage", true, 200, s.disable))
	g.POST("/admins/:id/enable", s.Protected("admin:manage", true, 200, s.enable))
	g.POST("/admins/:id/reset-credentials", s.Protected("admin:manage", true, 200, s.reset))
	return s
}

// Protected checks a live session, CSRF, permissions and optional reauth
// before invoking the handler. Its response is published only after commit.
func (s *Service) Protected(permission string, reauth bool, status int, h Handler) gin.HandlerFunc {
	return s.wrap("authenticated", permission, reauth, status, h)
}
func (s *Service) wrap(stage, permission string, fresh bool, status int, h Handler) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "no-store")
		r := &Request{Context: c.Request.Context(), C: c, Now: s.now().UTC()}
		var body any
		var err error
		if stage == "public" {
			if err = checkMedia(c); err == nil {
				body, err = h(r)
			}
		} else {
			// If a second authorized manager is already modifying another
			// account, release our actor lock before waiting for the global lock.
			var contention = errors.New("concurrent administrator management")
			var denied error
			handler := h
			run := func(tx pgx.Tx) error {
				r.Tx = tx
				if err := db.SetEventTime(r, tx, r.Now); err != nil {
					return err
				}
				if err := s.authenticate(r, stage); err != nil {
					return err
				}
				if stage == "authenticated" {
					if c.Request.Method != "GET" && c.Request.Method != "HEAD" && subtle.ConstantTimeCompare([]byte(c.GetHeader("X-CSRF-Token")), []byte(r.csrf)) != 1 {
						return problem{403, "CSRF_FAILED"}
					}
					if permission != "authenticated" && !slices.Contains(r.Permissions, permission) {
						denied = problem{403, "PERMISSION_DENIED"}
						if c.Request.Method == "GET" || c.Request.Method == "HEAD" {
							return denied
						}
						resource, _, _ := strings.Cut(permission, ":")
						action := c.Request.Method + " " + c.FullPath()
						if resource == "user" || resource == "device" {
							op := "update"
							if c.Request.Method == "POST" {
								op = "create"
								if c.Param("id") != "" {
									path := c.FullPath()
									op = path[strings.LastIndex(path, "/")+1:]
								}
							}
							action = resource + "." + op
						}
						return r.Audit(action, resource, c.Param("id"), "failure", nil, nil)
					}
					if fresh && !r.recent {
						return problem{403, "REAUTH_REQUIRED"}
					}
				}
				if fresh && permission == "admin:manage" {
					var locked bool
					if err := tx.QueryRow(r, "SELECT pg_try_advisory_xact_lock(1768043092)").Scan(&locked); err != nil {
						return err
					}
					if !locked {
						return contention
					}
				}
				if err := checkMedia(c); err != nil {
					return err
				}
				var err error
				body, err = handler(r)
				return err
			}
			err = db.Transaction(r, s.pool, run)
			if err == contention {
				err = db.Transaction(r, s.pool, func(tx pgx.Tx) error {
					if _, err := tx.Exec(r, "SELECT pg_advisory_xact_lock(1768043092)"); err != nil {
						return err
					}
					return run(tx)
				})
			}
			for err == nil && denied == nil {
				work, ok := body.(BetweenTransactions)
				if !ok {
					break
				}
				r.Tx = nil
				handler = work()
				err = db.Transaction(r, s.pool, run)
			}
			if err == nil {
				err = denied
			}
		}
		if err != nil {
			var p problem
			if errors.As(err, &p) && !r.failureDeadline.IsZero() {
				if logErr := s.failed(r, p.code); logErr != nil {
					err = logErr
				}
			}
			if !c.Writer.Written() {
				if !errors.As(err, &p) {
					p = problem{500, "INTERNAL"}
				}
				var detailed detailedProblem
				errors.As(err, &detailed)
				httpx.ErrorWithDetails(c, p.status, p.code, strings.ReplaceAll(strings.ToLower(p.code), "_", " "), detailed.details)
			}
			return
		}
		if r.signedIn {
			s.limits.success(r.loginName)
		}
		for _, cookie := range r.cookies {
			http.SetCookie(c.Writer, cookie)
		}
		if records, ok := body.(CSVRows); ok {
			c.Header("Content-Disposition", `attachment; filename="audit.csv"`)
			c.Header("Content-Type", "text/csv; charset=utf-8")
			c.Status(status)
			if err := csv.NewWriter(c.Writer).WriteAll(records); err != nil {
				c.Abort()
			}
		} else if status == 204 {
			c.Status(status)
		} else {
			c.JSON(status, body)
		}
	}
}

// For chunked requests the length is unknown; distinguish an empty stream
// from a body before requiring a media type. Preserve any byte read.
func checkMedia(c *gin.Context) error {
	req := c.Request
	if req.ContentLength < 0 {
		reader := bufio.NewReader(req.Body)
		_, err := reader.Peek(1)
		if errors.Is(err, io.EOF) {
			req.ContentLength = 0
		} else if err != nil {
			return invalid
		}
		req.Body = struct {
			io.Reader
			io.Closer
		}{reader, req.Body}
	}
	if req.ContentLength == 0 {
		return nil
	}
	media, _, err := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		return invalid
	}
	return nil
}

func digest(value string) []byte  { d := sha256.Sum256([]byte(value)); return d[:] }
func csrfToken(raw string) string { return base64.RawURLEncoding.EncodeToString(digest("csrf/" + raw)) }
func (s *Service) cookie(r *Request, name, value string, age int) {
	r.cookies = append(r.cookies, &http.Cookie{Name: name, Value: value, Path: "/admin/v1", Secure: s.secure, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: age})
}
func (s *Service) authenticate(r *Request, stage string) error {
	name := preCookie
	if stage == "authenticated" {
		name = sessionCookie
	}
	raw, err := r.C.Cookie(name)
	if err != nil || len(raw) > 128 {
		return unauthorized
	}
	hash := digest(raw)
	// All credential transitions lock the admin before touching its sessions.
	var adminID uuid.UUID
	err = r.Tx.QueryRow(r, `SELECT id FROM admins WHERE id=(SELECT admin_id FROM admin_sessions WHERE session_hash=$1 AND revoked_at IS NULL AND stage=$2) FOR UPDATE`, hash, stage).Scan(&adminID)
	if errors.Is(err, pgx.ErrNoRows) {
		return unauthorized
	}
	if err != nil {
		return err
	}
	// Read roles in a new statement after a concurrent role change releases the lock.
	a, err := getAdmin(r, adminID)
	if err != nil {
		return err
	}
	if a.Status != "active" {
		return unauthorized
	}
	r.Admin = a
	r.loginName = a.Username
	var csrfHash []byte
	err = r.Tx.QueryRow(r, `UPDATE admin_sessions SET last_seen_at=clock_timestamp() WHERE session_hash=$1 AND stage=$2 AND revoked_at IS NULL AND expires_at>clock_timestamp() AND last_seen_at>clock_timestamp()-interval '30 minutes' RETURNING id,expires_at,csrf_hash,coalesce(reauthenticated_at>clock_timestamp()-interval '5 minutes',false)`, hash, stage).Scan(&r.SessionID, &r.expires, &csrfHash, &r.recent)
	if errors.Is(err, pgx.ErrNoRows) {
		return unauthorized
	}
	if err != nil {
		return err
	}
	if stage == "authenticated" {
		r.csrf = csrfToken(raw)
		if subtle.ConstantTimeCompare(digest(r.csrf), csrfHash) != 1 {
			return unauthorized
		}
		return r.loadPermissions()
	}
	return nil
}
func (r *Request) loadPermissions() error {
	return r.Tx.QueryRow(r, `SELECT ARRAY(SELECT DISTINCT unnest(role_permissions) AS permission FROM roles WHERE name=ANY($1) ORDER BY permission)`, r.Admin.Roles).Scan(&r.Permissions)
}
func (r *Request) event(action, resource string, id uuid.UUID) error {
	return r.Audit(action, resource, id.String(), "success", nil, nil)
}
func (r *Request) Audit(action, resource, target, result string, before, after *audit.Changes) error {
	var targetID *string
	if id, err := uuid.Parse(target); err == nil {
		normalized := id.String()
		targetID = &normalized
	}
	ip, err := netip.ParseAddr(r.C.ClientIP())
	if err != nil {
		return err
	}
	return audit.Write(r, r.Tx, audit.Event{ActorType: "admin", ActorID: &r.Admin.ID, ActorName: r.Admin.Username, Action: action, ResourceType: resource, ResourceID: targetID, Before: before, After: after, SourceIP: &ip, RequestID: r.C.GetString(httpx.RequestIDHeader), Result: result})
}
func read[T any](r *Request) (*T, error) {
	// All auth request schemas are objects with non-null properties. Go's
	// default struct decoder also accepts case-insensitive aliases and nulls.
	fields, ok := httpx.Decode[map[string]json.RawMessage](r.C)
	if !ok {
		return nil, invalid
	}
	var result T
	value := reflect.ValueOf(&result).Elem()
	for i := 0; i < value.NumField(); i++ {
		name := value.Type().Field(i).Tag.Get("json")
		raw, exists := (*fields)[name]
		if !exists {
			continue
		}
		if bytes.Equal(raw, []byte("null")) || json.Unmarshal(raw, value.Field(i).Addr().Interface()) != nil {
			return nil, invalid
		}
		delete(*fields, name)
	}
	if len(*fields) != 0 {
		return nil, invalid
	}
	return &result, nil
}
func targetID(r *Request) (uuid.UUID, error) {
	id, err := uuid.Parse(r.C.Param("id"))
	if err != nil {
		return uuid.Nil, notFound
	}
	return id, nil
}
