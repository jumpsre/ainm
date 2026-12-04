#!/usr/bin/env python3
"""End-to-end acceptance of the admin API and console.

Starts a real PostgreSQL and real 3x-ui panels of both supported series,
3.12 and 3.4 (digest-pinned containers),
builds and starts the real API, builds the real console, and runs against
them:

  1. contract conformance: every operation of the contract is called and its
     response checked against the contract;
  2. the permission matrix: five roles x every operation, plus requests
     without a session and without a CSRF token;
  3. the 3x-ui chain: the tests act as ops in 3x-ui (inbounds, clients,
     disabling a client) and the platform synchronises from the panel;
  4. browser flows in Chromium, in light, dark and phone layouts, with an
     accessibility scan.

The platform reaches each panel only through a recording proxy
(lib/recorder.mjs). After all suites the record must hold requests, and
only reads of the panel: the platform never changes anything in 3x-ui. A
second recording proxy, on another port, stands for the panel moved to
another host: the tests show that the stored token is not sent there.

Nothing is mocked. Any step that fails makes this script exit non-zero, and
everything it started is stopped and removed whether it passed or failed.

Before the real run it rehearses three failures (Docker not available, the
API's port already taken, an unexpected error in this script) and checks
that each says FAILED, exits non-zero and leaves nothing behind. Set E2E_SKIP_DRILLS=1 to leave the rehearsals out while
working on the tests; the acceptance run does not set it.
"""
from __future__ import annotations

import base64
import json
import os
import secrets
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
import traceback
import urllib.error
import urllib.request
from pathlib import Path

HERE = Path(__file__).resolve().parent
# The repository this run tests. E2E_REPO points at another checkout of it.
REPO = Path(os.environ.get("E2E_REPO") or HERE.parent.parent)
# The same image, by digest, as the backend tests use.
POSTGRES_IMAGE = "postgres@sha256:f9cf3e1f0066f0eb0c48707d864f0ac5941e9ff454a072077d97a4d278d07d73"
# The two supported 3x-ui series, by digest, as in packages/contracts/xui/README.md and the backend tests.
XUI_IMAGES = {
    "3.12": "ghcr.io/mhsanaei/3x-ui@sha256:5c7afa4188dcc2220b3f8a19993b0a8c8f9ff1804803259d3dad2595bc7c9ed5",
    "3.4": "ghcr.io/mhsanaei/3x-ui@sha256:329688a8b48a3979044db4162425935642137ecfba325e83bb811ae4b2800beb",
}
# What the platform may ask the panel for: its version and its inbounds. Reads only.
READ_PATHS = {"/panel/api/server/status", "/panel/api/inbounds/list"}
# The lifetime of client access tokens in this run (the server allows 1 to 600 seconds). Short enough for a
# suite to see one expire, and longer than the jumps of an unsteady host clock (up to about 95 seconds were
# seen on the development machine), which would otherwise expire tokens early.
ACCESS_TOKEN_SECONDS = 240
# The wrong secret path the API suite gives on purpose (lib/xui.mjs): the platform reads the status there, and is refused.
WRONG_SECRET_PATH = "/not-the-secret-path"
LABEL = "anm-e2e-run"


class StepFailed(Exception):
    pass


def log(message: str) -> None:
    print(f"[e2e] {message}", flush=True)


def listens(pid: int, port: int) -> bool:
    """Whether the process holds a listening TCP socket on the port (read from /proc)."""
    inodes = set()
    for table in ("/proc/net/tcp", "/proc/net/tcp6"):
        try:
            lines = Path(table).read_text().splitlines()[1:]
        except OSError:
            continue
        for line in lines:
            fields = line.split()
            # local address is hex "ip:port"; state 0A is LISTEN; the inode is the tenth field.
            if fields[3] == "0A" and int(fields[1].rsplit(":", 1)[1], 16) == port:
                inodes.add(fields[9])
    try:
        held = {os.readlink(f"/proc/{pid}/fd/{fd}") for fd in os.listdir(f"/proc/{pid}/fd")}
    except OSError:
        return False
    return any(f"socket:[{inode}]" in held for inode in inodes)


