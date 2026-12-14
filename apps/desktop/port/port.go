// Package port is the boundary between the desktop interface and the client
// core. The interface (apps/desktop) only renders a Snapshot and calls Core;
// everything else lives behind Core, which packages/clientcore implements:
//
//	core, err := clientcore.New(port.Options{...})
//
// This package was frozen for M3b (docs/plan/M3b-plan.md); M3c added the
// system proxy (SystemProxyState, SetSystemProxyEnabled and the
// system_proxy problems, docs/plan/M3c-plan.md). It depends on the
// standard library only: not on MyGo and not on the core. Later stages
// extend it by adding methods, fields and constants, not by changing what
// is here.
//
// The core talks to the server through client-v1.yaml (1.0.0-m3a). Where
// this package and that contract use the same name or value (error codes,
// connection states, session.revoked reasons), they mean the same thing.
//
// Calls may block on the network or on the kernel; the interface makes them
// from a background goroutine and renders the result from the next Snapshot.
// Every method is safe for concurrent use. Errors returned by Core methods
// are *Error (errors.As), except context cancellation, which is returned as
// ctx.Err(). errors.Is(err, port.ErrClosed) and the like match by code.
package port

import (
	"context"
	"time"
)

// Core is everything the interface can ask of the client core.
type Core interface {
	// Snapshot returns the current state. It never blocks on the network
	// or the kernel. After Close it returns the last state.
	Snapshot() Snapshot

	// Subscribe returns a channel that receives a value after the snapshot
	// changes (Seq), and when a deadline passes that changes what the
	// snapshot means (the lease's end, the diagnostics' expiry).
	// Notifications are coalesced: the channel has a buffer of 1, never
	// blocks the core and gets no initial value, so the receiver reads
	// Snapshot again after each receive. cancel stops the notifications and
	// closes the channel; it may be called more than once. After Close,
	// Subscribe returns a closed channel.
	Subscribe() (changes <-chan struct{}, cancel func())

	// SetServer selects the server by its base URL. Only while
	// SessionSignedOut (ErrInvalidState otherwise).
	//
	// URL rules: scheme and host, an optional port, and no path other than
	// "/", no query, user information or fragment (ErrInvalidURL). HTTPS is
	// required, except for hosts in 127.0.0.0/8, ::1 and localhost. URLs
	// are stored and compared after normalisation: lowercase scheme and
	// host, the default port (443 for https, 80 for http) removed, no
	// trailing "/". Snapshot().Server.BaseURL is the normalised form. The
	// core calls the client API at BaseURL + "/client/v1" (for example
	// BaseURL/client/v1/signing-keys).
	//
	// Trust (M3 decision 7):
	//   - The built-in URL (Options.Server) is trusted with the built-in
	//     keys, without any request.
	//   - For another URL the core fetches GET /signing-keys and refuses
	//     keys whose fingerprint is not SHA-256 of the public key
	//     (ErrServerUntrusted, Trust TrustUnknown).
	//   - If keys were confirmed for this URL before: when every fetched
	//     key is pinned, the server is trusted (pinned keys no longer listed
	//     are dropped); when any fetched key is not pinned, it answers
	//     ErrServerKeyChanged and Trust becomes TrustUnknown. Changed keys
	//     are refused, never offered for confirmation again; the user goes
	//     back to the built-in server or an administrator investigates.
	//   - Otherwise Trust becomes TrustPending with the fetched keys in
	//     Server.Pending, until ConfirmServer.
	//   - If the fetch fails, BaseURL is still the new URL, with
	//     TrustUnknown, and the call returns the failure
	//     (ErrServerUnreachable or a server code); calling SetServer again
	//     retries.
	//
	// The selected URL, and keys once confirmed (per URL), are kept across
	// restarts. Signing keys are fetched only in SetServer. Nothing but
	// SetServer and ConfirmServer may use a server that is not
	// TrustTrusted (ErrServerUntrusted).
	SetServer(ctx context.Context, baseURL string) error

	// ConfirmServer trusts exactly the pending keys, given by fingerprint
	// (all of them, in any order); any other set, or no TrustPending,
	// answers ErrInvalidState. The confirmed keys are pinned for this URL:
	// a configuration bundle whose kid is not pinned is refused
	// (ProblemConfigUnknownKey). It makes no request.
	ConfirmServer(ctx context.Context, fingerprints []string) error

	// Login signs in with a username or email and a password, and registers
	// this installation as a device (client-v1 login). Allowed only while
	// SessionSignedOut or SessionBlocked (ErrInvalidState otherwise), with a
	// trusted server (ErrServerUntrusted). An empty login or password
	// answers ErrValidationFailed without a request. Remember keeps the
	// session across restarts; it requires RememberAvailable
	// (ErrRememberUnavailable otherwise).
	//
	// It returns after the login and GET /me have succeeded. The session
	// is then SessionSignedIn, and the configuration is fetched in the
	// background (watch Snapshot().Config), or SessionPasswordChangeRequired
	// and nothing is fetched until ChangePassword. Refusals come back as the
	// ErrorCode documentation describes (ErrInvalidCredentials,
	// ErrDeviceLimitReached with DeviceLimit, ErrRateLimited with
	// RetryAfter, ErrAccountDisabled, ErrServiceExpired, ErrDeviceDisabled,
	// ErrServerUnreachable). A refused Login leaves the session as it was;
	// in particular ErrAccountDisabled and ErrServiceExpired do not make it
	// SessionBlocked (the form shows the code).
	Login(ctx context.Context, req LoginRequest) error

	// ChangePassword changes the signed-in user's password (client-v1
	// changePassword). It needs SessionSignedIn or
	// SessionPasswordChangeRequired (ErrNotSignedIn otherwise). A next
	// shorter than 12 characters answers ErrValidationFailed without a
	// request; the server refuses a common password or one equal to
	// current with ErrValidationFailed, and a wrong current with
	// ErrInvalidCredentials, keeping the session. On success the status is
	// SessionSignedIn and synchronisation starts.
	ChangePassword(ctx context.Context, current, next string) error

	// Logout ends the session: it disconnects, tells the server (best
	// effort; a failure to reach it does not keep the user signed in), and
	// deletes the session's tokens, cached configuration, User and kernel
	// files. The status becomes SessionSignedOut with Ended nil. Signed out,
	// it does nothing and returns nil; in SessionBlocked it makes no request.
	Logout(ctx context.Context) error

	// Connect starts using the network with the given allocation ("" selects
	// Config.Selected, else the bundle's default, else its first). It needs
	// SessionSignedIn (ErrNotSignedIn) and a valid configuration
	// (ErrConfigUnavailable); an ID not in the bundle answers
	// ErrAllocationNotFound, and a bundle without allocations
	// ErrConnectFailed with ProblemNoAllocations (the state does not change).
	// It is allowed from StateDisconnected, StateFailed and
	// StateConfigInvalid; while connecting, reconnecting or disconnecting it
	// answers ErrInvalidState, and while connected it answers nil when id is
	// the allocation in use ("" included) and ErrInvalidState otherwise (use
	// SelectAllocation). The allocation becomes Config.Selected.
	//
	// Steps (ConnectStep, in order):
	//   - validate_config: lease, allocation, kernel configuration and -t
	//     (ProblemLeaseExpired, ProblemConfigGenerate, ProblemConfigKernelReject);
	//   - start_kernel: SHA-256 of Options.Kernel, start, ready on /version
	//     (ProblemKernelIntegrity, ProblemKernelStart);
	//   - establish: a TCP connection through the kernel's local port to the
	//     probe host on port 443 within 10 seconds (ProblemNodeUnreachable);
	//   - verify_egress: GET egress_url through the kernel.
	// A failure in the first three steps stops the kernel and ends in
	// StateFailed with that Problem (ProblemLeaseExpired ends in
	// StateConfigInvalid, as the transitions say); Connect returns
	// ErrConnectFailed with it. verify_egress never fails the attempt: the state becomes
	// StateConnected with Egress set (Matches false on a mismatch), or with
	// Egress nil and the diagnostics' egress item DiagUnknown
	// (ProblemEgressUnknown) when the probe cannot be read. egress_url
	// comes from GET /probe/config; the core keeps the latest answer with
	// the session for use while offline. After StateConnected the core runs
	// the diagnostics once.
	//
	// It returns nil at StateConnected. An attempt cancelled by ctx
	// returns ctx.Err(); one cancelled by Disconnect returns
	// ErrConnectFailed with Problem nil; both end in StateDisconnected.
	Connect(ctx context.Context, allocationID string) error

	// Disconnect stops using the network: it ends the kernel and deletes
	// its configuration file, through StateDisconnecting, and returns at
	// StateDisconnected. From StateConnecting it cancels the attempt, which
	// ends in StateDisconnected without StateDisconnecting. From StateFailed
	// or StateConfigInvalid it only moves to StateDisconnected.
	// Disconnected, it does nothing. It stops reconnecting.
	Disconnect(ctx context.Context) error

	// SelectAllocation chooses the allocation to use (Config.Selected; an
	// ID not in the bundle answers ErrAllocationNotFound). It needs
	// SessionSignedIn (ErrNotSignedIn). Every allocation
	// in a bundle is the user's own (client-v1 has no shared IPs), so every
	// one is dedicated: the interface confirms every switch, showing the
	// target's IPInfo, NodeInfo.Protocol and ExpiresAt (M3 decision 2). The
	// core never switches on its own.
	//
	// Disconnected, failed or config_invalid (with a valid configuration):
	// it records the choice; from StateConfigInvalid the state becomes
	// StateDisconnected. Connected: it switches the kernel in place; the
	// state stays StateConnected, AllocationID changes, Egress is nil until
	// verified again (as in Connect's verify_egress) and the diagnostics run
	// again; if the kernel refuses, the previous allocation stays and the
	// call returns ErrConnectFailed with the Problem. While connecting,
	// reconnecting or disconnecting it answers ErrInvalidState.
	SelectAllocation(ctx context.Context, allocationID string) error

	// RefreshConfig fetches the configuration now, without If-None-Match,
	// which also renews the offline lease, and returns once the answer is
	// applied or refused. It needs SessionSignedIn (ErrNotSignedIn). A
	// refused bundle returns ErrConfigRejected with the Problem (also in
	// Snapshot().Config.Rejected) and keeps the previous one; other failures
	// follow the ErrorCode documentation. When an applied bundle makes the
	// configuration valid again (after ProblemLeaseExpired or a refused
	// first bundle), StateConfigInvalid becomes StateDisconnected, as it
	// does when synchronisation applies one.
	RefreshConfig(ctx context.Context) error

	// RunDiagnostics runs every check now and returns when they are done;
	// a call while a run is in progress waits for that run. Without a
	// kernel the items become DiagUnknown with ProblemDiagUnavailable and it
	// returns nil. Results are in Snapshot().Diagnostics.
	RunDiagnostics(ctx context.Context) error

	// Traffic streams the kernel's rates, about once a second, until ctx
	// ends or the kernel stops (the channel is then closed). Samples are
	// dropped while the receiver is not ready. It needs the kernel
	// (ErrNotConnected).
	Traffic(ctx context.Context) (<-chan TrafficSample, error)

	// Connections lists the kernel's active connections (ErrNotConnected
	// without a kernel).
	Connections(ctx context.Context) ([]Connection, error)

	// CloseConnections closes all of the kernel's active connections
	// (ErrNotConnected without a kernel).
	CloseConnections(ctx context.Context) error

	// MeasureDelay measures GET of egress_url through one allocation's node,
	// with a 5 second limit (ErrNotConnected without a kernel,
	// ErrAllocationNotFound for an unknown ID). A timeout or refusal is not
	// an error: it returns 0, nil. The result is also kept in the snapshot's
	// Allocation.Delay.
	MeasureDelay(ctx context.Context, allocationID string) (time.Duration, error)

	// Logs reads the client's stored logs, newest first. Entries are
	// redacted before they are stored. A query outside LogQuery's rules
	// answers ErrValidationFailed.
	Logs(ctx context.Context, query LogQuery) ([]LogEntry, error)

	// Preference reads an interface preference (language, theme and the
	// like) stored by the core; ok is false when it was never set, and
	// after Close.
	Preference(key string) (value string, ok bool)

	// SetPreference stores an interface preference. Keys are 1 to 64
	// characters of [a-z0-9_.]; values at most 4096 bytes
	// (ErrValidationFailed otherwise).
	SetPreference(key, value string) error

	// SetSystemProxyEnabled stores the preference "set the system proxy
	// when connected" (Snapshot().SystemProxy.Enabled; true until set
	// otherwise; one per installation) and applies it as SystemProxyState
	// describes. It is allowed in every session state.
	//   - Connected or reconnecting: true sets the system proxy now, also
	//     when it is SystemProxyFailed or SystemProxyChanged (the user's
	//     explicit choice takes it back; records as SystemProxyState
	//     says); false restores it now.
	//   - Connecting: the value stored when the state becomes connected
	//     applies. Disconnecting or not connected: it is only stored, and
	//     false also retries restoring records whose restore failed (with
	//     ManageSystemProxy true).
	// It returns once stored and applied; a failure to set or restore is
	// reported in Snapshot().SystemProxy, not as an error. On an
	// unsupported platform, or with Options.ManageSystemProxy false, the
	// preference is only stored. ErrClosed after Close.
	SetSystemProxyEnabled(ctx context.Context, enabled bool) error

	// SetConnectionMode chooses how the next connection reaches the kernel
	// (docs/plan/M4b-plan.md 4.4): ModeSystemProxy (the kernel runs as the
	// user and the system proxy points at it, as before M4b) or ModeTUN
	// (the helper runs the kernel with a TUN interface). The choice is
	// stored per installation and kept across restarts; it starts as
	// ModeSystemProxy.
	//   - Not connected: it is only stored.
	//   - Connecting, connected or reconnecting with another mode: the core
	//     disconnects completely, then connects again to the same
	//     allocation with the new mode (M4 decision 5). It returns once the
	//     new connection is up or has failed; a failure is reported in the
	//     snapshot as for Connect, not as an error.
	// ModeTUN needs Snapshot().Helper.State HelperReady when connecting;
	// otherwise the connection uses ModeSystemProxy, Snapshot().ActiveMode
	// says so, and Helper.Problem is ProblemHelperUnavailable (the stored
	// choice stays ModeTUN). When the helper is ready but cannot start the
	// kernel (StartCore fails) there is no fallback: the connection fails
	// as for Connect, with ProblemTUNFailed both as the connection's
	// problem and in Helper.Problem, so that the
	// user's explicit choice is never silently replaced by a weaker one.
	// With Options.Helper zero (HelperUnsupported) ModeTUN gets
	// INVALID_STATE. ErrClosed after Close.
	SetConnectionMode(ctx context.Context, mode ConnectionMode) error

	// InstallHelper installs the helper system service, or updates it when
	// Snapshot().Helper.State is HelperOutdated, after the system asks the
	// user for an administrator's approval (pkexec on Linux). It returns
	// once the helper answers Status with this build's version, and
	// Snapshot().Helper is then HelperReady. If the user cancels the
	// approval it returns ErrHelperCancelled and changes nothing; any other
	// failure returns HELPER_FAILED and sets ProblemHelperInstall on
	// Snapshot().Helper. INVALID_STATE where Helper.State is
	// HelperUnsupported. ErrClosed after Close.
	InstallHelper(ctx context.Context) error

	// UninstallHelper removes the helper after the same approval. While a
	// TUN connection is up it disconnects first. The helper restores the
	// network before removing anything; when that fails nothing is removed,
	// it returns HELPER_FAILED and sets ProblemHelperUninstall (M4 decision
	// 4). ErrHelperCancelled when the user cancels. Afterwards Helper.State
	// is HelperNotInstalled. INVALID_STATE where it is HelperUnsupported.
	// ErrClosed after Close.
	UninstallHelper(ctx context.Context) error

	// Close disconnects, stops background work and releases the data
	// directory. A remembered session is kept for the next start; the
	// tokens and cached configuration of a session that was not
	// remembered are deleted. Other methods answer ErrClosed afterwards
	// (Snapshot, Subscribe and Preference as documented there). Close may
	// be called more than once.
	Close() error
}

