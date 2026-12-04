// Package panels synchronizes read-only 3x-ui inventory.
package panels

import (
	"bytes"
	"context"
	"errors"
	"net"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jumpsre/ainm/services/api/internal/audit"
	"github.com/jumpsre/ainm/services/api/internal/auth"
	"github.com/jumpsre/ainm/services/api/internal/db"
	"github.com/jumpsre/ainm/services/api/internal/secret"
	"github.com/jumpsre/ainm/services/api/internal/xui"
)

type service struct{ env *secret.Envelope }
type panel struct {
	ID                        uuid.UUID
	Name, Base, Address, Note string
	Token                     []byte
	Enabled                   bool
	Version, SyncSeq          int64
}
type result struct {
	OK       bool                 `json:"ok"`
	Error    *string              `json:"error"`
	Started  time.Time            `json:"started_at"`
	Finished time.Time            `json:"finished_at"`
	Inbounds int                  `json:"inbounds"`
	Details  []xui.SkippedInbound `json:"skipped"`
	Skipped  int                  `json:"inbounds_skipped"`
	Added    int                  `json:"credentials_added"`
	Updated  int                  `json:"credentials_updated"`
	Missing  int64                `json:"credentials_missing"`
	Released int                  `json:"allocations_released"`
}

var errToken = errors.New("stored token unreadable")

