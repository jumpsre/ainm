package inventory

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jumpsre/ainm/services/api/internal/auth"
	"github.com/jumpsre/ainm/services/api/internal/secret"
)

type reportRow struct {
	Index int    `json:"index"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	ID    string `json:"id,omitempty"`
}

func (k resource) batch(env *secret.Envelope) auth.Handler {
	return func(r *request) (any, error) {
		dry, e := boolean(r.C.DefaultQuery("dry_run", "false"))
		if e != nil {
			return nil, e
		}
		field, maxRows := "items", 1000
		if k == nodes {
			field, maxRows = "links", 500
		}
		// A maximum-size import (including escaped Unicode) can exceed the ordinary single-record limit.
		dec := json.NewDecoder(http.MaxBytesReader(r.C.Writer, r.C.Request.Body, 32<<20))
		var raw object
		var rows []json.RawMessage
		if dec.Decode(&raw) != nil || dec.Decode(new(any)) != io.EOF || len(raw) != 1 || json.Unmarshal(raw[field], &rows) != nil || len(rows) < 1 || len(rows) > maxRows {
			return nil, invalid
		}
		results := make([]reportRow, len(rows))
		accepted := 0
		seen := map[netip.Addr]bool{}
		for i, b := range rows {
			result := reportRow{Index: i}
			if k == ips {
				result.ID, e = importIP(r, b, dry, seen)
			} else {
				result.ID, e = importLink(r, b, dry, env)
			}
			switch {
			case e == nil:
				result.OK = true
				accepted++
			case errors.Is(e, invalid):
				result.Error = "Invalid IP input"
				if k == nodes {
					result.Error = "Invalid node link"
				}
				// Wrapped validation errors name schema fields, never submitted values.
				if reason, _, ok := strings.Cut(e.Error(), ": "); ok {
					result.Error = reason
				}
			case errors.Is(e, duplicate):
				result.Error = "IP address already exists"
			default:
				return nil, e
			}
			results[i] = result
		}
		return gin.H{"dry_run": dry, "total": len(rows), "accepted": accepted, "rejected": len(rows) - accepted, "rows": results}, nil
	}
}
func importIP(r *request, b json.RawMessage, dry bool, seen map[netip.Addr]bool) (string, error) {
	var raw object
	if json.Unmarshal(b, &raw) != nil {
		return "", invalid
	}
	f, e := ips.parse(raw, true)
	if e != nil {
		return "", e
	}
	if dry {
		var duplicateAddress, validNode bool
		e = r.Tx.QueryRow(r, `SELECT EXISTS(SELECT FROM ip_resources WHERE address=$1), $2::uuid IS NULL OR EXISTS(SELECT FROM nodes WHERE id=$2 AND NOT retired)`, f["address"], f["node_id"]).Scan(&duplicateAddress, &validNode)
		if e != nil {
			return "", e
		}
		if !validNode {
			return "", invalid
		}
		address := f["address"].(netip.Addr)
		if seen[address] || duplicateAddress {
			return "", duplicate
		}
		seen[address] = true
		return "", nil
	}
	return saveRow(r, func(row *request, id uuid.UUID) error { return ips.add(row, nil, id, f) })
}
func importLink(r *request, b json.RawMessage, dry bool, env *secret.Envelope) (string, error) {
	var link string
	if json.Unmarshal(b, &link) != nil {
		return "", invalid
	}
	n, e := parseLink(link)
	if e != nil || dry {
		return "", e
	}
	return saveRow(r, func(row *request, id uuid.UUID) error {
		if err := nodes.add(row, env, id, fields{"name": n.name, "protocol": n.protocol, "server_address": n.host, "server_port": n.port, "transport": n.transport}); err != nil {
			return err
		}
		return credentials.add(row, env, uuid.Must(uuid.NewV7()), fields{"node_id": id, "label": n.name, "secret": n.secret})
	})
}

// A savepoint keeps a rejected row from aborting successful rows in the request.
func saveRow(r *request, fn func(*request, uuid.UUID) error) (string, error) {
	id := uuid.Must(uuid.NewV7())
	err := pgx.BeginFunc(r, r.Tx, func(tx pgx.Tx) error {
		row := *r
		row.Tx = tx
		return fn(&row, id)
	})
	if err != nil {
		return "", err
	}
	return id.String(), nil
}
