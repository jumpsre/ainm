package ui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// A code this version does not know still says the sign-in failed (3.4).
func TestLoginUnknownError(t *testing.T) {
	h := newHarness(t, signedOut(), "zh")
	h.rec.errs["Login"] = &port.Error{Code: "SOMETHING_NEW"}
	h.press(h.tr("login.form.submit"))
	h.mustHave(h.tr("login.form.error_other", "code", "SOMETHING_NEW"))
}

// Closing all connections is confirmed first (3.5, 3.6), and the detail of a
// failed direct check lists the unexpected connections.
func TestCloseAllConfirmsAndDirectList(t *testing.T) {
	s := signedIn(port.StateConnected)
	s.Diagnostics.Items[3] = port.DiagItem{Kind: port.DiagDirect, Status: port.DiagFail, Problem: &port.Problem{Code: port.ProblemUnexpectedDirect}}
	h := newHarness(t, s, "zh")
	h.rec.conns = []port.Connection{{ID: "1", Host: "telemetry.example.net", Port: 443, Chain: []string{"DIRECT"}, Rule: "MATCH", Unexpected: true}, {ID: "2", Host: "claude.ai", Port: 443, Chain: []string{"n"}}}
	h.app.diag.selected = port.DiagDirect
	h.app.Navigate(PageDiagnostics)
	h.tt.Frame()
	h.mustHave(h.tr("diag.detail.direct_item", "target", "telemetry.example.net:443", "rule", "MATCH"))
	if h.has(h.tr("diag.detail.direct_item", "target", "claude.ai:443", "rule", "")) {
		t.Error("an expected connection is listed")
	}
	h.press(h.tr("traffic.page.close_all"))
	if len(h.rec.called("CloseConnections")) != 0 {
		t.Fatal("closed without confirmation")
	}
	h.mustHave(h.tr("traffic.close.title"))
	h.press(h.tr("traffic.close.confirm"))
	if len(h.rec.called("CloseConnections")) != 1 {
		t.Error("not closed after confirmation")
	}
}

// The password change's refusals sit under their fields (3.4).
func TestPasswordErrorPlacement(t *testing.T) {
	s := signedIn(port.StateDisconnected)
	s.Session.Status = port.SessionPasswordChangeRequired
	for code, between := range map[port.ErrorCode][2]string{
		port.ErrInvalidCredentials: {"password.form.current", "password.form.next"},
		port.ErrValidationFailed:   {"password.form.next", "password.form.repeat"},
	} {
		h := newHarness(t, s, "zh")
		h.rec.errs["ChangePassword"] = &port.Error{Code: code}
		h.fill(h.tr("password.form.current"), "temporary-pass")
		h.fill(h.tr("password.form.next"), "a-new-password-1")
		h.fill(h.tr("password.form.repeat"), "a-new-password-1")
		h.press(h.tr("password.form.submit"))
		_, msg := passwordMessage(code)
		m, ok := h.tt.Find(h.tr(msg))
		top, ok1 := h.tt.Find(h.tr(between[0]))
		bottom, ok2 := h.tt.Find(h.tr(between[1]))
		if !ok || !ok1 || !ok2 || m.Y <= top.Y || m.Y >= bottom.Y {
			t.Errorf("%s: message at %v, not between %s (%v) and %s (%v)", code, m.Y, between[0], top.Y, between[1], bottom.Y)
		}
	}
}

func passwordMessage(code port.ErrorCode) (string, string) {
	if code == port.ErrInvalidCredentials {
		return "current", "password.form.wrong_current"
	}
	return "next", "password.form.rules"
}

// The export keeps log entries that share a time across pages.
func TestRecentLogsPaging(t *testing.T) {
	r := newRecorder(signedIn(port.StateConnected))
	for i := 0; i < 1500; i++ {
		at := t0.Add(-time.Duration(i/10) * time.Second) // ten entries a second
		r.logs = append(r.logs, port.LogEntry{At: at, Kind: port.LogApp, Level: "info", Message: fmt.Sprint("entry ", i)})
	}
	got, err := recentLogs(context.Background(), r, t0.Add(-time.Hour))
	if err != nil || len(got) != 1500 {
		t.Fatalf("%d entries, %v", len(got), err)
	}
	seen := map[string]bool{}
	for _, e := range got {
		if seen[e.Message] {
			t.Fatalf("%s twice", e.Message)
		}
		seen[e.Message] = true
	}
}

// Every banner's button does what the view model says.
func TestBannerActions(t *testing.T) {
	mismatch := signedIn(port.StateConnected)
	mismatch.Connection.Egress = &port.Egress{IP: "198.51.100.7", Expected: "203.0.113.10", At: t0}
	h := newHarness(t, mismatch, "zh")
	h.press(h.tr("banner.action.recheck"))
	if len(h.rec.called("RunDiagnostics")) != 1 {
		t.Error("recheck did not run the diagnostics")
	}

	changed := signedIn(port.StateConnected)
	changed.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyChanged}
	h = newHarness(t, changed, "zh")
	h.press(h.tr("banner.action.reapply"))
	if got := h.rec.called("SetSystemProxyEnabled"); strings.Join(got, ",") != "SetSystemProxyEnabled true" {
		t.Errorf("reapply calls %q", got)
	}

	before := signedIn(port.StateConnected)
	h = newHarness(t, before, "zh")
	revoked := signedIn(port.StateDisconnected)
	revoked.Config.Allocations, revoked.Config.Selected = revoked.Config.Allocations[1:], ""
	revoked.Connection = port.ConnectionStatus{State: port.StateConfigInvalid, Problem: &port.Problem{Code: port.ProblemAllocationRevoked}, Since: t0}
	h.set(revoked)
	h.mustHave(h.tr("banner.revoked.title_named", "name", "美西住宅专线 01"), h.tr("banner.revoked.body_was_connected"))
	if !h.disabled(h.tr("conn.button.connect")) {
		t.Error("connect is enabled before an IP is chosen")
	}
	h.press(h.tr("banner.action.ok"))
	if h.has(h.tr("banner.revoked.title_named", "name", "美西住宅专线 01")) {
		t.Error("the banner stays after 知道了")
	}
	if len(h.rec.calls) != 0 {
		t.Errorf("calls %q", h.rec.calls)
	}
}
