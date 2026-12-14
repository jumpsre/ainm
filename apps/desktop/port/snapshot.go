package port

import "time"

// Snapshot is the whole state the interface renders. Its slices and
// pointers may be shared with other snapshots and must not be modified.
type Snapshot struct {
	// Seq increases with every change of a field other than At.
	Seq uint64
	// At is the core's current time when the snapshot was taken:
	// max(Clock.Now(), the latest trusted time). The latest trusted time is
	// the latest of every applied bundle's issued_at and every time the core
	// has read from the Clock; it is kept in SQLite, written at least once a
	// minute and with every bundle. Setting the clock back therefore does
	// not move At back (the lease does not count down again until the clock
	// catches up; it never lengthens). Remaining times are computed against
	// At, not against the interface's clock.
	At time.Time

	// RememberAvailable says whether a session can be remembered (there is
	// a working system credential store).
	RememberAvailable bool

	Server      ServerState
	Session     SessionState
	Config      ConfigState
	Connection  ConnectionStatus
	Sync        SyncState
	Diagnostics DiagnosticsState

	// LocalProxy is the kernel's local mixed (HTTP and SOCKS5) port while
	// the kernel runs, for the copyable proxy environment variables (M3
	// decision 9); nil otherwise. The port is chosen at Connect and kept
	// through the kernel's restarts and reloads until the state leaves
	// connected and reconnecting.
	LocalProxy *LocalProxy

	// SystemProxy is the system proxy setting the core manages (M3c,
	// docs/plan/M3c-plan.md).
	SystemProxy SystemProxyState

	// ConnectionMode is the mode chosen with SetConnectionMode (M4b).
	// ActiveMode is the mode of the connection in place: "" when not
	// connected; ModeSystemProxy when ModeTUN was chosen but the helper
	// was not ready (ProblemHelperUnavailable in Helper.Problem).
	ConnectionMode ConnectionMode
	ActiveMode     ConnectionMode

	// Helper is the state of the helper system service (M4b).
	Helper HelperState
}

// ConnectionMode is how a connection reaches the kernel (M4b,
// docs/plan/M4b-plan.md 4.4).
type ConnectionMode string

const (
	// ModeSystemProxy: the kernel runs as the user; the system proxy points
	// at it (SystemProxyState).
	ModeSystemProxy ConnectionMode = "system_proxy"
	// ModeTUN: the helper runs the kernel with its TUN interface; the
	// traffic of every application of this user goes through it (other
	// local users' traffic does not). The system proxy is not set.
	ModeTUN ConnectionMode = "tun"
)

// HelperState is the helper system service as the core last saw it. The
// core asks the helper's Status when it starts, before each TUN
// connection, after InstallHelper and UninstallHelper, and when the helper
// stops answering.
type HelperState struct {
	State HelperStatus
	// Version is the installed helper's version when it answers; "" otherwise.
	Version string
	// Problem is ProblemHelperUnavailable (a TUN connection fell back to
	// the system proxy), ProblemHelperInstall or ProblemHelperUninstall
	// (the last attempt failed; cleared by the next successful one), or
	// ProblemTUNFailed (the helper could not start the kernel; the
	// connection failed and its status carries the same problem); nil
	// otherwise.
	Problem *Problem
}

// HelperStatus is the state of the helper system service.
type HelperStatus string

const (
	// HelperUnsupported: this platform has no helper yet (Windows until
	// M4d, macOS). ModeTUN cannot be used.
	HelperUnsupported HelperStatus = "unsupported"
	// HelperNotInstalled: there is no helper service.
	HelperNotInstalled HelperStatus = "not_installed"
	// HelperOutdated: the helper answers with a version or protocol other
	// than this build's; InstallHelper updates it.
	HelperOutdated HelperStatus = "outdated"
	// HelperReady: the helper answers with this build's version and serves
	// this user.
	HelperReady HelperStatus = "ready"
	// HelperUnavailable: the helper is installed but does not answer, or
	// refuses this user (another user registered it).
	HelperUnavailable HelperStatus = "unavailable"
)

