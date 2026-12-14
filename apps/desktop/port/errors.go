package port

import (
	"errors"
	"time"
)

// ErrSecretNotFound is what a SecretStore returns for a key without a value.
var ErrSecretNotFound = errors.New("secret not found")

// Error is the error of every Core method.
type Error struct {
	Code    ErrorCode
	Message string // English, for logs; the interface translates Code
	// RetryAfter is set with ErrRateLimited (from Retry-After).
	RetryAfter time.Duration
	// DeviceLimit is set with ErrDeviceLimitReached.
	DeviceLimit *DeviceLimit
	// Problem is set with ErrConnectFailed and ErrConfigRejected (see
	// Connect, SelectAllocation, RefreshConfig).
	Problem *Problem
}

func (e *Error) Error() string {
	if e.Message == "" {
		return string(e.Code)
	}
	return string(e.Code) + ": " + e.Message
}

// Is makes errors.Is(err, port.ErrClosed) and errors.Is(err,
// &port.Error{Code: c}) match by code.
func (e *Error) Is(target error) bool {
	switch t := target.(type) {
	case ErrorCode:
		return t == e.Code
	case *Error:
		return t.Code == e.Code
	}
	return false
}

// DeviceLimit is the detail of ErrDeviceLimitReached.
type DeviceLimit struct {
	Limit int
	Used  int
}

// ErrorCode is an Error's code. It is an error itself only so that
// errors.Is can take it; Core methods return *Error.
//
// Server answers (client-v1.yaml) are handled this way:
//   - 401 TOKEN_EXPIRED, and 401 UNAUTHENTICATED on a call made with an
//     access token: the core refreshes once and retries; neither is
//     returned. If the retried call answers 401 UNAUTHENTICATED again,
//     the session ends (ReasonExpired) and the call returns
//     ErrUnauthenticated.
//   - A refresh answering 401 PROOF_INVALID is retried once with a new
//     challenge. If it fails again, or the refresh answers 401
//     UNAUTHENTICATED, the session ends (ReasonExpired) and the call
//     returns ErrUnauthenticated.
//   - 401 SESSION_REVOKED ends the session (ReasonRevoked, or the reason of
//     a session.revoked event received before) and returns
//     ErrSessionRevoked.
//   - 403 ACCOUNT_DISABLED and SERVICE_EXPIRED on a signed-in session make
//     it SessionBlocked and return that code; on Login they are only
//     returned.
//   - 403 DEVICE_DISABLED ends the session (ReasonDeviceDisabled) and
//     returns ErrDeviceDisabled; on Login it is only returned.
//   - 403 PASSWORD_CHANGE_REQUIRED makes the session
//     SessionPasswordChangeRequired and returns that code.
//   - 400 VALIDATION_FAILED, 401 INVALID_CREDENTIALS, 403
//     DEVICE_LIMIT_REACHED (with DeviceLimit), 429 RATE_LIMITED (with
//     RetryAfter), 503 SERVICE_UNAVAILABLE and 500 INTERNAL are returned
//     as they are.
//   - 404 NOT_FOUND, an unknown code or a malformed answer returns
//     ErrInternal with the server's status and code in Message.
//   - No answer (network, TLS, timeout) returns ErrServerUnreachable; on
//     a session (not while signed out) it also sets
//     Snapshot().Sync.Offline.
//
// Local argument errors (URL aside) answer ErrValidationFailed.
type ErrorCode string

func (c ErrorCode) Error() string { return string(c) }

const (
	// From the server (client-v1.yaml ErrorCode).
	ErrValidationFailed       ErrorCode = "VALIDATION_FAILED"
	ErrUnauthenticated        ErrorCode = "UNAUTHENTICATED"
	ErrInvalidCredentials     ErrorCode = "INVALID_CREDENTIALS"
	ErrSessionRevoked         ErrorCode = "SESSION_REVOKED"
	ErrAccountDisabled        ErrorCode = "ACCOUNT_DISABLED"
	ErrServiceExpired         ErrorCode = "SERVICE_EXPIRED"
	ErrDeviceLimitReached     ErrorCode = "DEVICE_LIMIT_REACHED"
	ErrDeviceDisabled         ErrorCode = "DEVICE_DISABLED"
	ErrPasswordChangeRequired ErrorCode = "PASSWORD_CHANGE_REQUIRED"
	ErrRateLimited            ErrorCode = "RATE_LIMITED"
	ErrServiceUnavailable     ErrorCode = "SERVICE_UNAVAILABLE"
	ErrInternal               ErrorCode = "INTERNAL"

	// The client's own.
	// ErrServerUnreachable: no answer from the server (network, TLS).
	ErrServerUnreachable ErrorCode = "SERVER_UNREACHABLE"
	// ErrServerUntrusted: the server's keys are not trusted (SetServer,
	// ConfirmServer first), or they failed their fingerprints.
	ErrServerUntrusted ErrorCode = "SERVER_UNTRUSTED"
	// ErrServerKeyChanged: the signing keys of a confirmed server changed.
	ErrServerKeyChanged ErrorCode = "SERVER_KEY_CHANGED"
	// ErrInvalidURL: a server URL breaks SetServer's rules.
	ErrInvalidURL ErrorCode = "INVALID_URL"
	// ErrRememberUnavailable: Remember without a working credential store.
	ErrRememberUnavailable ErrorCode = "REMEMBER_UNAVAILABLE"
	// ErrNotSignedIn: the call needs a session.
	ErrNotSignedIn ErrorCode = "NOT_SIGNED_IN"
	// ErrInvalidState: the call does not fit the current state (for
	// example SetServer while signed in, Connect while connecting).
	ErrInvalidState ErrorCode = "INVALID_STATE"
	// ErrConfigUnavailable: no valid configuration (none yet, lease ended).
	ErrConfigUnavailable ErrorCode = "CONFIG_UNAVAILABLE"
	// ErrConfigRejected: the fetched bundle was refused and the previous one
	// kept; Problem says why.
	ErrConfigRejected ErrorCode = "CONFIG_REJECTED"
	// ErrAllocationNotFound: the ID is not in the configuration.
	ErrAllocationNotFound ErrorCode = "ALLOCATION_NOT_FOUND"
	// ErrNotConnected: the call needs the kernel.
	ErrNotConnected ErrorCode = "NOT_CONNECTED"
	// ErrConnectFailed: Connect or a switch ended without connecting;
	// Problem says why (nil when cancelled by Disconnect).
	ErrConnectFailed ErrorCode = "CONNECT_FAILED"
	// ErrClosed: Close was called.
	ErrClosed ErrorCode = "CLOSED"
	// ErrHelperCancelled: the user cancelled the administrator's approval
	// for InstallHelper or UninstallHelper (M4b). Nothing changed.
	ErrHelperCancelled ErrorCode = "HELPER_CANCELLED"
	// ErrHelperFailed: installing, updating or removing the helper failed
	// (M4b); Snapshot().Helper.Problem says why.
	ErrHelperFailed ErrorCode = "HELPER_FAILED"
)