// LoginRequest is what the sign-in form collects.
type LoginRequest struct {
	Login    string // username or email
	Password string
	Remember bool
}

// Options are what the host gives the core.
//
// New validates them (DataDir and Kernel.Path required; Kernel.SHA256 is 64
// lowercase hex characters; Device as documented; Server.BaseURL by
// SetServer's rules) and answers ErrValidationFailed or ErrInvalidURL. New
// never makes a network request. It locks DataDir for this process: a
// second New on the same DataDir, in this process or another, fails with
// ErrInvalidState. It restores a remembered session (refreshed in the
// background) and, after an unclean exit, first cleans up what that run
// left (docs/plan/M3b-plan.md section 3.3, system_changes).
type Options struct {
	// DataDir is the core's private directory (SQLite, kernel working
	// files). It is created with mode 0700 when missing, and an existing
	// directory is tightened to 0700 where the platform allows.
	DataDir string

	// Server is the built-in server: its base URL and the signing keys it
	// is trusted with.
	Server ServerDefaults

	// Secrets is the system credential store. nil means there is none:
	// RememberAvailable is then false and nothing secret is written to
	// disk (no device key, no remembered session, no cached
	// configuration; a new device key is made at each start).
	Secrets SecretStore

	// Kernel is the Mihomo binary to run. The core checks its SHA-256
	// before every start and refuses to start on a mismatch.
	Kernel Kernel

	// Device describes this installation to the server.
	Device Device

	// Clock is the source of time; nil uses the system clock.
	Clock Clock

	// ManageSystemProxy lets the core set and restore the system proxy
	// (SystemProxyState). The desktop application sets it; false (the
	// zero value, for tests and embedders that must not change system
	// settings) leaves the system proxy alone, though New still restores
	// what an earlier run recorded.
	ManageSystemProxy bool

	// Helper is the helper system service this build ships (M4b,
	// docs/plan/M4b-plan.md 4.4); the zero value means none, and then
	// Snapshot().Helper.State is HelperUnsupported and InstallHelper gets
	// INVALID_STATE (a development build without a packaged helper).
	Helper Helper
}