// ServerState is the server in use and whether it is trusted.
type ServerState struct {
	BaseURL string // normalised (SetServer)
	BuiltIn bool   // BaseURL is the built-in one
	Trust   Trust
	// Trusted are the pinned keys (TrustTrusted); Pending the keys to show
	// for confirmation (TrustPending).
	Trusted []ServerKey
	Pending []ServerKey
}

// Trust is how far the server's keys are trusted.
type Trust string

const (
	// TrustUnknown: the keys of the URL could not be fetched, were refused,
	// or changed after they were confirmed (SetServer).
	TrustUnknown Trust = "unknown"
	// TrustPending: keys were fetched and wait for ConfirmServer.
	TrustPending Trust = "pending"
	// TrustTrusted: built-in or confirmed keys are pinned.
	TrustTrusted Trust = "trusted"
)

// SessionState is who is signed in.
type SessionState struct {
	Status SessionStatus
	// User and DeviceID are set while SessionSignedIn,
	// SessionPasswordChangeRequired or SessionBlocked.
	User     *User
	DeviceID string
	// Remembered says whether the session survives a restart.
	Remembered bool
	// Blocked is set with SessionBlocked: why the account cannot be used.
	Blocked *AccountBlock
	// Ended is set with SessionSignedOut when the session was ended by
	// something other than this client's own Logout (nil after a Logout and
	// at first start). It is kept until the next Login.
	Ended *SessionEnd
}

// SessionStatus is the session's state.
type SessionStatus string

const (
	SessionSignedOut              SessionStatus = "signed_out"
	SessionSignedIn               SessionStatus = "signed_in"
	SessionPasswordChangeRequired SessionStatus = "password_change_required"
	// SessionBlocked: the account was disabled or has expired, learnt from
	// account.disabled / account.expired or a 403 ACCOUNT_DISABLED /
	// SERVICE_EXPIRED on a signed-in session. It is signed out in every
	// respect except display: the kernel is stopped, and the tokens,
	// refresh token, cached configuration and kernel files are deleted
	// (the server has revoked the sessions); it is not restored after a
	// restart. User, DeviceID and Blocked are kept only for the full-page
	// state, which offers Logout and, from M3d, a diagnostic export. Calls
	// that need a session answer as they do while signed out
	// (ErrNotSignedIn; SetServer ErrInvalidState, as documented there);
	// Logout (no request) returns to SessionSignedOut, and Login is allowed.
	SessionBlocked SessionStatus = "blocked"
)

// User is the signed-in user: the latest GET /me answer, kept in SQLite
// for a remembered session so that it can be shown while offline.
type User struct {
	ID                 string
	Username           string
	DisplayName        string
	Email              *string
	ExpiresAt          *time.Time
	MustChangePassword bool
	DeviceLimit        int
	DeviceCount        int
	DeviceName         string
}

// AccountBlock says why the account cannot be used.
type AccountBlock struct {
	Kind BlockKind
	// Reason is the admin's disable reason from account.disabled
	// (BlockDisabled); nil when none was recorded or the client learnt of
	// it from a 403.
	Reason *string
	// ExpiredAt is account.expired's expired_at, else User.ExpiresAt
	// (BlockExpired); nil when unknown.
	ExpiredAt *time.Time
}

// BlockKind is why an account is blocked.
type BlockKind string

const (
	BlockDisabled BlockKind = "disabled"
	BlockExpired  BlockKind = "expired"
)

// SessionEnd says why a session ended without this client's Logout.
type SessionEnd struct {
	Reason EndReason
	At     time.Time
}

// EndReason is why a session ended.
type EndReason string

