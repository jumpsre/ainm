package panels

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jumpsre/ainm/services/api/internal/auth"
	"github.com/jumpsre/ainm/services/api/internal/db"
	"github.com/jumpsre/ainm/services/api/internal/httpx"
	"github.com/jumpsre/ainm/services/api/internal/secret"
	"github.com/jumpsre/ainm/services/api/internal/xui"
)

var invalid = auth.Problem(400, "VALIDATION_FAILED")
var missing = auth.Problem(404, "NOT_FOUND")

func Register(router *gin.Engine, guard interface {
	Protected(string, bool, int, auth.Handler) gin.HandlerFunc
}, env *secret.Envelope) {
	s := service{env}
	g := router.Group("/admin/v1/panels")
	g.GET("", guard.Protected("panel:read", false, 200, list))
	g.POST("", guard.Protected("panel:write", true, 201, s.create))
	g.GET("/:id", guard.Protected("panel:read", false, 200, get))
	g.PATCH("/:id", guard.Protected("panel:write", false, 200, withPanel(false, s.update)))
	g.DELETE("/:id", guard.Protected("panel:write", true, 204, withPanel(true, remove)))
	g.POST("/:id/sync", guard.Protected("panel:write", false, 200, withPanel(false, func(r *auth.Request, p panel) (any, error) {
		if !p.Enabled {
			return nil, auth.Problem(409, "INVALID_STATE_TRANSITION")
		}
		return s.manualObservation(r, p, true), nil
	})))
}

func (s service) manualObservation(r *auth.Request, p panel, canRetry bool) auth.BetweenTransactions {
	return func() auth.Handler {
		o := s.observe(r, p)
		return func(r *auth.Request) (any, error) {
			out, err := s.finish(r, r.Tx, p, o, r.C.GetString(httpx.RequestIDHeader))
			var conflict overtaken
			if errors.As(err, &conflict) {
				if canRetry {
					// Give the second 20-second panel read and its commit the
					// same response window as the initial attempt.
					controller := http.NewResponseController(r.C.Writer)
					if err := controller.SetWriteDeadline(time.Now().Add(30 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
						return nil, err
					}
					p.SyncSeq = conflict.currentSeq
					return s.manualObservation(r, p, false), nil
				}
				return nil, auth.Problem(409, "VERSION_CONFLICT")
			}
			if err != nil {
				return nil, err
			}
			status := "success"
			if !out.OK {
				status = "failure"
			}
			return out, r.Audit("panel.sync", "panel", p.ID.String(), status, nil, nil)
		}
	}
}

const projection = `SELECT p.id,p.name,p.base_url,p.server_address,p.enabled,p.xui_version,p.last_sync_at,p.last_sync_ok,p.last_sync_error,p.last_sync_skipped,
 p.xui_version ~ '^v?3[.]4[.][0-9]+$' AS token_full_access,
 (SELECT count(*) FROM nodes WHERE panel_id=p.id) AS node_count,
 (SELECT count(*) FROM proxy_credentials c JOIN nodes n ON n.id=c.node_id WHERE n.panel_id=p.id AND c.source='xui' AND c.deleted_at IS NULL) AS credential_count,
 p.note,p.version,p.created_at FROM panels p`

func list(r *auth.Request) (any, error) {
	rows, e := r.Tx.Query(r, "SELECT row_to_json(v) FROM ("+projection+" ORDER BY p.id) v")
	if e != nil {
		return nil, e
	}
	items, e := pgx.CollectRows(rows, pgx.RowTo[json.RawMessage])
	return gin.H{"items": items}, e
}
func view(r *auth.Request, id uuid.UUID) (any, error) {
	var v json.RawMessage
	e := r.Tx.QueryRow(r, "SELECT row_to_json(v) FROM ("+projection+" WHERE p.id=$1) v", id).Scan(&v)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil, missing
	}
	return v, e
}
func get(r *auth.Request) (any, error) {
	id, e := uuid.Parse(r.C.Param("id"))
	if e != nil {
		return nil, missing
	}
	return view(r, id)
}

const panelColumns = "id,name,base_url,token_enc,server_address,note,enabled,version,sync_seq"

func scan(row pgx.Row) (panel, error) {
	var p panel
	e := row.Scan(&p.ID, &p.Name, &p.Base, &p.Token, &p.Address, &p.Note, &p.Enabled, &p.Version, &p.SyncSeq)
	return p, e
}
func withPanel(lock bool, h func(*auth.Request, panel) (any, error)) auth.Handler {
	return func(r *auth.Request) (any, error) {
		id, e := uuid.Parse(r.C.Param("id"))
		if e != nil {
			return nil, missing
		}
		q := "SELECT " + panelColumns + " FROM panels WHERE id=$1"
		if lock {
			q += " FOR UPDATE"
		}
		p, e := scan(r.Tx.QueryRow(r, q, id))
		if errors.Is(e, pgx.ErrNoRows) {
			return nil, missing
		}
		if e != nil {
			return nil, e
		}
		return h(r, p)
	}
}