// Helper is the helper this build ships and how the core reaches it.
type Helper struct {
	// Path is the packaged helper executable, which InstallHelper runs
	// through Elevate with "install": the desktop program sets it to the
	// helper next to its own executable (os.Executable), so the same build
	// works from a Debian package (root-owned under /opt) and from an
	// archive (in the user's directory; docs/plan/M4b-plan.md 4.2 on what
	// that means).
	Path string
	// SHA256 (lowercase hex) and Version are the packaged helper's, fixed
	// at build time. The core accepts a running helper only when Status
	// reports this Version and the contract's protocol.
	SHA256  string
	Version string
	// Socket is the helper's IPC socket; "" uses /run/ainm/helper.sock.
	// Tests point it elsewhere.
	Socket string
	// Elevate runs argv as an administrator after the system asks the user
	// for approval, and returns once it has finished. It returns
	// ErrHelperCancelled when the user cancels. nil uses pkexec on Linux.
	// Tests replace it.
	Elevate func(ctx context.Context, argv []string) error
}

// ServerDefaults are built into the client at build time.
type ServerDefaults struct {
	BaseURL string // by SetServer's URL rules
	Keys    []ServerKey
}

// ServerKey is a configuration signing key as GET /signing-keys gives it.
type ServerKey struct {
	KID         string
	PublicKey   string // raw 32-byte Ed25519 public key, base64url without padding
	Fingerprint string // SHA-256 of the raw public key, lowercase hex
}