const (
	// From session.revoked's reason (client-v1). ReasonLogout here means a
	// logout of this session by another client of it.
	ReasonLogout          EndReason = "logout"
	ReasonPasswordChanged EndReason = "password_changed"
	ReasonAdmin           EndReason = "admin"
	ReasonDeviceRebound   EndReason = "device_rebound"
	ReasonDeviceDisabled  EndReason = "device_disabled"
	ReasonDeviceUnbound   EndReason = "device_unbound"
	ReasonReuseDetected   EndReason = "reuse_detected"
	// ReasonRevoked: 401 SESSION_REVOKED without the event (it was sent
	// while the stream was closed). A 403 DEVICE_DISABLED answer gives
	// ReasonDeviceDisabled: the server does not tell unbound apart.
	ReasonRevoked EndReason = "revoked"
	// ReasonExpired: the server no longer accepts the refresh token
	// (client-v1 refresh answering 401 UNAUTHENTICATED, or PROOF_INVALID
	// twice; see ErrorCode).
	ReasonExpired EndReason = "expired"
)

// ConfigState is the configuration in use.
type ConfigState struct {
	// Version is the applied bundle's version; 0 when there is none.
	Version        int64
	IssuedAt       time.Time
	LeaseExpiresAt time.Time
	// Valid is true when there is an applied bundle whose lease has not
	// ended against Snapshot.At. When Valid is false and Version > 0,
	// Invalid is ProblemLeaseExpired. When the first bundle of a session is
	// refused (no older one to keep), Valid is false, Version is 0 and
	// Invalid is that bundle's problem. Revoking an allocation never makes
	// the configuration invalid, and a bundle without allocations is valid.
	Valid   bool
	Invalid *Problem
	// Mode and IPv6 are the policy's.
	Mode string // rule, global or direct
	IPv6 bool
	// Allocations are the bundle's, in its order. Every one is the user's
	// own (dedicated); see SelectAllocation.
	Allocations []Allocation
	// Selected is the allocation chosen for use ("" when none). It is kept
	// per user across restarts, and cleared when it leaves the bundle.
	Selected string
	// Rejected is the latest bundle that was refused while the previous
	// one stayed in use; nil when the latest fetch was applied.
	Rejected *RejectedConfig
}

// Allocation is one IP the user may use.
type Allocation struct {
	ID        string
	Label     string
	IsDefault bool
	ExpiresAt *time.Time
	IP        IPInfo
	Node      NodeInfo
	// Delay is the latest MeasureDelay result; nil when none.
	Delay *Delay
}

// IPInfo describes the expected egress IP, as client-v1 BundleAllocation.ip.
type IPInfo struct {
	Address string
	Version int // 4 or 6
	Country *string
	Region  *string
	City    *string
	ASN     *int
	ISP     *string
	Type    string // residential, datacenter, mobile or other
}

// NodeInfo describes the node behind an allocation, without secrets.
type NodeInfo struct {
	ID       string
	Name     string
	Protocol string // vless, vmess, trojan, shadowsocks, socks5 or http
	Network  string // tcp, ws or grpc, after client-v1's defaults
	Security string // none, tls or reality, after client-v1's defaults
}

// Delay is a delay measurement.
type Delay struct {
	Value time.Duration // 0 when !OK
	OK    bool
	At    time.Time
}

// RejectedConfig is a bundle that was refused.
type RejectedConfig struct {
	Version int64 // 0 when it could not be read
	Problem Problem
	At      time.Time
}

