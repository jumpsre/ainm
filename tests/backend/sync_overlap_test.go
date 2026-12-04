package backend_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"testing"
	"time"
)

func (api *inventoryAPI) syncSequence(id string) int64 {
	api.t.Helper()
	var seq int64
	check(api.t, api.db.QueryRow(api.t.Context(), "SELECT sync_seq FROM panels WHERE id=$1", id).Scan(&seq))
	return seq
}

func TestPanelSyncOverlap(t *testing.T) { panelMatrix(t, testPanelSyncOverlap) }

func testPanelSyncOverlap(t *testing.T, release panelRelease) {
	api := allocationFixture(t)
	f := start(t, restartDisabled, release)
	token := f.syncToken(t)
	api.sentinels = append(api.sentinels, token)
	api.exec("UPDATE admin_sessions SET reauthenticated_at=now()")
	api.call("PATCH", "/settings", payload{"sync_interval_seconds": 3600}, 200, "")
	api.client.Timeout = 25 * time.Second

	// Pause delivery after the real panel has produced its inventory. Later
	// fixture changes cannot leak into a snapshot already waiting here.
	type gate struct{ entered, release chan struct{} }
	next := make(chan gate, 1)
	target, err := url.Parse(f.base)
	check(t, err)
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.ModifyResponse = func(resp *http.Response) error {
		if resp.Request.URL.Path == "/panel/api/inbounds/list" {
			select {
			case g := <-next:
				close(g.entered)
				select {
				case <-g.release:
				case <-resp.Request.Context().Done():
					return resp.Request.Context().Err()
				}
			default:
			}
		}
		return nil
	}
	server := httptest.NewServer(proxy)
	defer server.Close()
	holdNext := func() gate {
		g := gate{make(chan struct{}), make(chan struct{})}
		next <- g
		return g
	}
	waitRead := func(g gate) {
		t.Helper()
		select {
		case <-g.entered:
		case <-time.After(8 * time.Second):
			t.Fatal("inventory read did not reach the delay proxy")
		}
	}
	register := func(name, base string) string {
		return api.call("POST", "/panels", payload{"name": name, "base_url": base, "server_address": "edge.test", "token": token}, 201, "")["id"].(string)
	}
	id := register("overlap", server.URL)
	path := "/panels/" + id + "/sync"
	// Only the transport runs concurrently. Validate responses on the test goroutine.
	startManual := func() func(int) payload {
		req, err := http.NewRequestWithContext(t.Context(), "POST", api.endpoint+path, nil)
		check(t, err)
		req.Header.Set("X-CSRF-Token", api.csrf)
		req.AddCookie(&http.Cookie{Name: "anm_admin_session", Value: api.token})
		var resp *http.Response
		done := make(chan struct{})
		go func() {
			defer close(done)
			resp, err = api.client.Do(req)
		}()
		return func(status int) payload {
			t.Helper()
			<-done
			check(t, err)
			defer resp.Body.Close()
			if resp.StatusCode != status {
				t.Fatalf("manual sync returned %d, want %d", resp.StatusCode, status)
			}
			var out payload
			check(t, json.NewDecoder(resp.Body).Decode(&out))
			return out
		}
	}
	due := func(panel string) { api.exec("UPDATE panels SET last_attempt_at=NULL WHERE id=$1", panel) }
	waitScheduled := func(panel string) {
		t.Helper()
		for deadline := time.Now().Add(8 * time.Second); ; {
			var applied bool
			check(t, api.db.QueryRow(t.Context(), "SELECT last_attempt_at IS NOT NULL AND last_sync_ok FROM panels WHERE id=$1", panel).Scan(&applied))
			if applied {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("scheduled sync did not commit")
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	add := func(name string) string {
		c := allocation(name)
		f.setupRequest(t, "clients/add", payload{"inboundIds": []int{f.inbounds[0]}, "client": payload{"email": c.Email, "id": c.UUID, "subId": c.SubID, "enable": true}})
		return c.Email
	}
	present := func(email string) {
		api.assertDB(`SELECT count(*)=1 FROM proxy_credentials c JOIN nodes n ON n.id=c.node_id
 WHERE n.panel_id=$1 AND c.upstream_email=$2 AND c.upstream_state='ok'`, id, email)
	}

	startSeq := api.syncSequence(id)
	assertSeq := func(want int64) {
		t.Helper()
		if got := api.syncSequence(id); got != want {
			t.Fatalf("sync sequence = %d, want %d", got, want)
		}
	}

	// Immediate manual sync after registration, overtaken by the first due worker.
	first := holdNext()
	manual := startManual()
	waitRead(first)
	due(id)
	waitScheduled(id)
	assertSeq(startSeq + 1)
	email := add("after-worker")
	close(first.release)
	if out := manual(200); out["ok"] != true || out["credentials_added"] != 1.0 {
		t.Fatal("manual retry did not import the client added after the worker finished")
	}
	present(email)
	assertSeq(startSeq + 2)

	// Overtake both reads of a single request. The second winner imports
	// a client absent from the delayed retry.
	first = holdNext()
	manual = startManual()
	waitRead(first)
	syncNow := func() payload {
		out := api.call("POST", path, nil, 200, "")
		if out["ok"] != true {
			t.Fatal("overtaking sync failed")
		}
		return out
	}
	syncNow()
	assertSeq(startSeq + 3)
	retry := holdNext()
	close(first.release)
	waitRead(retry)
	email = add("after-retry")
	winner := syncNow()
	close(retry.release)
	if out := manual(409); out["error"].(payload)["code"] != "VERSION_CONFLICT" {
		t.Fatal("twice-overtaken request did not report VERSION_CONFLICT")
	}
	present(email)
	assertWinner := func(out payload) {
		stamp, err := time.Parse(time.RFC3339Nano, out["finished_at"].(string))
		check(t, err)
		api.assertDB("SELECT last_attempt_at=$2 FROM panels WHERE id=$1", id, stamp)
	}
	assertWinner(winner)
	assertSeq(startSeq + 4)

	// Reverse the ordering. The serial worker processing another due panel
	// proves it finished handling its stale read before we inspect the winner.
	marker := register("worker barrier", f.base)
	first = holdNext()
	due(id)
	waitRead(first)
	email = add("after-scheduled-read")
	winner = syncNow()
	due(marker)
	close(first.release)
	waitScheduled(marker)
	present(email)
	assertWinner(winner)
	assertSeq(startSeq + 5)

	// A clock rollback leaves the previous attempt in the future.
	api.exec("UPDATE panels SET last_attempt_at=now()+interval '1 day' WHERE id=$1", id)
	email = add("after-clock-rollback")
	if out := syncNow(); out["credentials_added"] != 1.0 {
		t.Fatal("manual sync after clock rollback did not import the new client")
	}
	present(email)
	assertSeq(startSeq + 6)
}