func panelError(err error) string {
	var netErr net.Error
	switch {
	case errors.Is(err, xui.ErrAuth), errors.Is(err, xui.ErrForbidden):
		return "PANEL_REJECTED"
	case errors.Is(err, xui.ErrVersion):
		return "PANEL_UNSUPPORTED"
	case errors.Is(err, errToken):
		return "PANEL_TOKEN_UNREADABLE"
	case errors.Is(err, xui.ErrConnection), errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "PANEL_UNREACHABLE"
	default:
		return "PANEL_BAD_RESPONSE"
	}
}
func (s service) read(ctx context.Context, p panel) (xui.Snapshot, error) {
	token, e := s.env.Decrypt(p.ID, p.Token)
	if e != nil {
		return xui.Snapshot{}, errToken
	}
	defer clear(token)
	client, e := xui.New(p.Base, string(token))
	if e != nil {
		return xui.Snapshot{}, e
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return client.Snapshot(ctx)
}

type observation struct {
	started  time.Time
	snapshot xui.Snapshot
	err      error
}

func (s service) observe(ctx context.Context, p panel) observation {
	started := time.Now().UTC()
	snap, err := s.read(ctx, p)
	return observation{started, snap, err}
}

type overtaken struct{ currentSeq int64 }

func (overtaken) Error() string { return "observation overtaken by another sync" }

func (s service) finish(ctx context.Context, tx pgx.Tx, p panel, o observation, requestID string) (result, error) {
	r := result{Started: o.started, Details: []xui.SkippedInbound{}}
	// Discard observations overtaken by configuration changes or another sync.
	var version, seq int64
	e := tx.QueryRow(ctx, "SELECT version,sync_seq FROM panels WHERE id=$1 FOR UPDATE", p.ID).Scan(&version, &seq)
	if errors.Is(e, pgx.ErrNoRows) {
		return r, missing
	}
	if e != nil {
		return r, e
	}
	if version != p.Version {
		return r, auth.Problem(409, "VERSION_CONFLICT")
	}
	if seq != p.SyncSeq {
		return r, overtaken{currentSeq: seq}
	}
	if o.err != nil {
		code := panelError(o.err)
		r.Error = &code
		r.Finished = time.Now().UTC()
		_, e = tx.Exec(ctx, "UPDATE panels SET sync_seq=sync_seq+1,last_attempt_at=$2,last_sync_ok=false,last_sync_error=$3 WHERE id=$1", p.ID, r.Finished, code)
		return r, e
	}
	return s.apply(ctx, tx, p, o.snapshot, r, requestID)
}
func (s service) apply(ctx context.Context, tx pgx.Tx, p panel, snapshot xui.Snapshot, r result, requestID string) (result, error) {
	// Allocation and expiry handlers lock IPs before credentials or users.
	// Take the same locks for the reclamations pending at snapshot application.
	protected := []int64{}
	for _, skip := range snapshot.Skipped {
		if skip.Reason == xui.Inconsistent || skip.Reason == xui.Malformed {
			protected = append(protected, int64(skip.InboundID))
		}
	}
	rows, e := tx.Query(ctx, `SELECT a.id FROM ip_allocations a JOIN ip_resources i ON i.id=a.ip_id
 JOIN nodes n ON n.id=a.node_id JOIN proxy_credentials c ON c.id=a.credential_id
 WHERE n.panel_id=$1 AND NOT(n.inbound_id=ANY($2::bigint[])) AND c.source='xui' AND a.status='revoking' ORDER BY i.id FOR UPDATE OF i`, p.ID, protected)
	if e != nil {
		return r, e
	}
	pending, e := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if e != nil {
		return r, e
	}
	nodes, credentials := []uuid.UUID{}, []uuid.UUID{}
	changedNodes, changedCreds := []uuid.UUID{}, []uuid.UUID{}
	for _, n := range snapshot.Nodes {
		id, changed, e := saveNode(ctx, tx, p, n)
		if e != nil {
			return r, e
		}
		nodes = append(nodes, id)
		if changed {
			changedNodes = append(changedNodes, id)
		}
		for _, c := range n.Clients {
			cid, added, updated, e := s.saveClient(ctx, tx, id, c, r.Started)
			if e != nil {
				return r, e
			}
			credentials = append(credentials, cid)
			if added {
				r.Added++
			}
			if updated {
				r.Updated++
				changedCreds = append(changedCreds, cid)
			}
		}
	}
	rows, e = tx.Query(ctx, `UPDATE nodes SET upstream_state='missing',version=version+1,updated_at=now()
 WHERE panel_id=$1 AND NOT(inbound_id=ANY($3::bigint[])) AND NOT(id=ANY($2::uuid[])) AND upstream_state<>'missing' RETURNING id`, p.ID, nodes, protected)
	if e != nil {
		return r, e
	}
	absent, e := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if e != nil {
		return r, e
	}
	changedNodes = append(changedNodes, absent...)
	rows, e = tx.Query(ctx, `UPDATE proxy_credentials SET upstream_state='missing',version=version+1,updated_at=now()
 WHERE source='xui' AND node_id IN (SELECT id FROM nodes WHERE panel_id=$1 AND NOT(inbound_id=ANY($3::bigint[]))) AND NOT(id=ANY($2::uuid[]))
 AND upstream_state<>'missing' RETURNING id`, p.ID, credentials, protected)
	if e != nil {
		return r, e
	}
	absent, e = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if e != nil {
		return r, e
	}
	r.Missing = int64(len(absent))
	changedCreds = append(changedCreds, absent...)
	rows, e = tx.Query(ctx, `SELECT id FROM users WHERE id IN (SELECT user_id FROM ip_allocations WHERE status='active' AND
 (node_id=ANY($1::uuid[]) OR credential_id=ANY($2::uuid[]))) ORDER BY id FOR UPDATE`, changedNodes, changedCreds)
	if e != nil {
		return r, e
	}
	users, e := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if e != nil {
		return r, e
	}
	for _, user := range users {
		if e = db.BumpConfig(ctx, tx, user, "panel.sync"); e != nil {
			return r, e
		}
	}
	r.Released, e = releaseConfirmed(ctx, tx, pending, requestID)
	if e != nil {
		return r, e
	}
	r.OK = true
	r.Inbounds = len(nodes)
	r.Details = snapshot.Skipped
	r.Skipped = len(r.Details)
	r.Finished = time.Now().UTC()
	for _, q := range []string{
		"UPDATE nodes SET upstream_checked_at=$2 WHERE panel_id=$1 AND NOT(inbound_id=ANY($3::bigint[]))",
		"UPDATE proxy_credentials c SET last_synced_at=$2 FROM nodes n WHERE c.node_id=n.id AND c.source='xui' AND n.panel_id=$1 AND NOT(n.inbound_id=ANY($3::bigint[]))",
	} {
		if _, e = tx.Exec(ctx, q, p.ID, r.Finished, protected); e != nil {
			return r, e
		}
	}
	_, e = tx.Exec(ctx, `UPDATE panels SET sync_seq=sync_seq+1,last_sync_at=$2,last_attempt_at=$2,last_sync_ok=true,last_sync_error=NULL,xui_version=$3,last_sync_skipped=$4 WHERE id=$1`, p.ID, r.Finished, snapshot.Version, r.Details)
	return r, e
}

// Recheck all revoking allocations, including ones reclaimed since the last
// successful snapshot. Expiry and quota can mask the client's enable flag
// in upstream_state, and a disabled traffic counter alone is insufficient.
func releaseConfirmed(ctx context.Context, tx pgx.Tx, pending []uuid.UUID, requestID string) (int, error) {
	if len(pending) == 0 {
		return 0, nil
	}
	rows, err := tx.Query(ctx, `UPDATE ip_allocations a SET status='revoked',upstream_disabled_seen_at=clock_timestamp(),
 version=a.version+1,updated_at=now() FROM proxy_credentials c
 WHERE a.id=ANY($1::uuid[]) AND (c.upstream_enabled IS FALSE OR c.upstream_state='missing')
 AND a.credential_id=c.id AND a.status='revoking' RETURNING a.id,a.ip_id`, pending)
	if err != nil {
		return 0, err
	}
	type released struct{ ID, IP uuid.UUID }
	allocations, err := pgx.CollectRows(rows, pgx.RowToStructByPos[released])
	if err != nil {
		return 0, err
	}

	for _, a := range allocations {
		if err = db.ReleaseIP(ctx, tx, a.IP); err != nil {
			return 0, err
		}
		id := a.ID.String()
		err = audit.Write(ctx, tx, audit.Event{
			ActorType: "system", ActorName: "sync", Action: "allocation.sync-release",
			ResourceType: "allocation", ResourceID: &id,
			Before: &audit.Changes{Status: "revoking"}, After: &audit.Changes{Status: "revoked"},
			RequestID: requestID, Result: "success",
		})
		if err != nil {
			return 0, err
		}
	}
	return len(allocations), nil
}

func saveNode(ctx context.Context, tx pgx.Tx, p panel, n xui.Node) (uuid.UUID, bool, error) {
	var id uuid.UUID
	e := tx.QueryRow(ctx, `INSERT INTO nodes(id,panel_id,inbound_id,kind,assurance,name,protocol,server_address,server_port,transport,upstream_state)
 VALUES($1,$2,$3,'xui','managed',$4,$5,$6,$7,$8,$9) ON CONFLICT(panel_id,inbound_id) DO UPDATE SET
 name=excluded.name,protocol=excluded.protocol,server_address=excluded.server_address,server_port=excluded.server_port,
 transport=excluded.transport,upstream_state=excluded.upstream_state,updated_at=now(),version=nodes.version+1
 WHERE (nodes.name,nodes.protocol,nodes.server_address,nodes.server_port,nodes.transport,nodes.upstream_state)
 IS DISTINCT FROM (excluded.name,excluded.protocol,excluded.server_address,excluded.server_port,excluded.transport,excluded.upstream_state)
 RETURNING id`, uuid.Must(uuid.NewV7()), p.ID, n.InboundID, n.Name, n.Protocol, p.Address, n.Port, n.Transport, n.State).Scan(&id)
	if !errors.Is(e, pgx.ErrNoRows) {
		return id, true, e
	}
	e = tx.QueryRow(ctx, "SELECT id FROM nodes WHERE panel_id=$1 AND inbound_id=$2", p.ID, n.InboundID).Scan(&id)
	return id, false, e
}
func (s service) saveClient(ctx context.Context, tx pgx.Tx, node uuid.UUID, c xui.Client, checked time.Time) (uuid.UUID, bool, bool, error) {
	var id uuid.UUID
	var encrypted []byte
	var differs bool
	e := tx.QueryRow(ctx, `SELECT id,secret_enc,(upstream_state,upstream_expires_at,upstream_quota_bytes,upstream_enabled,note)
 IS DISTINCT FROM ($3::text,$4::timestamptz,$5::bigint,$6::boolean,$7::text) FROM proxy_credentials WHERE node_id=$1 AND upstream_email=$2 FOR UPDATE`,
		node, c.Email, c.State, c.Expires, c.Quota, c.Enabled, c.Note).Scan(&id, &encrypted, &differs)
	if errors.Is(e, pgx.ErrNoRows) {
		id = uuid.Must(uuid.NewV7())
		_, e = tx.Exec(ctx, `INSERT INTO proxy_credentials(id,node_id,label,upstream_email,secret_enc,source,upstream_state,upstream_expires_at,upstream_quota_bytes,upstream_enabled,last_synced_at,note)
  VALUES($1,$2,$3,$3,$4,'xui',$5,$6,$7,$8,$9,$10)`, id, node, c.Email, s.env.Encrypt(id, []byte(c.Secret)), c.State, c.Expires, c.Quota, c.Enabled, checked, c.Note)
		return id, true, false, e
	}
	if e != nil {
		return id, false, false, e
	}
	old, e := s.env.Decrypt(id, encrypted)
	if e != nil {
		return id, false, false, e
	}
	same := bytes.Equal(old, []byte(c.Secret))
	clear(old)
	if same && !differs {
		return id, false, false, nil
	}
	if !same {
		encrypted = s.env.Encrypt(id, []byte(c.Secret))
	}
	_, e = tx.Exec(ctx, `UPDATE proxy_credentials SET secret_enc=$2,upstream_state=$3,upstream_expires_at=$4,upstream_quota_bytes=$5,upstream_enabled=$6,note=$7,
 version=version+1,updated_at=now() WHERE id=$1`, id, encrypted, c.State, c.Expires, c.Quota, c.Enabled, c.Note)
	return id, false, true, e
}