// ConnectionStatus is the connection state machine (docs/design/10-ui-ux.md
// section 3.3; docs/architecture/04-mihomo-integration.md section 5).
//
// Transitions (the kernel runs only in connecting, connected, reconnecting
// and disconnecting):
//   - disconnected, failed, config_invalid → connecting: Connect.
//   - connecting → connected (Connect's steps done), failed (a step
//     failed), disconnected (cancelled).
//   - connected → reconnecting: the kernel exited, or two requests in a
//     row through the node to the probe host (one every 30 seconds) failed
//     (ProblemKernelExited, ProblemNodeUnreachable). The kernel is
//     restarted with the same allocation and configuration after each
//     delay of the policy's reconnect.backoff_seconds (the last one
//     repeats).
//   - reconnecting → connected (traffic passes again), failed (more than
//     reconnect.max_attempts attempts; the kernel is stopped).
//   - connected, reconnecting → disconnecting → disconnected: Disconnect.
//   - failed, config_invalid → disconnected: Disconnect; config_invalid
//     also by SelectAllocation (with a valid configuration) and when a
//     bundle is applied that makes the configuration valid again
//     (RefreshConfig or synchronisation).
//   - any state → config_invalid: the configuration becomes invalid
//     (ProblemLeaseExpired, or a refused first bundle), or the allocation
//     in use or Selected leaves the bundle (ProblemAllocationRevoked). The
//     kernel is stopped, its file deleted, Selected cleared and Problem set.
//     A disconnected client with no Selected allocation enters it only when
//     the configuration becomes invalid.
//   - Signing out, SessionBlocked and Close stop the kernel and end in
//     disconnected.
//
// A bundle refused while an older one is applied does not enter
// config_invalid (the older one stays in use); this narrows
// docs/architecture/04-mihomo-integration.md section 5.
//
// Reconnecting never switches to another allocation. StateBlocked needs
// strict mode (M4); the M3 core never enters it.
//
// Heartbeats (client-v1 heartbeat) send State as it is, except
// StateDisconnecting, sent as "disconnected". The contract's "offline" is
// never sent: no heartbeat can be sent offline.
type ConnectionStatus struct {
	State ConnectionState
	// Step is the current step while StateConnecting.
	Step ConnectStep
	// AllocationID is the allocation in use (connected, reconnecting) or
	// being connected; "" otherwise.
	AllocationID string
	Since        time.Time
	// Attempt and MaxAttempts count reconnects while StateReconnecting.
	Attempt     int
	MaxAttempts int
	// Problem says why for StateFailed, StateReconnecting, StateBlocked and
	// StateConfigInvalid; nil otherwise.
	Problem *Problem
	// Egress is the latest egress measured through the kernel for
	// AllocationID; nil when none.
	Egress *Egress
}

// ConnectionState is one of the eight connection states. The values other
// than StateDisconnecting are client-v1's ConnectionState.
type ConnectionState string

const (
	StateDisconnected  ConnectionState = "disconnected"
	StateConnecting    ConnectionState = "connecting"
	StateConnected     ConnectionState = "connected"
	StateDisconnecting ConnectionState = "disconnecting"
	StateReconnecting  ConnectionState = "reconnecting"
	StateFailed        ConnectionState = "failed"
	StateBlocked       ConnectionState = "blocked" // M4 (strict mode)
	StateConfigInvalid ConnectionState = "config_invalid"
)

// ConnectStep is a step of StateConnecting (Connect), in this order.
type ConnectStep string

const (
	StepValidateConfig ConnectStep = "validate_config"
	StepStartKernel    ConnectStep = "start_kernel"
	StepEstablish      ConnectStep = "establish"
	StepVerifyEgress   ConnectStep = "verify_egress"
)

// Egress is an egress measurement through the kernel.
type Egress struct {
	IP       string // as the probe answered
	Expected string // the allocation's IP address
	Matches  bool
	At       time.Time
}

// SyncState is the link to the server.
type SyncState struct {
	// Offline is true when the latest request to the server could not
	// reach it (ProblemServerUnreachable); false before any request and
	// while signed out.
	Offline bool
	// LastSync is the time of the last 200 (applied or refused) or 304 from
	// GET /config; zero when never. It is kept across restarts with the
	// session.
	LastSync time.Time
	Channel  SyncChannel
	// Problem is the latest failure to reach the server or of its answer
	// (ProblemServerUnreachable, ProblemServerError); nil when the latest
	// request succeeded.
	Problem *Problem
}

// SyncChannel is how changes reach the client.
type SyncChannel string