type input struct {
	Token   string
	Verify  bool
	Version int64
}

func parse(r *auth.Request, p *panel, create bool) (input, error) {
	var in input
	fields, ok := httpx.Decode[map[string]json.RawMessage](r.C)
	if !ok {
		return in, invalid
	}
	for k, v := range *fields {
		if string(v) == "null" {
			return in, invalid
		}
		limit := 100
		var target *string
		switch k {
		case "token":
			target = &in.Token
			limit = 512
			in.Verify = true
		case "base_url":
			target = &p.Base
			limit = 512
			in.Verify = true
		case "name":
			target = &p.Name
		case "server_address":
			target = &p.Address
			limit = 253
		case "note":
			target = &p.Note
			limit = 1000
		case "enabled":
			if create || json.Unmarshal(v, &p.Enabled) != nil {
				return in, invalid
			}
			continue
		case "version":
			if create || json.Unmarshal(v, &in.Version) != nil {
				return in, invalid
			}
			continue
		default:
			return in, invalid
		}
		if json.Unmarshal(v, target) != nil || strings.ContainsRune(*target, 0) || utf8.RuneCountInString(*target) > limit || (k != "note" && *target == "") {
			return in, invalid
		}
	}
	if p.Name == "" || p.Base == "" || p.Address == "" || (create && in.Token == "") {
		return in, invalid
	}
	if _, ok := (*fields)["version"]; !create && !ok {
		return in, invalid
	}
	if _, e := xui.New(p.Base, "validate"); e != nil {
		return in, invalid
	}
	return in, nil
}
func verifyFailure(e error) error {
	code := panelError(e)
	status := 502
	if code == "PANEL_UNSUPPORTED" {
		status = 409
	}
	return auth.Problem(status, code)
}
func (s service) create(r *auth.Request) (any, error) {
	p := panel{ID: uuid.Must(uuid.NewV7()), Enabled: true}
	in, e := parse(r, &p, true)
	if e != nil {
		return nil, e
	}
	p.Token = s.env.Encrypt(p.ID, []byte(in.Token))
	return auth.BetweenTransactions(func() auth.Handler {
		o := s.observe(r, p)
		return func(r *auth.Request) (any, error) {
			if o.err != nil {
				return nil, verifyFailure(o.err)
			}
			return s.insert(r, p, o)
		}
	}), nil
}

func (s service) insert(r *auth.Request, p panel, o observation) (any, error) {
	_, e := r.Tx.Exec(r, `INSERT INTO panels(id,name,base_url,token_enc,server_address,note,xui_version) VALUES($1,$2,$3,$4,$5,$6,$7)`, p.ID, p.Name, p.Base, p.Token, p.Address, p.Note, o.snapshot.Version)
	if e != nil {
		return nil, e
	}
	if _, e = s.apply(r, r.Tx, p, o.snapshot, result{Started: o.started}, r.C.GetString(httpx.RequestIDHeader)); e != nil {
		return nil, e
	}
	return mutation(r, p.ID, "create")
}
func mutation(r *auth.Request, id uuid.UUID, action string) (any, error) {
	if e := r.Audit("panel."+action, "panel", id.String(), "success", nil, nil); e != nil {
		return nil, e
	}
	return view(r, id)
}

// Fold only ASCII DNS labels. IPv6 zone identifiers are case sensitive.
func originHost(u *url.URL) string {
	host := u.Hostname()
	if strings.Contains(host, "%") {
		return host
	}
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, host)
}

func originPort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

func (s service) update(r *auth.Request, p panel) (any, error) {
	oldAddress, oldBase := p.Address, p.Base
	in, e := parse(r, &p, false)
	if e != nil {
		return nil, e
	}
	if in.Token == "" && oldBase != p.Base {
		oldURL, err := url.Parse(oldBase)
		newURL, _ := url.Parse(p.Base) // validated by parse
		if err != nil || oldURL.Scheme != newURL.Scheme || originHost(oldURL) != originHost(newURL) || originPort(oldURL) != originPort(newURL) {
			return nil, auth.ProblemWithDetails(400, "VALIDATION_FAILED", map[string]string{"field": "token"})
		}
	}
	if in.Verify {
		if e = r.RequireReauth(); e != nil {
			return nil, e
		}
	}
	if in.Version != p.Version {
		return nil, auth.Problem(409, "VERSION_CONFLICT")
	}
	if in.Token != "" {
		p.Token = s.env.Encrypt(p.ID, []byte(in.Token))
	}
	if in.Verify {
		return auth.BetweenTransactions(func() auth.Handler {
			snap, err := s.read(r, p)
			return func(r *auth.Request) (any, error) {
				if e := r.RequireReauth(); e != nil {
					return nil, e
				}
				if err != nil {
					return nil, verifyFailure(err)
				}
				return updateRecord(r, p, oldAddress, &snap.Version)
			}
		}), nil
	}
	return updateRecord(r, p, oldAddress, nil)
}

