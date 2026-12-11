package reporting

import (
	"encoding/base64"

	"encoding/json"
	"fmt"

	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jumpsre/ainm/services/api/internal/audit"
	"github.com/jumpsre/ainm/services/api/internal/auth"
)

const auditColumns = "id,occurred_at,actor_type,actor_id,actor_name,action,resource_type,resource_id,result,before,after,coalesce(host(source_ip),'') AS source_ip,request_id"

var invalid = auth.Problem(400, "VALIDATION_FAILED")

type filters struct {
	clauses []string
	args    []any
}

func (f *filters) add(column, op string, v any) {
	f.args = append(f.args, v)
	f.clauses = append(f.clauses, fmt.Sprintf("%s %s $%d", column, op, len(f.args)))
}
func (f filters) where() string {
	if len(f.clauses) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(f.clauses, " AND ")
}

func parseFilters(r *auth.Request, keys []string) (filters, error) {
	var f filters
	q := r.C.Request.URL.Query()
	for _, key := range keys {
		if !q.Has(key) {
			continue
		}
		raw := q.Get(key)
		var value any = raw
		column, op := key, "="
		switch key {
		case "object_or_request_id":
			// Parse alone ignores the delimiters around a 38-byte UUID.
			if len(raw) == 38 && (raw[0] != '{' || raw[37] != '}') {
				return f, invalid
			}
			id, err := uuid.Parse(raw)
			if err != nil {
				return f, invalid
			}
			f.args = append(f.args, id.String())
			f.clauses = append(f.clauses, fmt.Sprintf("(resource_id = $%[1]d OR request_id = $%[1]d)", len(f.args)))
			continue
		case "actor_id", "resource_id":
			id, err := uuid.Parse(raw)
			if err != nil {
				return f, invalid
			}
			value = id.String()
		case "from", "to":
			ts, err := time.Parse(time.RFC3339Nano, raw)
			if err != nil {
				return f, invalid
			}
			value = ts
			column = "occurred_at"
			op = ">="
			if key == "to" {
				op = "<="
			}
		case "subject_type":
			if raw != "admin" && raw != "user" {
				return f, invalid
			}
		case "result":
			if raw != "success" && raw != "failure" {
				return f, invalid
			}
		default:
			if !utf8.ValidString(raw) || utf8.RuneCountInString(raw) > 64 || strings.ContainsRune(raw, 0) {
				return f, invalid
			}
		}
		f.add(column, op, value)
	}
	return f, nil
}

type position struct {
	Time time.Time
	ID   uuid.UUID
}

func page(login bool) auth.Handler {
	return func(r *auth.Request) (any, error) {
		keys := []string{"actor_id", "action", "resource_type", "resource_id", "object_or_request_id", "result", "from", "to"}
		source := auditColumns + " FROM audit_logs"
		if login {
			keys = []string{"subject_type", "result"}
			source = loginColumns + " FROM login_logs"
		}
		f, err := parseFilters(r, keys)
		if err != nil {
			return nil, err
		}
		q := r.C.Request.URL.Query()
		size := 20
		if q.Has("page_size") {
			size, err = strconv.Atoi(q.Get("page_size"))
			if err != nil || size < 1 || size > 100 {
				return nil, invalid
			}
		}
		if q.Has("cursor") {
			raw := q.Get("cursor")
			if len(raw) > 512 {
				return nil, invalid
			}
			data, err := base64.RawURLEncoding.DecodeString(raw)
			var p position
			if err != nil || json.Unmarshal(data, &p) != nil || p.ID == uuid.Nil || p.Time.IsZero() {
				return nil, invalid
			}
			n := len(f.args)
			f.args = append(f.args, p.Time, p.ID)
			f.clauses = append(f.clauses, fmt.Sprintf("(occurred_at,id)<($%d,$%d)", n+1, n+2))
		}
		rows, err := r.Tx.Query(r, "SELECT id,occurred_at,row_to_json(l) FROM (SELECT "+source+f.where()+") l ORDER BY occurred_at DESC,id DESC LIMIT "+strconv.Itoa(size+1), f.args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		items := make([]json.RawMessage, 0, size)
		var last position
		var next *string
		for rows.Next() {
			if len(items) == size {
				token, err := json.Marshal(last)
				if err != nil {
					return nil, err
				}
				s := base64.RawURLEncoding.EncodeToString(token)
				next = &s
				break
			}
			var item json.RawMessage
			if err := rows.Scan(&last.ID, &last.Time, &item); err != nil {
				return nil, err
			}
			items = append(items, item)
		}
		return gin.H{"items": items, "next_cursor": next}, rows.Err()
	}
}

func export(r *auth.Request) (any, error) {
	f, err := parseFilters(r, []string{"action", "from", "to"})
	if err != nil {
		return nil, err
	}
	// Fetch one extra row to distinguish a complete export from an oversized one.
	const maxRows = 5000
	rows, err := r.Tx.Query(r, `SELECT id::text,to_char(occurred_at AT TIME ZONE 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"'),actor_type,coalesce(actor_id::text,''),actor_name,action,resource_type,coalesce(resource_id,''),result,coalesce(before::text,''),coalesce(after::text,''),coalesce(host(source_ip),''),request_id FROM audit_logs`+f.where()+" ORDER BY occurred_at DESC,id DESC LIMIT "+strconv.Itoa(maxRows+1), f.args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := strings.Fields("id occurred_at actor_type actor_id actor_name action resource_type resource_id result before after source_ip request_id")
	records := auth.CSVRows{cols}
	for rows.Next() {
		if len(records) > maxRows {
			return nil, auth.ProblemWithDetails(400, "VALIDATION_FAILED", map[string]string{"hint": "Narrow the time range to export at most 5000 rows."})
		}
		values := make([]string, len(cols))
		targets := make([]any, len(cols))
		for i := range values {
			targets[i] = &values[i]
		}
		if err = rows.Scan(targets...); err != nil {
			return nil, err
		}
		for i, v := range values {
			if len(v) > 0 && strings.ContainsRune("=+-@", rune(v[0])) {
				values[i] = "'" + v
			}
		}
		records = append(records, values)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	query := r.C.Request.URL.Query()
	filter := func(name string) *string {
		if !query.Has(name) {
			return nil
		}
		v := query.Get(name)
		return &v
	}
	summary := &audit.ExportSummary{Rows: len(records) - 1, Action: filter("action"), From: filter("from"), To: filter("to")}
	if err = r.Audit("audit.export", "audit", "", "success", nil, &audit.Changes{Export: summary}); err != nil {
		return nil, err
	}
	return records, nil
}