// Problem is a reason the interface shows (translated by Code) with a
// detail for logs and support.
type Problem struct {
	Code   ProblemCode
	Detail string // English, redacted; may be empty
}

// ProblemCode names a reason.
//
// A refused bundle is acknowledged to the server (client-v1 ackConfig) with
// error_code = the ProblemCode: status "rejected" for config_signature,
// config_unknown_key, config_wrong_owner, config_rollback and config_schema;
// "failed" for config_generate and config_kernel_reject. An applied bundle
// is acknowledged "applied", with the measured egress once known.
type ProblemCode string

const (
	// Configuration bundle refused (the previous one kept) or invalid.
	ProblemConfigSignature    ProblemCode = "config_signature"     // signature does not verify
	ProblemConfigUnknownKey   ProblemCode = "config_unknown_key"   // kid outside the pinned keys
	ProblemConfigWrongOwner   ProblemCode = "config_wrong_owner"   // user_id or device_id not this session's
	ProblemConfigRollback     ProblemCode = "config_rollback"      // version lower than the applied one
	ProblemConfigSchema       ProblemCode = "config_schema"        // unknown schema or malformed payload
	ProblemConfigGenerate     ProblemCode = "config_generate"      // no kernel configuration could be built from it
	ProblemConfigKernelReject ProblemCode = "config_kernel_reject" // mihomo -t or the reload refused it
	ProblemLeaseExpired       ProblemCode = "lease_expired"        // offline lease ended
	ProblemAllocationRevoked  ProblemCode = "allocation_revoked"   // the allocation in use left the bundle
	ProblemNoAllocations      ProblemCode = "no_allocations"       // the bundle has none

	// Connection.
	ProblemKernelIntegrity ProblemCode = "kernel_integrity" // kernel SHA-256 mismatch
	ProblemKernelStart     ProblemCode = "kernel_start"     // the kernel did not start or become ready
	ProblemKernelExited    ProblemCode = "kernel_exited"    // the kernel stopped unexpectedly
	ProblemNodeUnreachable ProblemCode = "node_unreachable" // no traffic passes through the node
	ProblemEgressUnknown   ProblemCode = "egress_unknown"   // the probe could not be read through the node
	ProblemEgressMismatch  ProblemCode = "egress_mismatch"  // measured egress differs from the allocation's IP

	// Server link.
	ProblemServerUnreachable ProblemCode = "server_unreachable"
	ProblemServerError       ProblemCode = "server_error"

	// Diagnostics.
	ProblemDNSNotProxied    ProblemCode = "dns_not_proxied"   // a test name was resolved outside the kernel (system proxy: outside its fake-ip; TUN: the kernel never saw it)
	ProblemIPv6Exposed      ProblemCode = "ipv6_exposed"      // IPv6 answers while the policy disables IPv6
	ProblemUnexpectedDirect ProblemCode = "unexpected_direct" // a DIRECT connection no expected rule explains
	ProblemDiagUnavailable  ProblemCode = "diag_unavailable"  // the check could not run (not connected, no probe)

	// System proxy (SystemProxyState).
	ProblemSystemProxyUnsupported ProblemCode = "system_proxy_unsupported" // platform or desktop not supported; Detail names it
	ProblemSystemProxySet         ProblemCode = "system_proxy_set"         // the system proxy could not be set
	ProblemSystemProxyRestore     ProblemCode = "system_proxy_restore"     // the recorded values could not be written back
	ProblemSystemProxyChanged     ProblemCode = "system_proxy_changed"     // someone else changed a value the core had set

	// Helper and TUN (HelperState, M4b).
	ProblemHelperUnavailable ProblemCode = "helper_unavailable" // TUN was chosen but the helper was not ready: connected with the system proxy
	ProblemHelperInstall     ProblemCode = "helper_install"     // installing or updating the helper failed; Detail says why
	ProblemHelperUninstall   ProblemCode = "helper_uninstall"   // removing the helper failed (the network could not be restored first)
	ProblemTUNFailed         ProblemCode = "tun_failed"         // the helper could not start the kernel with its TUN interface
)
