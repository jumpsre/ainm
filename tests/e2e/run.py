#!/usr/bin/env python3
"""End-to-end acceptance of the admin API and console.

Starts a real PostgreSQL (digest-pinned container), builds and starts the
real API, builds the real console, and runs against them:

  1. contract conformance: every operation of the contract is called and its
     response checked against the contract;
  2. the permission matrix: five roles x every operation, plus requests
     without a session and without a CSRF token;
  3. browser flows in Chromium, in light, dark and phone layouts, with an
     accessibility scan.

Nothing is mocked. Any step that fails makes this script exit non-zero, and
everything it started is stopped and removed whether it passed or failed.

Before the real run it rehearses two failures (Docker not available, the
API's port already taken) and checks that each exits non-zero and leaves
nothing behind. Set E2E_SKIP_DRILLS=1 to leave the rehearsals out while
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
import urllib.error
import urllib.request
from pathlib import Path

HERE = Path(__file__).resolve().parent
# The repository this run tests. E2E_REPO points at another checkout of it.
REPO = Path(os.environ.get("E2E_REPO") or HERE.parent.parent)
# The same image, by digest, as the backend tests use.
POSTGRES_IMAGE = "postgres@sha256:f9cf3e1f0066f0eb0c48707d864f0ac5941e9ff454a072077d97a4d278d07d73"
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

    def start(self, step: str, argv: list[str], *, cwd: Path | None = None, env: dict[str, str] | None = None) -> subprocess.Popen:
        log(f"{step}: starting {' '.join(argv[:4])}")
        process = subprocess.Popen(argv, cwd=cwd, env={**os.environ, **(env or {})}, start_new_session=True)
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
        port = int(os.environ.get("E2E_API_PORT") or free_port())
        api = f"http://127.0.0.1:{port}"
        # Plain HTTP on the loopback address: the session cookie must not be marked Secure here.
        process = self.start("api", [str(binary), "serve"], env={**env, "ANM_LISTEN": f"127.0.0.1:{port}", "ANM_COOKIE_SECURE": "false", "GIN_MODE": "release"})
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
        binary = self.build_api()
        api, first_admin = self.start_api(binary, database_url)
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
        }
        self.run("accounts", ["node", "lib/bootstrap.mjs"], cwd=HERE, env=env, timeout=300)
        suites = sorted(str(f.relative_to(HERE)) for f in (HERE / "api").glob("*.test.mjs"))
        if not suites:
            raise StepFailed("contract and permissions: no test files")
        self.run("contract and permissions", ["node", "--test", "--test-concurrency=1", "--test-reporter=spec", *suites], cwd=HERE, env=env, timeout=1200)
        self.run("browser flows", ["npx", "playwright", "test"], cwd=HERE, env=env, timeout=1800)

    def drills(self, binary: Path, api: str) -> None:
        """Rehearses failures: each must exit non-zero and leave nothing running."""
        port = api.rsplit(":", 1)[1]
        cases = {
            "docker-unavailable": {"E2E_DOCKER": str(self.tmp / "no-such-docker")},
            # The API of this run already listens on the port.
            "port-conflict": {"E2E_API_PORT": port, "E2E_API_BIN": str(binary)},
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
        if self.container and not any(self.container.startswith(short) for short in listed):
            listed.append(self.container)
        for container in listed:
            subprocess.run([self.docker, "rm", "--force", "--volumes", container], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            log("removed the database container")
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
            log(f"PASSED: contract conformance, permission matrix and browser flows{skipped}")
    except StepFailed as failure:
        log(f"FAILED: {failure}")
    except KeyboardInterrupt:
        log("FAILED: interrupted")
    finally:
        run.cleanup()
    return code


if __name__ == "__main__":
    sys.exit(main())
