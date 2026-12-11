package backend_test

import (
	"crypto/rand"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDashboardAndSettings(t *testing.T) {
	f := allocationFixture(t)
	a, b, n := f.userID(), f.userID(), f.nodeID()
	ip, c := f.pair(n, 1)
	second, c2 := f.pair(n, 2)
	for _, pair := range [][2]string{{ip, c}, {second, c2}} {
		allocation := f.call("POST", "/allocations", payload{"user_id": a, "ip_id": pair[0], "credential_id": pair[1]}, 201, "")
		if pair[0] == second {
			f.call("POST", "/allocations/"+allocation["id"].(string)+"/revoke", payload{"reason": "testing"}, 200, "")
		}
	}
	f.exec("UPDATE nodes SET status='disabled' WHERE id=$1", f.nodeID())
	f.exec("UPDATE users SET status='disabled',expires_at=now()+interval '9 days' WHERE id=$1", b)
	f.exec("UPDATE users SET expires_at=now()+interval '1 day' WHERE id=$1", a)
	f.exec("UPDATE ip_resources SET expires_at=now()+interval '3 days' WHERE id=$1", ip)
	for _, u := range []string{a, b} {
		f.exec(`INSERT INTO devices(id,user_id,install_id,public_key,name,os,arch,client_version,last_seen_at)
 VALUES($1,$2,'one','x','pc','linux','amd64','1',now())`, uuid.Must(uuid.NewV7()), u)
	}
	f.exec("INSERT INTO login_logs(id,subject_type,login_name,result) VALUES($1,'admin','operator','success')", uuid.Must(uuid.NewV7()))
	if counts := f.call("GET", "/dashboard/summary", nil, 200, "")["allocations"].(payload); counts["revoking_overdue"] != 0.0 || counts["revoking"] != 1.0 {
		t.Fatalf("fresh revocation counts: %v", counts)
	}
	f.exec("UPDATE ip_allocations SET revoked_at=now()-interval '31 minutes' WHERE status='revoking'")
	p := f.call("GET", "/dashboard/summary", nil, 200, "")
	for k, want := range map[string]payload{"users": {"total": 2.0, "active": 1.0, "disabled": 1.0}, "devices": {"total": 2.0, "online": 1.0}, "ips": {"total": 2.0, "by_status": payload{"allocated": 2.0}}, "nodes": {"total": 2.0, "enabled": 1.0, "disabled": 1.0}, "allocations": {"active": 1.0, "revoking": 1.0, "revoking_overdue": 1.0}, "panels": {"total": 0.0, "failing": 0.0}} {
		if !reflect.DeepEqual(p[k], want) {
			t.Fatalf("summary %s = %v, want %v", k, p[k], want)
		}
	}
	exp := p["expiring"].([]any)
	logs := p["recent_logins"].([]any)
	if len(exp) != 2 || exp[0].(payload)["id"] != a || exp[1].(payload)["id"] != ip || len(logs) != 1 || logs[0].(payload)["login_name"] != "operator" {
		t.Fatalf("unexpected activity: %v", p)
	}
	settings := f.call("GET", "/settings", nil, 200, "")
	if settings["expiry_reminder_days"] != 7.0 || settings["sync_interval_seconds"] != 60.0 || len(settings) != 5 {
		t.Fatal(settings)
	}
	for _, bad := range []payload{{}, {"site_name": nil}, {"unknown": 3}, {"expiry_reminder_days": 91}, {"revoke_alert_minutes": 0}, {"user_ip_retention_days": -1}, {"sync_interval_seconds": 29}, {"sync_interval_seconds": 3601}} {
		f.call("PATCH", "/settings", bad, 400, "VALIDATION_FAILED")
	}
	original, err := json.Marshal(settings)
	check(t, err)
	settings["sync_interval_seconds"] = 3600.0
	settings["site_name"] = "Example"
	settings["expiry_reminder_days"] = 90.0
	for _, got := range []payload{f.call("PATCH", "/settings", payload{"site_name": "Example", "expiry_reminder_days": 90, "sync_interval_seconds": 3600}, 200, ""), f.call("GET", "/settings", nil, 200, "")} {
		if !reflect.DeepEqual(got, settings) {
			t.Fatal(got)
		}
	}
	f.assertDB("SELECT count(*)=1 FROM audit_logs WHERE action='settings.update' AND actor_id=$1 AND result='success' AND before->>'version'='1' AND after->>'version'='2'", f.admin)
	changed, err := json.Marshal(settings)
	check(t, err)
	f.assertDB("SELECT (before-'version')=$1::jsonb AND (after-'version')=$2::jsonb FROM audit_logs WHERE action='settings.update'", original, changed)
	f.exec("UPDATE admin_roles SET role_id=(SELECT id FROM roles WHERE name='ops_admin') WHERE admin_id=$1", f.admin)
	f.call("PATCH", "/settings", payload{"site_name": "denied"}, 403, "PERMISSION_DENIED")
	f.call("GET", "/audit-logs/export", nil, 403, "PERMISSION_DENIED")
}

func TestAuditAndLoginReports(t *testing.T) {
	f := allocationFixture(t)
	target := uuid.Must(uuid.NewV7()).String()
	base := "/audit-logs?"
	for _, prefix := range []string{"=", "+", "-", "@"} {
		f.exec(`INSERT INTO audit_logs(id,occurred_at,actor_type,actor_id,actor_name,action,resource_type,resource_id,request_id,result)
 VALUES($1,'2026-01-02T00:00:00Z','admin',$2,$3,'sample','node',$4,$5,'success')`, uuid.Must(uuid.NewV7()), f.admin, prefix+"cell", target, prefix+rand.Text())
	}
	q := url.Values{"actor_id": {f.admin}, "resource_id": {target}, "action": {"sample"}, "resource_type": {"node"}, "from": {"2026-01-01T00:00:00Z"}, "to": {"2026-01-03T00:00:00Z"}, "page_size": {"2"}}
	seen := map[string]bool{}
	for i := 0; i < 2; i++ {
		p := f.call("GET", base+q.Encode(), nil, 200, "")
		items := p["items"].([]any)
		if len(items) != 2 {
			t.Fatal(p)
		}
		for _, it := range items {
			id := it.(payload)["id"].(string)
			if seen[id] {
				t.Fatal("repeated row")
			}
			seen[id] = true
		}
		if i == 0 {
			q.Set("cursor", p["next_cursor"].(string))
		} else if p["next_cursor"] != nil {
			t.Fatal(p)
		}
	}
	q.Del("cursor")
	for k, v := range map[string]string{"resource_type": "ip", "resource_id": f.admin, "actor_id": target, "action": "missing", "from": "2026-01-03T00:00:00Z", "to": "2026-01-01T00:00:00Z"} {
		original := q.Get(k)
		q.Set(k, v)
		if len(f.call("GET", base+q.Encode(), nil, 200, "")["items"].([]any)) != 0 {
			t.Fatalf("ignored %s", k)
		}
		q.Set(k, original)
	}
	for _, query := range []string{"actor_id=no", "cursor=invalid", "page_size=101", "from=no"} {
		f.call("GET", base+query, nil, 400, "VALIDATION_FAILED")
	}
	export := func(query string) [][]string {
		t.Helper()
		req, err := http.NewRequest("GET", f.endpoint+"/audit-logs/export?"+query, nil)
		check(t, err)
		req.AddCookie(&http.Cookie{Name: "anm_admin_session", Value: f.token})
		res, err := f.client.Do(req)
		check(t, err)
		defer res.Body.Close()
		if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/csv") {
			t.Fatal(res.Status, res.Header)
		}
		records, err := csv.NewReader(res.Body).ReadAll()
		check(t, err)
		return records
	}
	records := export(q.Encode() + "&object_or_request_id=ignored")
	if len(records) != 5 || records[0][4] != "actor_name" {
		t.Fatal("unexpected CSV")
	}
	names := map[string]bool{}
	for _, record := range records[1:] {
		names[record[4]] = true
		if !strings.HasPrefix(record[12], record[4][:2]) {
			t.Fatal("unescaped CSV request_id")
		}
	}
	for _, p := range []string{"=", "+", "-", "@"} {
		if !names["'"+p+"cell"] {
			t.Fatal("unsafe or missing CSV cell", p)
		}
	}
	f.assertDB(`SELECT count(*)=1 FROM audit_logs WHERE action='audit.export' AND after->'export' = '{"rows":4,"action":"sample","from":"2026-01-01T00:00:00Z","to":"2026-01-03T00:00:00Z"}'::jsonb AND actor_id=$1 AND result='success'`, f.admin)
	f.exec("INSERT INTO audit_logs(id,actor_type,actor_name,action,resource_type,request_id,result) SELECT gen_random_uuid(),'system','system','bulk','node',i::text,'success' FROM generate_series(1,5000) i")
	if rows := export("action=bulk"); len(rows) != 5001 {
		t.Fatalf("export returned %d rows including header", len(rows))
	}
	f.exec("INSERT INTO audit_logs(id,actor_type,actor_name,action,resource_type,request_id,result) VALUES(gen_random_uuid(),'system','system','bulk','node','5001','success')")
	limit := f.call("GET", "/audit-logs/export?action=bulk", nil, 400, "VALIDATION_FAILED")
	if !strings.Contains(limit["error"].(payload)["details"].(payload)["hint"].(string), "time range") {
		t.Fatal(limit)
	}
	for i, s := range []string{"user", "admin", "admin", "admin"} {
		result := "failure"
		if i == 1 {
			result = "success"
		}
		f.exec("INSERT INTO login_logs(id,subject_type,login_name,result) VALUES($1,$2,$3,$4)", uuid.Must(uuid.NewV7()), s, fmt.Sprint(i), result)
	}
	path := "/login-logs?subject_type=admin&result=failure&page_size=1&object_or_request_id=ignored"
	first := f.call("GET", path, nil, 200, "")
	second := f.call("GET", path+"&cursor="+first["next_cursor"].(string), nil, 200, "")
	for i, page := range []payload{first, second} {
		items := page["items"].([]any)
		if len(items) != 1 || items[0].(payload)["login_name"] != fmt.Sprint(3-i) {
			t.Fatal(page)
		}
	}
	if second["next_cursor"] != nil {
		t.Fatal("extra login page")
	}
}

