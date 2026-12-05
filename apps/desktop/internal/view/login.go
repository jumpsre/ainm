package view

import (
	"strings"
	"time"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// Login is the sign-in page (10-ui-ux 3.4).
type Login struct {
	// ShowRemember is false when there is no credential store; NoStore is
	// then the explanation shown in its place.
	ShowRemember bool
	NoStore      Text
	// Server is the server line ("服务器：内置（…）" or "服务器：…").
	Server    Text
	BuiltIn   bool
	ServerURL string
	// CanSubmit is false while the server is not trusted or a rate limit
	// runs; Submit is the button label (a countdown while limited).
	CanSubmit bool
	Submit    Text
	// Error is the latest refusal ("" when none); FieldsInvalid marks both
	// fields (wrong user name or password).
	Error         Text
	FieldsInvalid bool
	// Ended is the notice after a session ended without this client's
	// Logout ("" when none).
	Ended Text
	// Trust is set while the server's keys wait for confirmation.
	Trust *TrustDialog
	// ServerEditable: the server can be changed (signed out only).
	ServerEditable bool
}

// LoginAttempt is the latest refused Login or SetServer: the error and
// when it came (for the rate limit countdown).
type LoginAttempt struct {
	Err error
	At  time.Time
}

// LoginOf builds the sign-in page. now is the interface's clock, used only
// for the rate limit countdown.
func LoginOf(s port.Snapshot, last *LoginAttempt, now time.Time) Login {
	v := Login{
		ShowRemember:   s.RememberAvailable,
		BuiltIn:        s.Server.BuiltIn,
		ServerURL:      s.Server.BaseURL,
		ServerEditable: s.Session.Status == port.SessionSignedOut,
		Submit:         T("login.form.submit"),
	}
	if !s.RememberAvailable {
		v.NoStore = T("login.form.no_store")
	}
	if s.Server.BuiltIn {
		v.Server = TA("login.form.server_builtin", "url", hostOf(s.Server.BaseURL))
	} else {
		v.Server = TA("login.form.server_custom", "url", hostOf(s.Server.BaseURL))
	}
	v.CanSubmit = s.Server.Trust == port.TrustTrusted
	if s.Server.Trust == port.TrustPending {
		v.Trust = TrustOf(s.Server)
	}
	if last != nil && last.Err != nil {
		v.Error = ErrorText(last.Err)
		code, e := errorCode(last.Err)
		v.FieldsInvalid = code == string(port.ErrInvalidCredentials)
		if code == string(port.ErrRateLimited) && e != nil {
			left := last.At.Add(e.RetryAfter).Sub(now)
			if left > 0 {
				v.CanSubmit = false
				v.Submit = TA("login.form.retry_in", "seconds", int((left+time.Second-1)/time.Second))
			}
		}
	}
	if end := s.Session.Ended; end != nil && s.Session.Status == port.SessionSignedOut {
		reason := T(endReasonKeys[string(port.ReasonAdmin)])
		if k, ok := endReasonKeys[string(end.Reason)]; ok {
			reason = T(k)
		}
		if s.SystemProxy.Status == port.SystemProxyFailed {
			v.Ended = TA("login.ended.notice_proxy_not_restored", "reason", reason)
		} else {
			v.Ended = TA("login.ended.notice", "reason", reason)
		}
	}
	return v
}

func hostOf(url string) string {
	for _, p := range []string{"https://", "http://"} {
		url = strings.TrimPrefix(url, p)
	}
	return url
}

// TrustDialog asks to confirm a new server's keys.
type TrustDialog struct {
	URL  string
	Keys []TrustKey
	// Fingerprints are all pending fingerprints, for ConfirmServer.
	Fingerprints []string
}

// TrustKey is one key to confirm: its ID and its SHA-256 fingerprint in
// two lines of eight groups of four hex digits.
type TrustKey struct {
	KID   string
	Lines [2]string
}

// TrustOf builds the confirmation dialog from the pending keys.
func TrustOf(srv port.ServerState) *TrustDialog {
	d := &TrustDialog{URL: srv.BaseURL}
	for _, k := range srv.Pending {
		d.Keys = append(d.Keys, TrustKey{KID: k.KID, Lines: FingerprintLines(k.Fingerprint)})
		d.Fingerprints = append(d.Fingerprints, k.Fingerprint)
	}
	return d
}

// FingerprintLines groups a 64-digit fingerprint as two lines of eight
// groups of four. A fingerprint of another length is split as it comes.
func FingerprintLines(fp string) [2]string {
	var groups []string
	for i := 0; i < len(fp); i += 4 {
		groups = append(groups, fp[i:min(i+4, len(fp))])
	}
	half := (len(groups) + 1) / 2
	return [2]string{strings.Join(groups[:half], " "), strings.Join(groups[half:], " ")}
}

// PasswordField is where a password change error is shown.
type PasswordField string

const (
	FieldCurrent PasswordField = "current"
	FieldNext    PasswordField = "next"
	FieldRepeat  PasswordField = "repeat"
	FieldForm    PasswordField = "form"
)

// PasswordCheck is the check before ChangePassword: the two new passwords
// must match. ok is false with the message for the repeat field.
func PasswordCheck(next, repeat string) (Text, bool) {
	if next != repeat {
		return T("password.form.mismatch"), false
	}
	return Text{}, true
}

// PasswordError places a ChangePassword refusal (3.4).
func PasswordError(err error) (PasswordField, Text) {
	code, _ := errorCode(err)
	switch port.ErrorCode(code) {
	case port.ErrValidationFailed:
		return FieldNext, T("password.form.rules")
	case port.ErrInvalidCredentials:
		return FieldCurrent, T("password.form.wrong_current")
	}
	return FieldForm, ErrorText(err)
}

// Blocked is the full page of a disabled or expired account (3.4).
type Blocked struct {
	Kind  port.BlockKind
	Tone  Tone
	Title Text
	Lead  Text
	Facts []Fact
	// Proxy says what happened to the system proxy; ProxyTone is danger
	// when it could not be restored, and RetryRestore is then offered.
	Proxy        Text
	ProxyTone    Tone
	RetryRestore *Action
}

// BlockedOf builds the full page; nil when the session is not blocked.
func BlockedOf(s port.Snapshot) *Blocked {
	b := s.Session.Blocked
	if s.Session.Status != port.SessionBlocked || b == nil {
		return nil
	}
	v := &Blocked{Kind: b.Kind}
	user := ""
	if s.Session.User != nil {
		user = s.Session.User.Username
	}
	v.Facts = append(v.Facts, Fact{Label: T("blocked.fact.account"), Value: user})
	if b.Kind == port.BlockExpired {
		v.Tone, v.Title, v.Lead = ToneWarning, T("blocked.expired.title"), T("blocked.expired.lead")
		if b.ExpiredAt != nil {
			v.Facts = append(v.Facts, Fact{Label: T("blocked.fact.expired_at"), Value: DateTime(*b.ExpiredAt)})
		}
	} else {
		v.Tone, v.Title, v.Lead = ToneDanger, T("blocked.disabled.title"), T("blocked.disabled.lead")
		if b.Reason != nil && *b.Reason != "" {
			v.Facts = append(v.Facts, Fact{Label: T("blocked.fact.reason"), Value: *b.Reason})
		}
	}
	v.Facts = append(v.Facts, Fact{Label: T("blocked.fact.action"), ValueText: BlockedAction(b.Kind)})
	sp := s.SystemProxy
	if sp.Status == port.SystemProxyFailed && sp.Problem != nil && sp.Problem.Code == port.ProblemSystemProxyRestore {
		v.Proxy, v.ProxyTone = T("blocked.proxy.not_restored"), ToneDanger
		v.RetryRestore = &Action{Kind: ActRetryRestore, Enabled: sp.Enabled}
	} else {
		v.Proxy, v.ProxyTone = T("blocked.proxy.restored"), ToneSuccess
	}
	return v
}

// BlockedAction is the "处理方式" value of the page.
func BlockedAction(k port.BlockKind) Text {
	if k == port.BlockExpired {
		return T("blocked.action.renew")
	}
	return T("blocked.action.contact")
}