const (
	ChannelNone    SyncChannel = "none" // signed out, blocked, or not started
	ChannelEvents  SyncChannel = "events"
	ChannelPolling SyncChannel = "polling"
)

// DiagnosticsState holds the latest checks.
type DiagnosticsState struct {
	Running bool
	Verdict Verdict
	// CheckedAt is when the latest run finished; ExpiresAt when its
	// results stop counting (CheckedAt plus the policy's
	// diagnostics.ttl_seconds). Zero when none.
	CheckedAt time.Time
	ExpiresAt time.Time
	// Items are the checks in this order: egress, dns, ipv6, direct,
	// webrtc, timezone. When ExpiresAt <= Snapshot.At, the items keep
	// Observed, Source and CheckedAt but their Status is DiagUnknown
	// (DiagComingSoon excepted).
	Items []DiagItem
}

// Verdict is the overall protection conclusion. Items with DiagComingSoon
// are ignored even when Critical.
type Verdict string

const (
	// VerdictUnknown: no results, or the latest run has expired against
	// Snapshot.At.
	VerdictUnknown Verdict = "unknown"
	// VerdictDanger: a critical check failed.
	VerdictDanger Verdict = "danger"
	// VerdictWarning: otherwise, a critical check is DiagUnknown or a
	// non-critical check failed.
	VerdictWarning Verdict = "warning"
	// VerdictSafe: otherwise (every critical check passed).
	VerdictSafe Verdict = "safe"
)

// DiagItem is one check.
type DiagItem struct {
	Kind     DiagKind
	Status   DiagStatus
	Critical bool // listed in the policy's diagnostics.critical
	Expected string
	Observed string
	// Source names where the result comes from (for example the probe URL
	// or "kernel").
	Source    string
	CheckedAt time.Time
	Problem   *Problem
}

// DiagKind is a kind of check.
type DiagKind string

const (
	DiagEgress   DiagKind = "egress"
	DiagDNS      DiagKind = "dns"
	DiagIPv6     DiagKind = "ipv6"
	DiagDirect   DiagKind = "direct"
	DiagWebRTC   DiagKind = "webrtc"
	DiagTimezone DiagKind = "timezone"
)

// DiagStatus is a check's result.
type DiagStatus string

const (
	DiagPass DiagStatus = "pass"
	DiagFail DiagStatus = "fail"
	// DiagUnknown: not run, expired, or could not be determined (Problem
	// says why).
	DiagUnknown DiagStatus = "unknown"
	// DiagComingSoon: not available in this version (WebRTC and time zone
	// in M3); never counted in the verdict.
	DiagComingSoon DiagStatus = "coming_soon"
)

// LocalProxy is the kernel's local port.
type LocalProxy struct {
	Host string // 127.0.0.1
	Port int
}

