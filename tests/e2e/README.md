# End-to-end acceptance

`python3 tests/e2e/run.py` checks the admin API and the admin console as a
whole, with nothing mocked:

1. starts PostgreSQL in a container (the digest-pinned image the backend
   tests use), builds the API from `services/api`, migrates, creates the
   first super admin and starts the server; before the API it starts two 3x-ui panels, one of each supported series:
   v3.12.0 and v3.4.2 (digest-pinned, fresh database, published on the
   loopback address only, reused from the local images when present). On
   3.12 it creates an `admin` token for the tests that act as ops and a
   `node-sync` token for the platform; 3.4 has a single token with full
   rights, used for both. Each panel gets a recording proxy
   (`lib/recorder.mjs`) that the platform is given as its address, and
   3.12 gets a second one on another port that stands for the panel moved
   to another host;
2. rehearses three failures — Docker not available, the API's port already
   taken, an unexpected error in `run.py` itself — and checks that each says
   FAILED, exits non-zero and leaves no process or container behind;
3. builds the console from `apps/admin-web` and serves it with `/admin/v1`
   passed on to the API, as the reverse proxy does in a deployment;
4. signs the first admin in through the real first-time flow and creates one
   admin per built-in role (`lib/bootstrap.mjs`);
5. runs the API suites (`api/`, Node's test runner):
   - `contract.test.mjs` calls every operation of
     `packages/contracts/openapi/admin-v1.yaml` and checks every response
     against the contract; it fails if any operation has no success response
     in the run, so a new operation needs a test here. It also checks the
     contract revision, that moving a panel to another host without its
     token is refused with nothing sent to that host, and the panel errors
     (`PANEL_BAD_RESPONSE` against the console, `PANEL_TOKEN_UNREADABLE` after
     the stored token is made undecryptable in the database);
   - `sync.test.mjs` is the 3x-ui chain, once on each panel version: ops create a client in 3x-ui
     (`lib/xui.mjs`, directly with the admin token), the platform
     synchronises it, it is allocated and reclaimed, ops disable it in
     3x-ui, and the next synchronisation releases the IP, with a system
     audit entry and no admin statement;
   - `permissions.test.mjs` sends every operation that needs a permission
     as each of the five roles and compares with the contract's
     `x-permissions` (signing out is examined per role in a session of its
     own; the sign-in steps, which need no permission, are exercised by the
     contract suite), then every operation without a session and every
     changing operation without a CSRF token;
6. runs the browser flow (`web/`, Playwright with Chromium), which also
   registers the 3x-ui panel, allocates and reclaims a synchronised
   credential and sees the synchronisation release it after ops disabled the
   client, and changes and stores the default network policy, three times —
   light theme, dark theme, phone width — with an accessibility scan of
   every page and of the main dialogs (axe, WCAG 2.1 A and AA rules; serious
   and critical findings fail the run);
7. reads every recording proxy's record of every request the platform sent
   to the panel: they must hold requests, and only `GET /panel/api/server/status`
   and `GET /panel/api/inbounds/list` (the platform is read-only toward
   3x-ui);
8. stops and removes everything it started — both containers, the API, the
   proxies, the console server — whether it passed or failed.

It exits 0 only if every step passed.

## Requirements

Docker, Go, and a Node.js with npm that every tool in the two lock files
accepts (22.22.2 or newer of 22.x, 24.15 or newer of 24.x, or 26 and newer), and network access for the first
run (npm packages, the Chromium build Playwright uses, the PostgreSQL and 3x-ui
images).

## Environment

| Variable | Effect |
|---|---|
| `E2E_SKIP_DRILLS=1` | Leaves out the failure rehearsals. For working on the tests; the acceptance run does not set it. |
| `E2E_KEEP_OUTPUT=<dir>` | Copies Playwright's traces and screenshots of failures there before cleaning up. |
| `E2E_REPO=<dir>` | Tests another checkout of the repository than the one this directory is in. |

`E2E_DOCKER`, `E2E_API_PORT`, `E2E_API_BIN` and `E2E_DRILL` are set by the
rehearsals themselves.

## Notes

- A device is inserted with SQL in the contract test: M1 has no API that
  registers one (the desktop client does, in a later milestone).
- The server accepts an authenticator code once, so sign-ins of the same
  account wait for the next 30-second step. The contract suite therefore
  takes about half a minute.
- The tests that act as ops talk to 3x-ui directly, not through the proxy,
  so the record holds only the platform's requests.
- Each browser layout switches its panel off at the end, and the chain test
  does the same, so a later run's inbounds are not synchronised into an
  earlier run's panel.
- Requests of the permission matrix carry ids that do not exist and empty
  bodies, so an allowed request changes nothing.
