# Desktop client: what is verified, and where

The client (M3d, docs/plan/M3d-plan.md) is three packages behind one
program: `internal/view` (state to what the pages show), `internal/ui`
(the pages, MyGo's native UI) and `internal/shell` (the real core, the
window, the tray, the credential store, the self-check). This file says
which checks stand behind them, since a `go test` log prints only `ok` for
a passing package.

## On the development machine (`go test -short ./...`)

No test here opens a window, a tray icon or the credential store, changes
the system proxy or reaches the network (M3d decision 3).

| What | Where |
|---|---|
| Every connection state, banner, error and tray item the pages show | `internal/view` table tests |
| Every page in both languages and three themes, its controls calling the core, screenshots | `internal/ui` (MyGo's in-memory tester; the core's side is a recorder defined in `_test.go`) |
| Self-check arguments and marker, kernel path, manifest, built-in server, credential store mapping, tray icons, license list | `internal/shell/shell_test.go` |
| Kernel hashes equal the plan's table; the release program has none of the test builds' variables, no automation plugin and no demo code; every third-party module's license is shipped | `internal/shell/sources_test.go` (calls the Go toolchain, so it is left out of the test machine's builds) |

## On the client test machine (`stack.py apps/desktop --desktop --tags desktop`)

The `desktop` build tag holds the tests that need a desktop. stack.py runs
them in the GNOME session of global-proxy@192.168.0.108 with the program
built as `AINM_DESKTOP_BIN`, a credential store service of that run only,
and the pinned kernel as `AINM_KERNEL`; afterwards it deletes that
service's items and reads back the item list, the GNOME proxy settings and
Clash Verge.

| What | Test |
|---|---|
| The self-check: real core in a temporary directory (database migrated), kernel hash and `mihomo -t`, the real window's first frame, a tray icon created; no user data written; the credential store's items unchanged | `TestSmokeRealWindow` |
| A kernel that is not the pinned one fails the self-check | `TestSmokeKernelMismatch` |
| Without a session bus there is no credential store, and the program still starts | `TestSmokeWithoutCredentialStore`, `TestNoSecretService` |
| The credential store adapter writes, reads and deletes across two processes | `TestSecretRoundTrip` |
| SIGTERM quits like the tray's 退出: the core closes and the program exits 0 | `TestSigtermQuits` |

Disconnecting and restoring the system proxy on quit while connected, and
"stay signed in" across a restart, need the server stack: the end-to-end
test (tests/e2e/client/app, M3d-E2E) checks them on the same machine.

## In GitHub CI

Each of the six targets installs the package and runs the installed
program's self-check (ci/desktop.py).

## The kernel's hash on macOS

The program checks its kernel's SHA-256 before every start. On Linux and
Windows that is the official executable's hash (`kernelHashes`, the table
of docs/plan/M3d-plan.md 4.1). On macOS the packaged kernel is signed, and
signing rewrites the file, so CI checks the official archive and executable
against their hashes, signs the kernel itself (ad hoc) before the build,
and writes the signed file's hash into the program with `-ldflags -X
…/internal/shell.signedKernelHash=<hex>` (docs/plan/M3d1-plan.md 2.1). A
macOS build without that value checks the official hash, as development
and test builds running the unsigned kernel need; a value that is not a
SHA-256 makes the kernel refuse to start. `TestKernelHashFor` covers the
rule for the six targets and `TestLinkerWritesSignedHash` that the `-X`
path reaches the variable.

Still open: a release signed with a Developer ID. MyGo's production build
then re-signs all code in the bundle after compiling, with a timestamp, so
the shipped kernel's hash cannot be known when the program is built. That
belongs to the signing and notarization pipeline, which is not built yet.

## The built-in server

Each build has its own (docs/plan/M3e-plan.md section 2):

- **Release builds** (no `desktop` or `e2e` tag; what CI packages) have the
  real server, `https://ainm-client-api.aihubfun.com`, with the server's
  Ed25519 signing key `54446a2a-621b-4848-ae57-10d8e30f5984` (fingerprint
  `3dbb2475…f130e97b`). The product manager compared that fingerprint with
  the one the admin console shows on 2026-12-08.
- **Test builds** (`desktop` or `e2e`) keep `https://ainm.invalid` (a
  reserved name that answers nothing) with one placeholder signing key,
  `placeholder-2026-12`, so that no test program can reach the real server
  (M3 decision 12). The key pair was generated on 2026-12-06 and its private
  half was dropped in the same step, never written anywhere, so nothing can
  sign for it. The placeholder is in `overrides_on.go`, which release builds
  do not compile. The end-to-end test changes the server under 高级选项 and
  confirms the stack's keys, as a user would.

| What | Test |
|---|---|
| Each build's built-in server; every key's fingerprint is the SHA-256 of its public key (strict base64url) | `TestBuiltinServer` (both builds) |
| The release server equals the plan's table | `TestReleaseServer` |
| The release program contains the real server and key, and neither `ainm.invalid` nor `placeholder-2026-12` | `TestReleaseBuild` |

The startup self-check reaches no server in either build.