// SystemProxyState is the system proxy setting (docs/plan/M3c-plan.md
// sections 2 and 4, which also give each platform's exact values and
// exception list).
//
// The core manages the system proxy only when Options.ManageSystemProxy
// is true. Otherwise the core never sets the system proxy and Status is
// SystemProxyOff, except that New still restores records an earlier run
// left (below) and reports their outcome (SystemProxyFailed or
// SystemProxyChanged until the next New); it then retries failed records
// only in New, and never shows SystemProxyUnsupported.
//
// When: while the state is StateConnected or StateReconnecting and Enabled
// is true, the system proxy points at LocalProxy: HTTP, HTTPS and SOCKS all
// at 127.0.0.1:<port>, automatic configuration (PAC, auto-detection)
// switched off, with the platform's fixed exceptions plus the
// control_plane.api_hosts of the bundle in use when it was set (a later
// bundle does not rewrite them; the kernel sends those hosts DIRECT
// anyway). It is set when the state first becomes StateConnected, kept
// while reconnecting (the port does not change) and through
// SelectAllocation, and restored whenever the state leaves both connected
// and reconnecting, whatever the cause (Disconnect, Close, Logout,
// StateFailed, StateConfigInvalid, the session ending, being revoked or
// blocked, and the like).
//
// Order: Connect returns, and a snapshot first shows StateConnected, only
// after the system proxy has been set or has failed. An attempt cancelled
// (ctx or Disconnect) while setting restores what it changed before
// Connect returns. When the state leaves connected and reconnecting, the
// system proxy is restored before the kernel stops; Disconnect and Close
// return only after the restore has finished (Disconnect finishes it even
// when its ctx is cancelled). For transitions the core makes on its own, a
// snapshot shows the new Status only after the system was written. Every
// set and restore reads back each value it wrote; a difference is a
// failure. Each platform command has a time limit; a timeout is a failure.
// Snapshot never waits for these commands.
//
// Where it is set (in the platform's terms):
//   - Linux, decided once in New from XDG_CURRENT_DESKTOP: supported when
//     one of its colon-separated elements equals GNOME or KDE (ignoring
//     case); GNOME first when both. GNOME: the user's
//     org.gnome.system.proxy settings. KDE: the user's kioslaverc proxy
//     settings (KDE is told to read them again; a failure to tell it is
//     logged, not a failure);
//   - Windows: the current user's WinINet settings, and the system is told
//     they changed;
//   - macOS: every network service enabled at set time, with networksetup,
//     without sudo (an administrator account; another account may be
//     refused and gets SystemProxyFailed).
//
// Other Linux desktops are SystemProxyUnsupported from New on, whatever
// Enabled and the connection state: the core changes nothing there. A
// macOS service whose current proxy uses authentication is left alone and
// logged (its credentials are not recorded, so it could not be restored);
// if every enabled service is like that, it is SystemProxyFailed. On
// GNOME a missing gsettings or schema, and on KDE a locked ([$i]) setting,
// is SystemProxyFailed with ProblemSystemProxySet when setting.
//
// Records: before changing anything the core stores, in system_changes,
// a record of exactly the settings it is about to write (never
// authentication fields): their previous values (a value that was unset
// is recorded as unset and restored by removing it) and the values the
// core will write, one record per setting group (GNOME, KDE, WinINet) or
// macOS network service, each naming its platform backend. Records and
// their values are not written to logs.
//
// Ownership: a record is still the core's own when each of its values
// equals either the value the core writes or the recorded previous value
// (a write or restore interrupted part-way leaves such a mix). A value
// equal to neither means someone else changed it.
//
// Restoring: a record the core still owns is restored by writing the
// previous value of each key that holds the written value (one that
// already holds its previous value is left); a record whose values all
// hold their previous values is simply deleted. A record that is not the
// core's own is left as it is, its row is deleted and the state becomes
// SystemProxyChanged (decision 4). On macOS, where networksetup cannot
// clear a proxy's host and port, a protocol that was disabled with no
// host is restored by disabling it, and its host and port are compared
// neither for ownership nor in the read-back. A recorded macOS service
// that no longer exists is skipped and logged. A
// record whose restore fails is kept: it is retried at the next restore
// (Disconnect, Close, SetSystemProxyEnabled, the next New).
// SystemProxyFailed with ProblemSystemProxyRestore lasts until a retry
// succeeds. Close never deletes a record that was not restored. A later
// set first reads the current values: if the kept record is still the
// core's own, it reuses the record (its previous values are still the
// ones to restore); otherwise the record is dropped as changed (logged)
// and the current values are recorded.
//
// After an unclean exit New restores the records it finds, once it holds
// the DataDir lock and has opened its store and before any other work
// (kernel recovery included), with the backend each record names
// (whatever the current desktop and ManageSystemProxy). A failure does not fail New: it is reported here
// (SystemProxyFailed with ProblemSystemProxyRestore, or SystemProxyChanged)
// and the record is kept. The records belong to the DataDir; another
// DataDir of the same system user does not see them.
//
// Checking: while SystemProxyApplied the core reads its values back at
// least every 30 seconds of real time (not Clock), and before every
// restore. A read that fails is logged and is not a change. A record that
// is no longer the core's own is handled as in Restoring; the records still owned keep being
// checked and are restored as usual.
//
// Status, when records differ: SystemProxyFailed before
// SystemProxyChanged before SystemProxyApplied; Address stays set while
// any record is applied.
//
// A failure to set does not fail the connection: the kernel and LocalProxy
// keep working, Enabled is unchanged and the state is SystemProxyFailed
// with ProblemSystemProxySet, after the core has restored whatever part it
// had changed (if that restore fails: ProblemSystemProxyRestore, record
// kept). A failed set is not retried until the next Connect or
// SetSystemProxyEnabled(true); it becomes SystemProxyOff when the state
// leaves connected and reconnecting.
type SystemProxyState struct {
	// Enabled is the preference "set the system proxy when connected"
	// (SetSystemProxyEnabled), one per installation (DataDir). It is true
	// until set otherwise and kept across restarts.
	Enabled bool
	Status  SystemProxyStatus
	// Address is "127.0.0.1:<port>" while SystemProxyApplied; "" otherwise.
	Address string
	// Problem is set with SystemProxyUnsupported, SystemProxyFailed and
	// SystemProxyChanged; nil otherwise.
	Problem *Problem
}