// Kernel locates the kernel binary.
type Kernel struct {
	Path   string
	SHA256 string // lowercase hex
}

// Device is this installation as the contract's DeviceInfo describes it,
// without the generated parts (install ID and key pair, which the core
// creates and keeps).
type Device struct {
	Name          string // 1 to 100 characters
	OS            string // linux, darwin or windows
	Arch          string // amd64 or arm64
	ClientVersion string // at most 64 characters
}

// SecretStore is the system credential store. MyGo's Secrets module fits
// it with an adapter that maps its "not found" error to ErrSecretNotFound.
//
// The core calls it from one goroutine at a time, with keys prefixed by the
// installation ID (so two data directories can share one store). It stores
// the device key whenever a store is given; the refresh token and the
// configuration cache key only for a remembered session. When Get or Set
// fails with any other error, RememberAvailable becomes false for this run
// and nothing secret is written.
type SecretStore interface {
	// Get returns ErrSecretNotFound (possibly wrapped) when key has no value.
	Get(key string) ([]byte, error)
	Set(key string, value []byte) error
	// Delete succeeds when key has no value.
	Delete(key string) error
}

// Clock is the core's source of time for everything the business rules
// time: the lease, token refresh, reconnect backoff, polling, heartbeats,
// the diagnostics' validity and the times in a Snapshot. Network and kernel
// I/O timeouts (including Connect's 10 seconds and MeasureDelay's 5) use
// real time, so a test clock that does not move never stalls them.
type Clock interface {
	Now() time.Time
	NewTimer(d time.Duration) Timer
}

// Timer is a one-shot timer of a Clock. It may fire on any goroutine; Stop
// behaves as time.Timer's.
type Timer interface {
	C() <-chan time.Time
	Stop() bool
}
