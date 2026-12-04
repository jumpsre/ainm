package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jumpsre/ainm/services/api/internal/jobs"
)

type eventReader struct {
	t *testing.T
	*bufio.Reader
	last int64
	body io.ReadCloser
}

func (s *eventReader) frame() (string, doc) {
	s.t.Helper()
	read := func() string {
		line, err := s.ReadString('\n')
		if err != nil {
			s.t.Fatal("incomplete SSE frame", err)
		}
		return strings.TrimSuffix(line, "\n")
	}
	event := read()
	if id, ok := strings.CutPrefix(event, "id: "); ok {
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil || n <= s.last {
			s.t.Fatal("non-increasing event ID")
		}
		s.last = n
		event = read()
	} else if event != "event: ping" {
		s.t.Fatal("missing event id")
	}
	name, ok := strings.CutPrefix(event, "event: ")
	data, ok2 := strings.CutPrefix(read(), "data: ")
	var value doc
	var compact bytes.Buffer
	if !ok || !ok2 || json.Unmarshal([]byte(data), &value) != nil || json.Compact(&compact, []byte(data)) != nil || compact.String() != data || read() != "" {
		s.t.Fatal("invalid SSE frame")
	}
	return name, value
}
func (s *eventReader) want(name string) doc {
	s.t.Helper()
	for {
		n, v := s.frame()
		if n == name {
			return v
		}
		if n != "ping" || len(v) != 0 {
			s.t.Fatalf("got event %s, want %s", n, name)
		}
	}
}
func (s *eventReader) closed() {
	s.t.Helper()
	if _, err := s.ReadByte(); err != io.EOF {
		s.t.Fatalf("expected end of stream, got %v", err)
	}
}
func TestClientEventDelivery(t *testing.T) {
	f := newClientFixture(t)
	var micros atomic.Int64
	micros.Store(f.clock.UnixMicro())
	ctx, shutdown := context.WithCancel(t.Context())
	defer shutdown()
	f.cfg.StreamContext = ctx
	f.startWithClock(func() time.Time { return time.UnixMicro(micros.Load()).UTC() })
	f.sql("UPDATE users SET must_change_password=false WHERE id=$1", f.user)
	login := func() doc { return f.login("alice", f.password, 200, "") }
	first := login()
	token := first["access_token"].(string)
	device := first["device_id"].(string)
	server := httptest.NewUnstartedServer(f.router)
	server.Config.WriteTimeout = time.Millisecond
	server.Start()
	defer server.Close()
	open := func(token, cursor string) *eventReader {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), "GET", server.URL+client+"/events", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		if cursor != "" {
			req.Header.Set("Last-Event-ID", cursor)
		}
		client := &http.Client{Timeout: 10 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" || resp.Header.Get("Cache-Control") != "no-store" {
			resp.Body.Close()
			t.Fatal("stream headers", resp.StatusCode)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return &eventReader{t, bufio.NewReader(resp.Body), 0, resp.Body}
	}
	// Close live requests before waiting for the server in a failing test.
	defer server.CloseClientConnections()
	a := open(token, "")
	if data := a.want("ping"); len(data) != 0 {
		t.Fatal("ping data")
	}
	other := uuid.New()
	f.sql("INSERT INTO users(id,username,password_hash) VALUES($1,'event_other','fixture')", other)
	var foreignID string
	if err := f.pool.QueryRow(t.Context(), "SELECT id::text FROM client_events WHERE user_id=$1", other).Scan(&foreignID); err != nil {
		t.Fatal(err)
	}
	another := login()["access_token"].(string)
	f.call("POST", client+"/auth/logout", another, nil, 204, "")
	edit := func(limit int) {
		path := "/admin/v1/users/" + f.user.String()
		u := f.call("GET", path, "cookie", nil, 200, "")
		f.call("PATCH", path, "cookie", doc{"version": u["version"], "device_limit": limit}, 200, "")
	}
	edit(2)
	if data := a.want("config.changed"); data["reason"] != "user.update" || data["version"] != 2.0 {
		t.Fatal("version event", data)
	}
	cursor := strconv.FormatInt(a.last, 10)
	a.body.Close()
	second := login()["access_token"].(string)
	f.call("POST", client+"/auth/logout", second, nil, 204, "")
	edit(3)
	a = open(token, cursor)
	if data := a.want("config.changed"); data["version"] != 3.0 {
		t.Fatal("resume data", data)
	}
	a.body.Close()
	for _, bad := range []string{"01", foreignID, "9223372036854775807"} {
		s := open(token, bad)
		if name, _ := s.frame(); name != "ping" {
			t.Fatal("unexpected replay", bad)
		}
		s.body.Close()
	}
	all := make([]*eventReader, 6)
	for i := range all {
		all[i] = open(token, "")
	}
	// The oldest may already have an in-flight ping when the sixth opens.
	silentClose := func(reader *eventReader) {
		t.Helper()
		for {
			line, err := reader.ReadString('\n')
			if err == io.EOF {
				break
			}
			if err != nil || !(line == "event: ping\n" || line == "data: {}\n" || line == "\n") {
				t.Fatal("unexpected eviction frame", err)
			}
		}
	}
	silentClose(all[0])
	for _, s := range all[1:5] {
		s.body.Close()
	}
	a = all[5]
	f.call("POST", client+"/auth/logout", token, nil, 204, "")
	if data := a.want("session.revoked"); data["reason"] != "logout" {
		t.Fatal("logout reason")
	}
	a.closed()
	// Verify the unified revocation entry point through the public operations.
	for _, reason := range []string{"admin", "password_changed", "device_rebound", "reuse_detected", "device_disabled", "device_unbound"} {
		pair := login()
		token = pair["access_token"].(string)
		a = open(token, "")
		switch reason {
		case "admin":
			f.adminAction("/users/"+f.user.String()+"/force-logout", nil, 204)
		case "password_changed":
			otherToken := login()["access_token"].(string)
			next := "Next-" + uuid.NewString()
			f.call("POST", client+"/auth/password", otherToken, doc{"current_password": f.password, "new_password": next}, 204, "")
			f.password = next
		case "device_rebound":
			f.newKey()
			login()
		case "reuse_detected":
			raw := pair["refresh_token"].(string)
			f.refresh(f.proof(device, raw), 200, "")
			f.refresh(f.proof(device, raw), 401, "SESSION_REVOKED")
		case "device_disabled":
			f.adminAction("/devices/"+device+"/disable", nil, 200)
		case "device_unbound":
			f.adminAction("/devices/"+device+"/unbind", nil, 200)
		}
		if data := a.want("session.revoked"); len(data) != 1 || data["reason"] != reason {
			t.Fatal("revocation cause", reason, data)
		}
		a.closed()
		if reason == "device_disabled" {
			f.adminAction("/devices/"+device+"/enable", nil, 200)
		}
	}
	f.device["install_id"] = uuid.NewString()
	var resumeAllocationAfter int64
	for _, reason := range []string{"account.disabled", "account.expired"} {
		node, ip, cred, allocation := uuid.New(), uuid.New(), uuid.New(), uuid.New()
		f.sql("INSERT INTO nodes(id,name,protocol,server_address,server_port) VALUES($1,'edge','http','edge.test',80)", node)
		f.sql("INSERT INTO ip_resources(id,address,status,node_id) VALUES($1,$2,'allocated',$3)", ip, map[string]string{"account.disabled": "192.0.2.1", "account.expired": "192.0.2.2"}[reason], node)
		f.sql("INSERT INTO proxy_credentials(id,node_id,label,secret_enc) VALUES($1,$2,'fixture','fixture')", cred, node)
		f.sql("INSERT INTO ip_allocations(id,user_id,ip_id,node_id,credential_id,status,allocated_by) SELECT $1,$2,$3,$4,$5,'active',id FROM admins WHERE username='operator'", allocation, f.user, ip, node, cred)
		pair := login()
		if reason == "account.disabled" {
			if err := f.pool.QueryRow(t.Context(), "SELECT max(id) FROM client_events WHERE user_id=$1", f.user).Scan(&resumeAllocationAfter); err != nil {
				t.Fatal(err)
			}
			a = open(pair["access_token"].(string), "")
		} else {
			a = open(pair["access_token"].(string), strconv.FormatInt(resumeAllocationAfter, 10))
			a.want("allocation.revoked")
			a.want("config.changed")
			a.want("config.changed")
		}
		if reason == "account.disabled" {
			f.adminAction("/users/"+f.user.String()+"/disable", doc{"reason": "operator reason"}, 200)
		} else {
			f.sql("UPDATE users SET expires_at=$2 WHERE id=$1", f.user, f.clock)
			if err := jobs.Expire(t.Context(), f.pool, func() time.Time { return f.clock }); err != nil {
				t.Fatal(err)
			}
		}
		if d := a.want("allocation.revoked"); d["reason"] != "user_retention" || d["allocation_id"] != allocation.String() {
			t.Fatal("allocation removal", d)
		}
		a.want("config.changed")
		data := a.want(reason)
		a.closed()
		if reason == "account.disabled" {
			if data["reason"] != "operator reason" {
				t.Fatal("disable reason")
			}
			f.adminAction("/users/"+f.user.String()+"/enable", nil, 200)
		} else {
			at, err := time.Parse(time.RFC3339Nano, data["expired_at"].(string))
			if err != nil || !at.Equal(f.clock) {
				t.Fatal("expiry event time")
			}
		}
	}
	f.sql("UPDATE users SET expires_at=NULL WHERE id=$1", f.user)
	a = open(login()["access_token"].(string), "")
	micros.Store(f.clock.Add(11 * time.Minute).UnixMicro())
	a.want("ping")
	micros.Store(f.clock.Add(30 * 24 * time.Hour).UnixMicro())
	silentClose(a)
	a = open(login()["access_token"].(string), "")
	shutdown()
	silentClose(a)
}