def free_port() -> int:
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


class Run:
    """One run: what it started, and how to stop all of it."""

    def __init__(self) -> None:
        self.id = secrets.token_hex(6)
        self.docker = os.environ.get("E2E_DOCKER", "docker")
        self.tmp = Path(tempfile.mkdtemp(prefix="anm-e2e-"))
        self.processes: list[subprocess.Popen] = []
        # Steps that are running right now, to stop them if the run is interrupted.
        self.steps: list[subprocess.Popen] = []
        self.container = ""
        self.panels: list[str] = []
        self.api_log = self.tmp / "api.log"

    # -- running things -------------------------------------------------

    def run(self, step: str, argv: list[str], *, cwd: Path | None = None, env: dict[str, str] | None = None, capture: bool = False, timeout: int = 900) -> str:
        log(f"{step}: {' '.join(argv[:6])}{' …' if len(argv) > 6 else ''}")
        try:
            # Its own process group: npm, npx and go start children that must stop with them.
            process = subprocess.Popen(argv, cwd=cwd, env={**os.environ, **(env or {})}, stdout=subprocess.PIPE if capture else None, text=True, start_new_session=True)
        except FileNotFoundError as e:
            raise StepFailed(f"{step}: {argv[0]} is not available ({e.strerror})") from None
        self.steps.append(process)
        try:
            out, _ = process.communicate(timeout=timeout)
        except subprocess.TimeoutExpired:
            self.stop(process)
            raise StepFailed(f"{step}: timed out after {timeout}s") from None
        finally:
            if process.poll() is not None:
                self.steps.remove(process)
        if process.returncode != 0:
            raise StepFailed(f"{step}: exit code {process.returncode}")
        return (out or "").strip()

    @staticmethod
    def stop(process: subprocess.Popen) -> None:
        """Stops a process and everything it started."""
        for sig in (signal.SIGTERM, signal.SIGKILL):
            try:
                os.killpg(process.pid, sig)
            except ProcessLookupError:
                break
            try:
                process.wait(timeout=10)
                break
            except subprocess.TimeoutExpired:
                continue

    def start(self, step: str, argv: list[str], *, cwd: Path | None = None, env: dict[str, str] | None = None, output: Path | None = None) -> subprocess.Popen:
        log(f"{step}: starting {' '.join(argv[:4])}")
        # With `output`, everything the process writes goes to that file (it is scanned for secrets afterwards).
        sink = open(output, "ab") if output else None
        try:
            process = subprocess.Popen(argv, cwd=cwd, env={**os.environ, **(env or {})}, start_new_session=True, stdout=sink, stderr=subprocess.STDOUT if sink else None)
        finally:
            if sink:
                sink.close()
        self.processes.append(process)
        return process

    def wait_http(self, step: str, url: str, process: subprocess.Popen, seconds: int = 60) -> None:
        deadline = time.monotonic() + seconds
        while time.monotonic() < deadline:
            if process.poll() is not None:
                raise StepFailed(f"{step}: the process exited with code {process.returncode} before it answered")
            try:
                with urllib.request.urlopen(url, timeout=2) as response:
                    if response.status == 200:
                        return
            except (urllib.error.URLError, OSError):
                pass
            time.sleep(0.2)
        raise StepFailed(f"{step}: no answer from {url} within {seconds}s")

    # -- the steps ------------------------------------------------------

    def start_database(self) -> str:
        self.run("docker", [self.docker, "version", "--format", "{{.Server.Version}}"], capture=True, timeout=60)
        password = secrets.token_urlsafe(24)
        self.container = self.run(
            "database",
            [self.docker, "run", "--detach", "--label", f"{LABEL}={self.id}", "--env", "POSTGRES_PASSWORD", "--publish", "127.0.0.1::5432", POSTGRES_IMAGE],
            env={"POSTGRES_PASSWORD": password},
            capture=True,
            timeout=600,
        )
        address = self.run("database", [self.docker, "port", self.container, "5432/tcp"], capture=True, timeout=30).splitlines()[0]
        if not address.startswith("127.0.0.1:"):
            raise StepFailed(f"database: published on {address}, not on the loopback address only")
        deadline = time.monotonic() + 90
        while time.monotonic() < deadline:
            # The image restarts once while it initialises: ready means it answers a query over TCP.
            probe = subprocess.run([self.docker, "exec", self.container, "psql", "-h", "127.0.0.1", "-U", "postgres", "-Atc", "select 1"], capture_output=True, text=True)
            if probe.returncode == 0 and probe.stdout.strip() == "1":
                return f"postgres://postgres:{password}@{address}/postgres?sslmode=disable"
            time.sleep(0.3)
        raise StepFailed("database: PostgreSQL did not become ready")

    def start_panels(self) -> Path:
        """Starts both supported 3x-ui versions, each with a fresh database and a recording proxy in front of it."""
        panels = {release: self.start_panel(release, image) for release, image in XUI_IMAGES.items()}
        details = self.tmp / "xui.json"
        details.touch(mode=0o600)
        details.write_text(json.dumps(panels))
        return details

    def start_panel(self, release: str, image: str) -> dict:
        step = f"3x-ui {release}"
        # Pulled on its own, and only when missing: the progress of a pull must not be taken for the id of a container.
        try:
            present = subprocess.run([self.docker, "image", "inspect", image], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=60).returncode == 0
        except (OSError, subprocess.TimeoutExpired) as error:
            raise StepFailed(f"{step} image: docker image inspect failed: {error}") from None
        log(f"{step} image: {'present locally' if present else 'pulling'}")
        if not present:
            self.run(f"{step} image", [self.docker, "pull", "--quiet", image], capture=True, timeout=900)
        # Sets the admin password and listening port before the panel starts; the password is never used.
        boot = """set -eu
/app/x-ui setting -username e2e-admin -password "$(cat /proc/sys/kernel/random/uuid)" -port 2053 -webBasePath / | grep -F "Username and password updated successfully" >/dev/null
exec /app/DockerEntrypoint.sh"""
        container = self.run(
            step,
            [self.docker, "create", "--label", f"{LABEL}={self.id}", "--entrypoint", "/bin/sh", "--env", "XUI_ENABLE_FAIL2BAN=false", "--publish", "127.0.0.1::2053", image, "-ec", boot],
            capture=True,
            timeout=120,
        )
        self.panels.append(container)
        self.run(step, [self.docker, "start", container], capture=True, timeout=120)
        address = self.run(step, [self.docker, "port", container, "2053/tcp"], capture=True, timeout=30).splitlines()[0]
        if not address.startswith("127.0.0.1:"):
            raise StepFailed(f"{step}: published on {address}, not on the loopback address only")
        direct = f"http://{address}"

        def token(*scope: str) -> str:
            # 3.12 makes a token per scope; 3.4 has a single token, with full admin rights.
            extra = ["-tokenName", f"e2e-{scope[0]}", "-tokenScope", scope[0]] if scope else []
            out = self.run(f"{step} token", [self.docker, "exec", container, "/app/x-ui", "setting", "-getApiToken", *extra], capture=True, timeout=60)
            for line in out.splitlines():
                if line.strip().startswith("apiToken:") and line.split(":", 1)[1].strip():
                    return line.split(":", 1)[1].strip()
            raise StepFailed(f"{step} token: no token was printed")

        if release == "3.12":
            # The admin token is what ops use in 3x-ui; the platform gets only the node-sync token.
            admin, sync = token("admin"), token("node-sync")
        else:
            admin = sync = token()
        # Ready once it reports its version: 3.4 answers HTTP before its status is first sampled.
        deadline = time.monotonic() + 90
        while True:
            try:
                request = urllib.request.Request(f"{direct}/panel/api/server/status", headers={"Authorization": f"Bearer {admin}"})
                with urllib.request.urlopen(request, timeout=5) as response:
                    version = (json.load(response).get("obj") or {}).get("panelVersion", "")
                if version.lstrip("v").startswith(release + "."):
                    break
            except (urllib.error.URLError, OSError, ValueError):
                pass
            if time.monotonic() > deadline:
                raise StepFailed(f"{step}: the panel did not report version {release}.x") from None
            time.sleep(0.5)

        def recorder(name: str) -> tuple[str, Path]:
            record = self.tmp / f"{name}-requests.jsonl"
            record.touch()
            port = free_port()
            process = self.start("recorder", ["node", str(HERE / "lib" / "recorder.mjs"), direct, str(port), str(record)])
            deadline = time.monotonic() + 30
            while not listens(process.pid, port):
                if process.poll() is not None or time.monotonic() > deadline:
                    raise StepFailed(f"recorder: the recording proxy {name} did not start")
                time.sleep(0.1)
            # Nothing has asked the panel anything through the proxy yet.
            if record.read_text():
                raise StepFailed(f"recorder: the record of {name} is not empty before the platform started")
            return f"http://127.0.0.1:{port}", record

        proxy, record = recorder(f"panel-{release}")
        panel = {"release": release, "version": version, "direct": direct, "proxy": proxy, "adminToken": admin, "syncToken": sync, "record": str(record)}
        if release == "3.12":
            # The same panel on another port: to the platform, another host.
            elsewhere, elsewhere_record = recorder("elsewhere")
            panel.update(elsewhere=elsewhere, elsewhereRecord=str(elsewhere_record))
            log(f"{step} ({version}) {direct}, recorded at {proxy} and, as another host, at {elsewhere}")
        else:
            log(f"{step} ({version}) {direct}, recorded at {proxy}")
        return panel

    def check_service_log(self) -> None:
        """No password, token or key the client suite handled appears in the API's own output."""
        listed = self.tmp / "secrets.json"
        if not listed.exists():
            raise StepFailed("service log: the client suite wrote no list of secrets to look for")
        values = [v for v in json.loads(listed.read_text()) if isinstance(v, str) and len(v) >= 8]
        if not values:
            raise StepFailed("service log: the list of secrets is empty; nothing was checked")
        if not self.api_log.exists():
            raise StepFailed("service log: the API's output was not captured")
        text = self.api_log.read_text(errors="replace")
        if not text:
            raise StepFailed("service log: the API wrote nothing; nothing was checked")
        found = [v[:6] + "…" for v in values if v in text]
        if found:
            raise StepFailed(f"service log: {len(found)} secrets appear in the API's output: {found[:5]}")
        log(f"service log: none of {len(values)} passwords, tokens, keys and credential secrets appear in {len(text)} bytes of API output")

    def check_read_only(self, details: Path) -> None:
        """The platform's requests to each panel, all of them: there are some, and every one is a read."""
        total = 0
        for release, panel in json.loads(details.read_text()).items():
            requests = [json.loads(line) for name in ("record", "elsewhereRecord") if name in panel for line in Path(panel[name]).read_text().splitlines() if line]
            if not requests:
                raise StepFailed(f"read-only: the platform sent no request to the {release} panel; nothing was shown")
            # Reads at the panel's base path, or at the wrong secret path the tests give on purpose; nothing else.
            written = [f"{r['method']} {r['url']}" for r in requests if r["method"] != "GET" or not any(r["path"] in (p, WRONG_SECRET_PATH + p) for p in READ_PATHS)]
            if written:
                raise StepFailed(f"read-only: the platform sent requests to the {release} panel that are not reads: {written[:10]}")
            kinds = sorted({f"{r['method']} {r['path']}" for r in requests})
            log(f"read-only: {len(requests)} requests from the platform to the {release} panel, all reads: {', '.join(kinds)}")
            total += len(requests)
        log(f"read-only: {total} requests in all")

    def build_api(self) -> Path:
        prebuilt = os.environ.get("E2E_API_BIN")
        if prebuilt:
            return Path(prebuilt)
        binary = self.tmp / "anm-api"
        self.run("build api", ["go", "build", "-trimpath", "-o", str(binary), "./cmd/anm-api"], cwd=REPO / "services" / "api", env={"CGO_ENABLED": "0"})
        return binary

    def start_api(self, binary: Path, database_url: str) -> tuple[str, str]:
        key_file = self.tmp / "master_key"
        key_file.write_text(base64.b64encode(secrets.token_bytes(32)).decode())
        key_file.chmod(0o600)
        env = {"ANM_DATABASE_URL": database_url, "ANM_MASTER_KEY_FILE": str(key_file)}
        self.run("migrate", [str(binary), "migrate", "up"], env=env, timeout=120)
        username = "root.admin"
        password = self.run("first admin", [str(binary), "admin", "create-superadmin", "--username", username], env=env, capture=True, timeout=60)
        if not password:
            raise StepFailed("first admin: no initial password was printed")
        # The egress probe, on another loopback address than the API: to the platform, another host name.
        probe_port = free_port()
        probe_url = f"http://127.0.0.2:{probe_port}/"
        probe = self.start("probe", [str(binary), "probe"], env={"ANM_PROBE_LISTEN": f"127.0.0.2:{probe_port}"})
        self.wait_http("probe", probe_url, probe)
        with urllib.request.urlopen(probe_url, timeout=5) as response:
            if json.load(response).get("ip") != "127.0.0.1":
                raise StepFailed("probe: it did not answer the caller's address")
        port = int(os.environ.get("E2E_API_PORT") or free_port())
        api = f"http://127.0.0.1:{port}"
        client = {
            "ANM_CLIENT_API_HOSTS": "127.0.0.1",
            "ANM_PROBE_URL": probe_url,
            # Short-lived client access tokens, so that the suites can see one expire.
            "ANM_ACCESS_TOKEN_TTL_SECONDS": str(ACCESS_TOKEN_SECONDS),
        }
        # Plain HTTP on the loopback address: the session cookie must not be marked Secure here.
        # Debug mode, as the backend tests run it: the API then writes its routes and messages, which are scanned for secrets.
        process = self.start("api", [str(binary), "serve"], env={**env, **client, "ANM_LISTEN": f"127.0.0.1:{port}", "ANM_COOKIE_SECURE": "false", "GIN_MODE": "debug"}, output=self.api_log)
        self.wait_http("api", f"{api}/healthz", process)
        # Something answered. It must be our own server: when the port was
        # already taken, the answer came from whatever holds it.
        deadline = time.monotonic() + 30
        while not listens(process.pid, port):
            if process.poll() is not None:
                raise StepFailed(f"api: the process exited with code {process.returncode}; port {port} is served by something else")
            if time.monotonic() > deadline:
                raise StepFailed(f"api: port {port} answers, but our process does not listen on it")
            time.sleep(0.1)
        first = self.tmp / "first-admin.json"
        first.touch(mode=0o600)
        first.write_text(json.dumps({"username": username, "password": password}))
        return api, str(self.tmp / "first-admin.json")

    def build_console(self) -> Path:
        web = REPO / "apps" / "admin-web"
        self.run("console deps", ["npm", "ci", "--no-fund", "--no-audit"], cwd=web)
        out = self.tmp / "console"
        self.run("build console", ["npx", "vite", "build", "--outDir", str(out), "--emptyOutDir"], cwd=web)
        return out

    def install_tests(self) -> None:
        self.run("test deps", ["npm", "ci", "--no-fund", "--no-audit"], cwd=HERE)
        install = ["npx", "playwright", "install", "chromium"]
        if os.environ.get("GITHUB_ACTIONS") == "true":
            install.insert(3, "--with-deps")
        self.run("browser", install, cwd=HERE, timeout=1200)

    def main(self) -> None:
        drill = os.environ.get("E2E_DRILL")
        if not drill:
            # These belong to the rehearsals. Left over in the environment they would test another binary or port.
            stray = [name for name in ("E2E_API_BIN", "E2E_API_PORT", "E2E_DOCKER") if os.environ.get(name)]
            if stray:
                raise StepFailed(f"environment: {', '.join(stray)} must not be set for a run")
        database_url = self.start_database()
        # Before the API: a run that fails later must also remove the panel and stop the proxy.
        panel = self.start_panels()
        binary = self.build_api()
        api, first_admin = self.start_api(binary, database_url)
        if drill == "unexpected-error":
            # Not a failed step: a fault in this script itself, which must be reported and cleaned up like one.
            raise RuntimeError("rehearsed fault in run.py")
        if drill:
            # A rehearsal of a failure got further than it should have.
            log(f"drill {drill}: reached a running API")
            return
        if not os.environ.get("E2E_SKIP_DRILLS"):
            self.drills(binary, api)
        console = self.build_console()
        self.install_tests()

        web_port = free_port()
        web = f"http://127.0.0.1:{web_port}"
        server = self.start("console", ["node", "lib/serve.mjs", str(console), api, str(web_port)], cwd=HERE)
        self.wait_http("console", f"{web}/", server)

        state = self.tmp / "state.json"
        env = {
            "E2E_API": api,
            "E2E_WEB": web,
            "E2E_FIRST_ADMIN": first_admin,
            "E2E_STATE": str(state),
            "E2E_CONTRACT": str(REPO / "packages" / "contracts" / "openapi" / "admin-v1.yaml"),
            "E2E_DOCKER": self.docker,
            "E2E_DB_CONTAINER": self.container,
            "E2E_OUTPUT": str(self.tmp / "playwright"),
            "E2E_XUI": str(panel),
            "E2E_CLIENT_CONTRACT": str(REPO / "packages" / "contracts" / "openapi" / "client-v1.yaml"),
            "E2E_ACCESS_TOKEN_SECONDS": str(ACCESS_TOKEN_SECONDS),
            # The client suite writes the passwords, tokens and keys it saw here, for the service log scan.
            "E2E_SECRETS": str(self.tmp / "secrets.json"),
        }
        self.run("accounts", ["node", "lib/bootstrap.mjs"], cwd=HERE, env=env, timeout=300)
        suites = sorted(str(f.relative_to(HERE)) for f in (HERE / "api").glob("*.test.mjs"))
        if not suites:
            raise StepFailed("contract and permissions: no test files")
        self.run("contract and permissions", ["node", "--test", "--test-concurrency=1", "--test-reporter=spec", *suites], cwd=HERE, env=env, timeout=1200)
        self.run("browser flows", ["npx", "playwright", "test"], cwd=HERE, env=env, timeout=1800)
        self.check_read_only(panel)
        self.check_service_log()

    def drills(self, binary: Path, api: str) -> None:
        """Rehearses failures: each must exit non-zero and leave nothing running."""
        port = api.rsplit(":", 1)[1]
        cases = {
            "docker-unavailable": {"E2E_DOCKER": str(self.tmp / "no-such-docker")},
            # The API of this run already listens on the port.
            "port-conflict": {"E2E_API_PORT": port, "E2E_API_BIN": str(binary)},
            "unexpected-error": {"E2E_API_BIN": str(binary)},
        }
        for name, env in cases.items():
            log(f"drill {name}: expecting a non-zero exit and a clean stop")
            done = subprocess.run([sys.executable, str(Path(__file__).resolve())], env={**os.environ, **env, "E2E_DRILL": name}, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, timeout=600)
            for line in done.stdout.splitlines():
                print(f"    | {line}", flush=True)
            # A failed step exits 1 and says FAILED. Exit code 3 means the
            # rehearsal got as far as a running API: the fault went unnoticed.
            if done.returncode != 1 or "[e2e] FAILED: " not in done.stdout or "reached a running API" in done.stdout:
                raise StepFailed(f"drill {name}: the run did not stop on the fault (exit code {done.returncode})")
            marker = [line for line in done.stdout.splitlines() if line.startswith("[e2e] run ")]
            run_id = marker[0].split()[2] if marker else ""
            if not run_id:
                raise StepFailed(f"drill {name}: the run did not report its id")
            left = subprocess.run([self.docker, "ps", "--all", "--quiet", "--filter", f"label={LABEL}={run_id}"], capture_output=True, text=True).stdout.split()
            if left:
                raise StepFailed(f"drill {name}: containers were left behind: {left}")
            pids = [line.split()[-1] for line in done.stdout.splitlines() if line.startswith("[e2e] stopped process ")]
            for pid in pids:
                if Path(f"/proc/{pid}").exists():
                    raise StepFailed(f"drill {name}: process {pid} is still running")
            if "[e2e] cleaned up" not in done.stdout:
                raise StepFailed(f"drill {name}: the run did not clean up")
            work = [line.split()[-1] for line in done.stdout.splitlines() if line.startswith("[e2e] working directory ")]
            if not work or Path(work[0]).exists():
                raise StepFailed(f"drill {name}: the working directory was left behind")
            log(f"drill {name}: exit code {done.returncode}, nothing left behind")
        # The rehearsals must not have disturbed this run.
        with urllib.request.urlopen(f"{api}/healthz", timeout=5) as response:
            if response.status != 200:
                raise StepFailed("drills: the API of this run stopped answering")

    # -- stopping -------------------------------------------------------

    def cleanup(self) -> None:
        # Nothing interrupts the cleanup.
        for sig in (signal.SIGTERM, signal.SIGHUP, signal.SIGINT):
            signal.signal(sig, signal.SIG_IGN)
        for process in self.steps:
            self.stop(process)
            log(f"stopped step {process.pid}")
        for process in reversed(self.processes):
            if process.poll() is None:
                self.stop(process)
            log(f"stopped process {process.pid}")
        # By label, not by the id we were told: a container whose start was interrupted has no id here yet.
        try:
            listed = subprocess.run([self.docker, "ps", "--all", "--quiet", "--filter", f"label={LABEL}={self.id}"], capture_output=True, text=True, timeout=60).stdout.split()
        except (OSError, subprocess.TimeoutExpired):
            listed = []
        for known in (self.container, *self.panels):
            if known and not any(known.startswith(short) for short in listed):
                listed.append(known)
        for container in listed:
            subprocess.run([self.docker, "rm", "--force", "--volumes", container], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            log(f"removed container {container[:12]}")
        if os.environ.get("E2E_KEEP_OUTPUT") and (self.tmp / "playwright").exists():
            kept = Path(os.environ["E2E_KEEP_OUTPUT"])
            shutil.rmtree(kept, ignore_errors=True)
            shutil.copytree(self.tmp / "playwright", kept)
        shutil.rmtree(self.tmp, ignore_errors=True)
        log("cleaned up")


def main() -> int:
    run = Run()
    log(f"run {run.id}")
    log(f"working directory {run.tmp}")

    def interrupted(*_):
        raise KeyboardInterrupt

    # A request to terminate stops what was started, like any other failure.
    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGHUP, interrupted)
    code = 1
    try:
        run.main()
        code = 0 if not os.environ.get("E2E_DRILL") else 3
        if code == 0:
            skipped = " (the failure rehearsals were left out: not an acceptance run)" if os.environ.get("E2E_SKIP_DRILLS") else ""
            log(f"PASSED: contract conformance, permission matrix, 3x-ui chain, browser flows and read-only record{skipped}")
    except StepFailed as failure:
        log(f"FAILED: {failure}")
    except KeyboardInterrupt:
        log("FAILED: interrupted")
    except Exception as error:  # noqa: BLE001 - any fault of this script ends the run the same way.
        traceback.print_exc(file=sys.stdout)
        log(f"FAILED: unexpected {type(error).__name__}: {error}")
    finally:
        run.cleanup()
    return code


if __name__ == "__main__":
    sys.exit(main())