// SystemProxyStatus is the state of the system proxy setting.
type SystemProxyStatus string

const (
	// SystemProxyOff: the core has nothing set (not connected, Enabled
	// false, ManageSystemProxy false, or restored).
	SystemProxyOff SystemProxyStatus = "off"
	// SystemProxyApplied: the system proxy points at LocalProxy.
	SystemProxyApplied SystemProxyStatus = "applied"
	// SystemProxyUnsupported: this platform or desktop is not supported
	// (ProblemSystemProxyUnsupported, Detail names the desktop).
	SystemProxyUnsupported SystemProxyStatus = "unsupported"
	// SystemProxyFailed: setting (ProblemSystemProxySet) or restoring
	// (ProblemSystemProxyRestore) failed.
	SystemProxyFailed SystemProxyStatus = "failed"
	// SystemProxyChanged: someone else changed a value the core had set
	// (ProblemSystemProxyChanged). The core does not take it back on its
	// own and does not restore that record. It lasts until the next set
	// (the next Connect or SetSystemProxyEnabled(true)).
	SystemProxyChanged SystemProxyStatus = "changed"
)

// TrafficSample is one reading of the kernel's rates, in bytes per second.
type TrafficSample struct {
	At       time.Time
	Upload   int64
	Download int64
}

// Connection is one of the kernel's active connections.
type Connection struct {
	ID          string
	Network     string // tcp or udp
	Host        string // destination host name, "" when the client gave an IP
	Destination string // destination IP, "" when not resolved locally
	Port        int
	Chain       []string // outbound chain, as the kernel reports it
	Rule        string
	RulePayload string
	Upload      int64
	Download    int64
	Start       time.Time
	// Unexpected marks a DIRECT connection that no expected rule explains
	// (docs/plan/M3b-plan.md section 3.2).
	Unexpected bool
}

// LogQuery selects stored log entries.
type LogQuery struct {
	// Kind selects one log; "" selects all of them.
	Kind LogKind
	// Before limits the entries to those strictly older; zero for none.
	Before time.Time
	// Limit is 1 to 1000; 0 means 200.
	Limit int
}

// LogKind is one of the client's logs.
type LogKind string

const (
	LogConnection LogKind = "connection" // connection state, kernel
	LogDiagnostic LogKind = "diagnostic"
	LogApp        LogKind = "app" // session, sync, everything else
)

// LogEntry is one stored, redacted log entry.
type LogEntry struct {
	At      time.Time
	Kind    LogKind
	Level   string // debug, info, warning or error
	Message string
}
