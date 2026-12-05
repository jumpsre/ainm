package ui

import (
	"strings"

	mui "github.com/egoist/mygo/ui"
	"testing"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/internal/view"
	"github.com/jumpsre/ainm/apps/desktop/port"
)

// Every refusal of Login shows its message in the form (10-ui-ux 3.4).
func TestLoginErrors(t *testing.T) {
	for code, key := range map[port.ErrorCode]string{
		port.ErrInvalidCredentials: "error.code.invalid_credentials", port.ErrAccountDisabled: "error.code.account_disabled",
		port.ErrServiceExpired: "error.code.service_expired", port.ErrDeviceDisabled: "error.code.device_disabled",
		port.ErrServerUnreachable: "error.code.server_unreachable", port.ErrServiceUnavailable: "error.code.server_unreachable",
		port.ErrServerUntrusted: "error.code.server_untrusted", port.ErrServerKeyChanged: "error.code.server_key_changed",
		port.ErrValidationFailed: "error.code.validation_failed", port.ErrRememberUnavailable: "error.code.remember_unavailable",
	} {
		h := newHarness(t, signedOut(), "zh")
		h.rec.errs["Login"] = &port.Error{Code: code}
		h.fill(h.tr("login.form.user"), "demo-user")
		h.fill(h.tr("login.form.password"), "secret-password")
		h.press(h.tr("login.form.submit"))
		if got := h.rec.called("Login"); len(got) != 1 || got[0] != "Login demo-user remember=false" {
			t.Errorf("%s: calls %q", code, got)
		}
		h.mustHave(h.tr(key))
		if s := h.app.Snapshot(); s.Session.Status != port.SessionSignedOut {
			t.Errorf("%s: left the sign-in page", code)
		}
	}
}

func TestLoginDeviceLimitAndRateLimit(t *testing.T) {
	h := newHarness(t, signedOut(), "zh")
	h.rec.errs["Login"] = &port.Error{Code: port.ErrDeviceLimitReached, DeviceLimit: &port.DeviceLimit{Limit: 3, Used: 3}}
	h.fill(h.tr("login.form.user"), "demo-user")
	h.press(h.tr("login.form.submit"))
	h.mustHave(h.tr("error.code.device_limit_reached", "limit", 3))

	h = newHarness(t, signedOut(), "zh")
	h.rec.errs["Login"] = &port.Error{Code: port.ErrRateLimited, RetryAfter: 42 * time.Second}
	h.press(h.tr("login.form.submit"))
	h.mustHave(h.tr("error.code.rate_limited", "seconds", 42))
	countdown := h.tr("login.form.retry_in", "seconds", 42)
	h.mustHave(countdown)
	if !h.disabled(countdown) {
		t.Error("the sign-in button is enabled during the rate limit")
	}
}

func TestLoginRemember(t *testing.T) {
	h := newHarness(t, signedOut(), "zh")
	h.fill(h.tr("login.form.user"), "demo-user")
	h.press(h.tr("login.form.remember"))
	h.press(h.tr("login.form.submit"))
	if got := h.rec.called("Login"); len(got) != 1 || !strings.HasSuffix(got[0], "remember=true") {
		t.Errorf("calls %q", got)
	}

	s := signedOut()
	s.RememberAvailable = false
	h = newHarness(t, s, "zh")
	h.mustHave(h.tr("login.form.no_store"))
	if h.has(h.tr("login.form.remember")) {
		t.Error("remember is offered without a credential store")
	}
}

func TestServerTrust(t *testing.T) {
	s := signedOut()
	fp := "3f9a21c47be0d5189c2e44a10f6be7d3a8156c902bd4f17e58a3c06d91e24b7f"
	s.Server = port.ServerState{BaseURL: "https://other.example", Trust: port.TrustPending, Pending: []port.ServerKey{{KID: "k-2026-12", Fingerprint: fp}}}
	h := newHarness(t, s, "zh")
	h.mustHave(h.tr("login.trust.title"), "3f9a 21c4 7be0 d518 9c2e 44a1 0f6b e7d3", "a815 6c90 2bd4 f17e 58a3 c06d 91e2 4b7f")
	h.press(h.tr("login.trust.confirm"))
	if got := h.rec.called("ConfirmServer"); len(got) != 1 || got[0] != "ConfirmServer "+fp {
		t.Errorf("confirm calls %q", got)
	}
	h = newHarness(t, s, "zh")
	h.press(h.tr("login.trust.cancel"))
	if got := h.rec.called("SetServer"); len(got) != 1 || got[0] != "SetServer https://ainm.invalid" {
		t.Errorf("cancel calls %q", got)
	}
}

func TestChangeServer(t *testing.T) {
	h := newHarness(t, signedOut(), "zh")
	h.press(h.tr("login.form.advanced"))
	h.tt.Advance(time.Second)                    // the section opens with an animation
	h.fill(h.tr("login.form.server_label"), "x") // the field starts with the current address
	h.press(h.tr("login.form.server_apply"))
	if got := h.rec.called("SetServer"); len(got) != 1 || got[0] != "SetServer https://ainm.invalidx" {
		t.Errorf("calls %q", got)
	}
}

