package view

import (
	"strings"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// errorKeys translate every port.ErrorCode (10-ui-ux 3.4 for the login
// form; the others appear where the call that returned them is shown).
var errorKeys = map[string]string{
	string(port.ErrValidationFailed):       "error.code.validation_failed",
	string(port.ErrUnauthenticated):        "error.code.unauthenticated",
	string(port.ErrInvalidCredentials):     "error.code.invalid_credentials",
	string(port.ErrSessionRevoked):         "error.code.session_revoked",
	string(port.ErrAccountDisabled):        "error.code.account_disabled",
	string(port.ErrServiceExpired):         "error.code.service_expired",
	string(port.ErrDeviceLimitReached):     "error.code.device_limit_reached",
	string(port.ErrDeviceDisabled):         "error.code.device_disabled",
	string(port.ErrPasswordChangeRequired): "error.code.password_change_required",
	string(port.ErrRateLimited):            "error.code.rate_limited",
	string(port.ErrServiceUnavailable):     "error.code.server_unreachable",
	string(port.ErrInternal):               "error.code.other",
	string(port.ErrServerUnreachable):      "error.code.server_unreachable",
	string(port.ErrServerUntrusted):        "error.code.server_untrusted",
	string(port.ErrServerKeyChanged):       "error.code.server_key_changed",
	string(port.ErrInvalidURL):             "error.code.invalid_url",
	string(port.ErrRememberUnavailable):    "error.code.remember_unavailable",
	string(port.ErrNotSignedIn):            "error.code.not_signed_in",
	string(port.ErrInvalidState):           "error.code.invalid_state",
	string(port.ErrConfigUnavailable):      "error.code.config_unavailable",
	string(port.ErrConfigRejected):         "error.code.config_rejected",
	string(port.ErrAllocationNotFound):     "error.code.allocation_not_found",
	string(port.ErrNotConnected):           "error.code.not_connected",
	string(port.ErrConnectFailed):          "error.code.connect_failed",
	string(port.ErrClosed):                 "error.code.closed",
	string(port.ErrHelperCancelled):        "error.code.helper_cancelled",
	string(port.ErrHelperFailed):           "error.code.helper_failed",
}

// ErrorText is the message for an error a Core method returned. Codes this
// version does not know show the generic message with the code.
func ErrorText(err error) Text {
	code, e := errorCode(err)
	if code == "" {
		return TA("error.code.other", "code", "UNKNOWN")
	}
	key, ok := errorKeys[code]
	if !ok {
		return TA("error.code.other", "code", code)
	}
	switch port.ErrorCode(code) {
	case port.ErrRateLimited:
		secs := 0
		if e != nil {
			secs = int((e.RetryAfter + 999_999_999) / 1_000_000_000)
		}
		return TA(key, "seconds", secs)
	case port.ErrDeviceLimitReached:
		limit := 0
		if e != nil && e.DeviceLimit != nil {
			limit = e.DeviceLimit.Limit
		}
		return TA(key, "limit", limit)
	case port.ErrInternal:
		return TA(key, "code", code)
	case port.ErrConnectFailed, port.ErrConfigRejected:
		if e != nil && e.Problem != nil {
			return ProblemTitle(*e.Problem)
		}
	}
	return T(key)
}

func errorCode(err error) (string, *port.Error) {
	switch e := err.(type) {
	case nil:
		return "", nil
	case *port.Error:
		return string(e.Code), e
	case port.ErrorCode:
		return string(e), nil
	}
	// A wrapped *port.Error.
	type unwrapper interface{ Unwrap() error }
	if u, ok := err.(unwrapper); ok {
		return errorCode(u.Unwrap())
	}
	return "", nil
}

// problemTitleKeys and problemBodyKeys translate every port.ProblemCode:
// the title is a short phrase (banners, cards, reasons), the body a sentence
// that says what it means for the user (problem cards, details).
var problemTitleKeys, problemBodyKeys = func() (map[string]string, map[string]string) {
	titles, bodies := map[string]string{}, map[string]string{}
	for _, c := range []port.ProblemCode{
		port.ProblemConfigSignature, port.ProblemConfigUnknownKey, port.ProblemConfigWrongOwner, port.ProblemConfigRollback,
		port.ProblemConfigSchema, port.ProblemConfigGenerate, port.ProblemConfigKernelReject, port.ProblemLeaseExpired,
		port.ProblemAllocationRevoked, port.ProblemNoAllocations,
		port.ProblemKernelIntegrity, port.ProblemKernelStart, port.ProblemKernelExited, port.ProblemNodeUnreachable,
		port.ProblemEgressUnknown, port.ProblemEgressMismatch,
		port.ProblemServerUnreachable, port.ProblemServerError,
		port.ProblemDNSNotProxied, port.ProblemIPv6Exposed, port.ProblemUnexpectedDirect, port.ProblemDiagUnavailable,
		port.ProblemSystemProxyUnsupported, port.ProblemSystemProxySet, port.ProblemSystemProxyRestore, port.ProblemSystemProxyChanged,
		port.ProblemHelperUnavailable, port.ProblemHelperInstall, port.ProblemHelperUninstall, port.ProblemTUNFailed,
	} {
		titles[string(c)] = "problem.title." + string(c)
		bodies[string(c)] = "problem.body." + string(c)
	}
	return titles, bodies
}()

// ProblemTitle is a problem's short phrase; unknown codes show the generic
// one with the code.
func ProblemTitle(p port.Problem) Text {
	if k, ok := problemTitleKeys[string(p.Code)]; ok {
		return T(k)
	}
	return TA("problem.title.other", "code", string(p.Code))
}

// ProblemBody is a problem's explanation.
func ProblemBody(p port.Problem) Text {
	if k, ok := problemBodyKeys[string(p.Code)]; ok {
		return T(k)
	}
	return TA("problem.body.other", "code", string(p.Code))
}

// endReasonKeys translate every port.EndReason (10-ui-ux 3.4).
var endReasonKeys = map[string]string{
	string(port.ReasonAdmin):           "login.ended.admin",
	string(port.ReasonRevoked):         "login.ended.admin",
	string(port.ReasonDeviceDisabled):  "login.ended.device_disabled",
	string(port.ReasonDeviceUnbound):   "login.ended.device_unbound",
	string(port.ReasonDeviceRebound):   "login.ended.device_rebound",
	string(port.ReasonReuseDetected):   "login.ended.reuse_detected",
	string(port.ReasonExpired):         "login.ended.expired",
	string(port.ReasonPasswordChanged): "login.ended.password_changed",
	string(port.ReasonLogout):          "login.ended.logout",
}

// stepKeys translate every port.ConnectStep (3.2, 3.3).
var stepKeys = map[string]string{
	string(port.StepValidateConfig): "conn.step.validate_config",
	string(port.StepStartKernel):    "conn.step.start_kernel",
	string(port.StepEstablish):      "conn.step.establish",
	string(port.StepVerifyEgress):   "conn.step.verify_egress",
}

// steps is the order of the connecting steps.
var steps = []port.ConnectStep{port.StepValidateConfig, port.StepStartKernel, port.StepEstablish, port.StepVerifyEgress}

// diagNameKeys and diagNoteKeys name each check and its note when it
// passed (3.2, 3.5).
var diagNameKeys = map[string]string{
	string(port.DiagEgress):   "diag.name.egress",
	string(port.DiagDNS):      "diag.name.dns",
	string(port.DiagIPv6):     "diag.name.ipv6",
	string(port.DiagDirect):   "diag.name.direct",
	string(port.DiagWebRTC):   "diag.name.webrtc",
	string(port.DiagTimezone): "diag.name.timezone",
}

var diagNoteKeys = map[string]string{
	string(port.DiagEgress): "diag.pass.egress",
	string(port.DiagDNS):    "diag.pass.dns",
	string(port.DiagIPv6):   "diag.pass.ipv6",
	string(port.DiagDirect): "diag.pass.direct",
}

// diagKinds is the order of the checks (port DiagnosticsState.Items).
var diagKinds = []port.DiagKind{port.DiagEgress, port.DiagDNS, port.DiagIPv6, port.DiagDirect, port.DiagWebRTC, port.DiagTimezone}

// modeKeys name the policy's connection modes (3.8).
var modeKeys = map[string]string{
	"rule":   "settings.general.mode_rule",
	"global": "settings.general.mode_global",
	"direct": "settings.general.mode_direct",
}

// ModeText names a connection mode; an unknown one is shown as it is.
func ModeText(mode string) Text {
	if k, ok := modeKeys[strings.ToLower(mode)]; ok {
		return T(k)
	}
	return TA("settings.general.mode_other", "mode", mode)
}

// methodKeys name every port.ConnectionMode (3.3, 3.8).
var methodKeys = map[string]string{
	string(port.ModeSystemProxy): "conn.method.system_proxy",
	string(port.ModeTUN):         "conn.method.tun",
}

// MethodText names a connection method; zero for none and for one this
// version does not know.
func MethodText(mode port.ConnectionMode) Text {
	if k, ok := methodKeys[string(mode)]; ok {
		return T(k)
	}
	return Text{}
}

// helperKeys name every port.HelperStatus (the service row, 3.8).
var helperKeys = map[string]string{
	string(port.HelperUnsupported):  "settings.method.helper_unsupported",
	string(port.HelperNotInstalled): "settings.method.helper_not_installed",
	string(port.HelperOutdated):     "settings.method.helper_outdated",
	string(port.HelperReady):        "settings.method.helper_ready",
	string(port.HelperUnavailable):  "settings.method.helper_unavailable",
}

// ipTypeKeys name the IP types (switch dialog).
var ipTypeKeys = map[string]string{
	"residential": "ip.type.residential",
	"datacenter":  "ip.type.datacenter",
	"mobile":      "ip.type.mobile",
	"other":       "ip.type.other",
}

func ipTypeText(t string) Text {
	if k, ok := ipTypeKeys[t]; ok {
		return T(k)
	}
	return T("ip.type.other")
}