func TestAuditObjectOrRequestID(t *testing.T) {
	f := allocationFixture(t)
	const request = "12345678-abcd-4321-abcd-123456789abc"
	object, otherRequest := uuid.NewString(), uuid.NewString()
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	insert := func(hour int, resourceID any, requestID, result string) string {
		t.Helper()
		id := uuid.NewString()
		f.exec(`INSERT INTO audit_logs(id,occurred_at,actor_type,actor_name,action,resource_type,resource_id,request_id,result)
			VALUES($1,$2,'system','system','sample','node',$3,$4,$5)`, id, start.Add(time.Duration(hour)*time.Hour), resourceID, requestID, result)
		return id
	}
	first := insert(0, object, request, "success")
	noObject := insert(1, nil, request, "success")
	failed := insert(2, object, request, "failure")
	byObject := insert(3, request, otherRequest, "success")
	unrelated := insert(4, object, otherRequest, "success")

	const path = "/audit-logs?object_or_request_id="
	page := func(query string, want ...string) payload {
		t.Helper()
		p := f.call("GET", path+query, nil, 200, "")
		var ids []string
		for _, item := range p["items"].([]any) {
			ids = append(ids, item.(payload)["id"].(string))
		}
		if !slices.Equal(ids, want) {
			t.Fatalf("object_or_request_id=%s: got IDs %v, want %v", query, ids, want)
		}
		return p
	}
	page(strings.ToUpper(request), byObject, failed, noObject, first)
	page(object, unrelated, failed, first)
	page(request+"&resource_id="+object, failed, first)
	page(request+"&result=failure", failed)
	page(request+"&from=2026-01-01T01:00:00Z&to=2026-01-01T02:00:00Z", failed, noObject)

	query := request + "&page_size=2"
	p := page(query, byObject, failed)
	cursor, ok := p["next_cursor"].(string)
	if !ok || cursor == "" {
		t.Fatal("missing next_cursor on first page")
	}
	if p := page(query+"&cursor="+url.QueryEscape(cursor), noObject, first); p["next_cursor"] != nil {
		t.Fatal("unexpected next_cursor on final page")
	}
	for _, bad := range []string{"", "invalid", " " + request, request + " ", " " + request + " ", "[" + request + "]"} {
		f.call("GET", path+url.QueryEscape(bad), nil, 400, "VALIDATION_FAILED")
	}
}

func TestAuditResultFilter(t *testing.T) {
	f := allocationFixture(t)
	const path = "/audit-logs?action=result_filter"
	for _, result := range []string{"success", "failure"} {
		f.exec(`INSERT INTO audit_logs(id,actor_type,actor_name,action,resource_type,request_id,result)
			VALUES($1,'system','system','result_filter','admin',$2,$3)`, uuid.Must(uuid.NewV7()), rand.Text(), result)
	}
	for _, tc := range []struct {
		query string
		want  map[string]int
	}{
		{"&result=failure", map[string]int{"failure": 1}},
		{"&result=success", map[string]int{"success": 1}},
		{"", map[string]int{"success": 1, "failure": 1}},
	} {
		counts := map[string]int{}
		for _, item := range f.call("GET", path+tc.query, nil, 200, "")["items"].([]any) {
			counts[item.(payload)["result"].(string)]++
		}
		if !reflect.DeepEqual(counts, tc.want) {
			t.Errorf("audit results for %q = %v, want %v", tc.query, counts, tc.want)
		}
	}
	for _, query := range []string{"&result=", "&result=SUCCESS", "&result=other"} {
		f.call("GET", path+query, nil, 400, "VALIDATION_FAILED")
	}
}