func TestSessionEnded(t *testing.T) {
	for _, reason := range []port.EndReason{port.ReasonAdmin, port.ReasonDeviceRebound, port.ReasonReuseDetected, port.ReasonPasswordChanged, port.ReasonLogout} {
		s := signedOut()
		s.Session.Ended = &port.SessionEnd{Reason: reason, At: t0}
		h := newHarness(t, s, "zh")
		v := view.LoginOf(s, nil, t0)
		h.mustHave(h.app.T(v.Ended))
	}
}

// The forced password change checks the repeat before calling the core and
// places the core's refusals (3.4).
func TestPasswordChange(t *testing.T) {
	s := signedIn(port.StateDisconnected)
	s.Session.Status = port.SessionPasswordChangeRequired
	h := newHarness(t, s, "zh")
	h.mustHave(h.tr("password.form.title"))
	h.fill(h.tr("password.form.current"), "temporary-pass")
	h.fill(h.tr("password.form.next"), "a-new-password-1")
	h.fill(h.tr("password.form.repeat"), "a-new-password-2")
	h.press(h.tr("password.form.submit"))
	h.mustHave(h.tr("password.form.mismatch"))
	if len(h.rec.called("ChangePassword")) != 0 {
		t.Error("ChangePassword called with different passwords")
	}

	h = newHarness(t, s, "zh")
	h.rec.errs["ChangePassword"] = &port.Error{Code: port.ErrValidationFailed}
	h.fill(h.tr("password.form.current"), "temporary-pass")
	h.fill(h.tr("password.form.next"), "password1234")
	h.fill(h.tr("password.form.repeat"), "password1234")
	h.press(h.tr("password.form.submit"))
	h.mustHave(h.tr("password.form.rules"))

	h = newHarness(t, s, "zh")
	h.rec.errs["ChangePassword"] = &port.Error{Code: port.ErrInvalidCredentials}
	h.fill(h.tr("password.form.current"), "wrong")
	h.fill(h.tr("password.form.next"), "a-new-password-1")
	h.fill(h.tr("password.form.repeat"), "a-new-password-1")
	h.press(h.tr("password.form.submit"))
	h.mustHave(h.tr("password.form.wrong_current"))

	h = newHarness(t, s, "zh")
	h.rec.after["ChangePassword"] = func(r *recorder) { r.snap.Session.Status = port.SessionSignedIn }
	h.fill(h.tr("password.form.current"), "temporary-pass")
	h.fill(h.tr("password.form.next"), "a-new-password-1")
	h.fill(h.tr("password.form.repeat"), "a-new-password-1")
	h.press(h.tr("password.form.submit"))
	if got := h.rec.called("ChangePassword"); len(got) != 1 || got[0] != "ChangePassword temporary-pass a-new-password-1" {
		t.Errorf("calls %q", got)
	}
	h.tt.Frame()
	h.mustHave(h.tr("conn.button.connect"))
}

// The full page offers only the export and signing out (3.4).
func TestBlockedPage(t *testing.T) {
	s := signedIn(port.StateDisconnected)
	s.Session.Status = port.SessionBlocked
	s.Session.Blocked = &port.AccountBlock{Kind: port.BlockDisabled, Reason: sp("合同到期，续约后恢复。")}
	h := newHarness(t, s, "zh")
	h.mustHave(h.tr("blocked.disabled.title"), "合同到期，续约后恢复。", h.tr("blocked.proxy.restored"))
	if got := buttons(h); strings.Join(got, "|") != h.tr("blocked.page.export")+"|"+h.tr("blocked.page.logout") {
		t.Errorf("buttons %q", got)
	}
	h.press(h.tr("blocked.page.logout"))
	if len(h.rec.called("Logout")) != 1 {
		t.Error("no Logout")
	}

	s.Session.Blocked = &port.AccountBlock{Kind: port.BlockExpired, ExpiredAt: &t0}
	s.SystemProxy = port.SystemProxyState{Enabled: true, Status: port.SystemProxyFailed, Problem: &port.Problem{Code: port.ProblemSystemProxyRestore}}
	h = newHarness(t, s, "zh")
	h.mustHave(h.tr("blocked.expired.title"), h.tr("blocked.proxy.not_restored"))
	if got := buttons(h); len(got) != 3 {
		t.Errorf("buttons %q", got)
	}
	h.press(h.tr("banner.action.retry_restore"))
	if got := h.rec.called("SetSystemProxyEnabled"); strings.Join(got, ",") != "SetSystemProxyEnabled false,SetSystemProxyEnabled true" {
		t.Errorf("retry restore calls %q", got)
	}
}

func buttons(h *harness) []string {
	var out []string
	for _, a := range h.tt.AccessAll() {
		if a.Role == mui.RoleButton {
			out = append(out, a.Name)
		}
	}
	return out
}