func updateRecord(r *auth.Request, p panel, oldAddress string, version *string) (any, error) {
	tag, e := r.Tx.Exec(r, `UPDATE panels SET name=$2,base_url=$3,token_enc=$4,server_address=$5,note=$6,enabled=$7,
 xui_version=coalesce($8,xui_version),version=version+1 WHERE id=$1 AND version=$9`, p.ID, p.Name, p.Base, p.Token, p.Address, p.Note, p.Enabled, version, p.Version)
	if e != nil {
		return nil, e
	}
	if tag.RowsAffected() == 0 {
		return nil, auth.Problem(409, "VERSION_CONFLICT")
	}
	if oldAddress != p.Address {
		if e = changeAddress(r, p); e != nil {
			return nil, e
		}
	}
	return mutation(r, p.ID, "update")
}
func remove(r *auth.Request, p panel) (any, error) {
	// Serialize against new references to the inventory being removed.
	for _, q := range []string{
		"SELECT id FROM nodes WHERE panel_id=$1 ORDER BY id FOR UPDATE",
		"SELECT c.id FROM proxy_credentials c JOIN nodes n ON n.id=c.node_id WHERE n.panel_id=$1 ORDER BY c.id FOR UPDATE OF c",
	} {
		if _, err := r.Tx.Exec(r, q, p.ID); err != nil {
			return nil, err
		}
	}
	var blocked bool
	e := r.Tx.QueryRow(r, `SELECT EXISTS(SELECT FROM nodes n WHERE n.panel_id=$1 AND (
 EXISTS(SELECT FROM ip_resources WHERE node_id=n.id) OR EXISTS(SELECT FROM proxy_credentials WHERE node_id=n.id AND source='manual' AND deleted_at IS NULL)
 OR EXISTS(SELECT FROM ip_allocations WHERE node_id=n.id AND status IN ('active','revoking','pending'))))`, p.ID).Scan(&blocked)
	if e != nil {
		return nil, e
	}
	if blocked {
		return nil, auth.Problem(409, "RESOURCE_IN_USE")
	}
	// Keep historical allocation references, while erasing the stored upstream secrets.
	for _, q := range []string{
		`UPDATE proxy_credentials SET deleted_at=now(),secret_enc=''::bytea WHERE node_id IN (SELECT id FROM nodes WHERE panel_id=$1) AND source='xui'`,
		`DELETE FROM proxy_credentials c USING nodes n WHERE c.node_id=n.id AND n.panel_id=$1 AND NOT EXISTS(SELECT FROM ip_allocations WHERE credential_id=c.id)`,
		`DELETE FROM nodes n WHERE panel_id=$1 AND NOT EXISTS(SELECT FROM proxy_credentials WHERE node_id=n.id)`,
		`UPDATE nodes SET retired=true,panel_id=NULL,upstream_state='missing' WHERE panel_id=$1`,
		`DELETE FROM panels WHERE id=$1`,
	} {
		if _, e = r.Tx.Exec(r, q, p.ID); e != nil {
			return nil, e
		}
	}
	return nil, r.Audit("panel.delete", "panel", p.ID.String(), "success", nil, nil)
}
func changeAddress(r *auth.Request, p panel) error {
	_, e := r.Tx.Exec(r, "UPDATE nodes SET server_address=$2,version=version+1,updated_at=now() WHERE panel_id=$1", p.ID, p.Address)
	if e != nil {
		return e
	}
	rows, e := r.Tx.Query(r, `SELECT id FROM users WHERE id IN (SELECT a.user_id FROM ip_allocations a JOIN nodes n ON n.id=a.node_id WHERE n.panel_id=$1 AND a.status='active') ORDER BY id FOR UPDATE`, p.ID)
	if e != nil {
		return e
	}
	ids, e := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if e != nil {
		return e
	}
	for _, id := range ids {
		if e = db.BumpConfig(r, r.Tx, id, "panel.update"); e != nil {
			return e
		}
	}
	return nil
}
