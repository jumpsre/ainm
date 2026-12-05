#!/usr/bin/env python3
"""Runs a Go module's tests on the client test machine.

    python3 tests/e2e/client/stack.py MODULE [--stack] [--desktop [--program DIR]] [--users N] [--run REGEX]

Client tests never run on the development machine (docs/plan/M3-plan.md
section 4, docs/plan/M3b-plan.md section 4). This script:

  1. vets MODULE here for all six targets (with -tags stack when --stack);
  2. compiles its test binaries here for linux/amd64 (the test machine needs
     no Go and no Internet access);
  3. with --stack, starts the server stack here, in Docker, on loopback
     addresses only: PostgreSQL, the API, 2N 3x-ui panels (each one egress
     host on the stack's own network), and the egress probe behind Caddy
     over TLS as probe.ainm.test with a CA of this run; prepares N users
     (seed.mjs) and writes the fixture (stackfix/fixture.go);
  4. copies the module's sources, the binaries, the pinned Mihomo archive
     and the fixture to a private directory on the test machine and, with
     --stack, opens SSH reverse tunnels so that the API and the panels'
     inbound ports answer on the test machine's 127.0.0.1;
  5. on the test machine, records every GNOME proxy setting
     (org.gnome.system.proxy and its children) and Clash Verge's TUN state,
     pauses both, runs every test binary in its package directory with the
     GNOME session's D-Bus address and XDG_CURRENT_DESKTOP (tests may change
     the GNOME proxy, as the client does), and restores both whatever
     happens (a shell trap there and a second check from here), reading
     every setting back;
  6. removes everything it started, here and there.

With --desktop, for tests that open windows or the tray or use the system
credential store (docs/plan/M3d-plan.md decision 3), it also:

  - builds the program at the root of --program (a Go module, MODULE by
    default; with the same tags, so that -tags e2e builds a program that
    MyGo's automation plugin can drive) for linux/amd64 and passes its path
    as AINM_DESKTOP_BIN, since the test machine has no Go to build it;
  - passes the GNOME session's display (DISPLAY, WAYLAND_DISPLAY,
    XAUTHORITY, XDG_SESSION_TYPE, XDG_RUNTIME_DIR, read from the user's
    systemd environment), AINM_DESKTOP_TEST=1, and AINM_SECRET_SERVICE, a
    credential store service of this run only (ainm-test-<run>), which
    tests keep their secrets under;
  - records the object paths of every item of the Secret Service (no
    secret is read), and afterwards deletes the items of this run's
    service and checks that the list reads back as recorded.

It fails, and never skips, when Docker or the test machine is not available,
when a test fails or is skipped, when a module has no test that ran, when
something is left running on the test machine, or when Clash Verge or the
proxy setting does not read back as it was.

The test machine is AINM_TEST_HOST (default global-proxy@192.168.0.108),
reached with the SSH key of the current user.
"""
from __future__ import annotations

import argparse
import concurrent.futures
import fcntl
import gzip
import hashlib
import json
import os
import re
import secrets
import shlex
import shutil
import signal
import subprocess
import sys
import tarfile
import time
import traceback
import urllib.request
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parent.parent.parent
sys.path.insert(0, str(HERE.parent))
import run as e2e  # noqa: E402  the admin end-to-end runner: Docker, PostgreSQL, API

HOST = os.environ.get("AINM_TEST_HOST", "global-proxy@192.168.0.108")
SSH = ["ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=4"]
# Mihomo, pinned as in packages/mihomo (the archive's SHA-256).
MIHOMO_VERSION = "v1.19.34"
MIHOMO_ARCHIVE = f"mihomo-linux-amd64-{MIHOMO_VERSION}.gz"
MIHOMO_SHA256 = "223fab877e5795ce780ba39902e5f0b1113c1256ae244a7160f1165e017e9ccc"
MIHOMO_CACHE = Path.home() / ".cache" / "ainm-test" / "mihomo"
# The 3x-ui series the panels run, and Caddy, as in deploy/compose.
XUI_IMAGE = e2e.XUI_IMAGES["3.12"]
CADDY_IMAGE = "caddy:2.11.9-alpine@sha256:003a97808e781aa9f7e75cc2f43d34d461099031faf5e20faefb9f61126836f0"
PROBE_HOST = "probe.ainm.test"
# The client access token lifetime of the stack. The contract's longest: the
# development machine's clock jumps by up to about 95 seconds.
ACCESS_TOKEN_SECONDS = 600
TARGETS = [("linux", "amd64"), ("linux", "arm64"), ("darwin", "amd64"), ("darwin", "arm64"), ("windows", "amd64"), ("windows", "arm64")]
# DevKit stops a check command after 1800 seconds; a run keeps within this.
BUDGET_SECONDS = 1680
# One run at a time, here (this lock) and on the test machine (flock in the scripts).
LOCAL_LOCK = Path.home() / ".cache" / "ainm-test" / "stack.lock"
# On the test machine: the cache Mihomo archives are kept in, and where runs live.
REMOTE_CACHE = "$HOME/.cache/ainm-test"
CLASH_SOCKET = "/run/clash-verge-service/users/$(id -u)/verge-mihomo.sock"


def log(message: str) -> None:
    print(f"[stack] {message}", flush=True)


class Failed(Exception):
    pass


def ssh(command: str, *, timeout: int = 120, check: bool = True, stdin: bytes | None = None) -> str:
    done = subprocess.run([*SSH, HOST, command], input=stdin, capture_output=True, timeout=timeout)
    if check and done.returncode != 0:
        raise Failed(f"test machine: `{command[:80]}` exited {done.returncode}: {done.stderr.decode(errors='replace').strip()[:500]}")
    return done.stdout.decode(errors="replace")


# -- Clash Verge and the GNOME proxy on the test machine -----------------------

# Records the state (once), pauses, restores. Kept as shell, so that the
# trap on the test machine can restore it even when this script is gone.
CLASH_FUNCTIONS = r"""
state_dir="$HOME/.cache/ainm-test"; mkdir -p "$state_dir"; chmod 700 "$state_dir"
exec 9>"$state_dir/lock"; flock -n 9 || { echo '@@BUSY another stack.py run is using the test machine'; exit 3; }
sock=""" + CLASH_SOCKET + r"""
export DBUS_SESSION_BUS_ADDRESS="${DBUS_SESSION_BUS_ADDRESS:-unix:path=/run/user/$(id -u)/bus}"
tun_state() { [ -S "$sock" ] && curl -s --max-time 5 --unix-socket "$sock" http://x/configs | python3 -c 'import json,sys;print(str(json.load(sys.stdin)["tun"]["enable"]).lower())' 2>/dev/null || echo absent; }
proxy_mode() { gsettings get org.gnome.system.proxy mode 2>/dev/null || echo absent; }
gnome_proxy() { gsettings list-recursively org.gnome.system.proxy 2>/dev/null | LC_ALL=C sort; }
pause_network() {
  state="$state_dir/clash-state-$1.json"
  # dconf keeps which keys were left at their defaults; the listing is what is compared
  (umask 077; dconf dump /system/proxy/ > "$state_dir/gnome-proxy-$1.dconf"; gnome_proxy > "$state_dir/gnome-proxy-$1.txt")
  printf '{"tun":"%s","proxy":"%s"}\n' "$(tun_state)" "$(proxy_mode)" > "$state"
  if [ -S "$sock" ]; then curl -s --max-time 5 --unix-socket "$sock" -X PATCH http://x/configs -d '{"tun":{"enable":false}}' -o /dev/null -w '' || true; fi
  gsettings set org.gnome.system.proxy mode none 2>/dev/null || true
  now_proxy=$(proxy_mode)
  if [ "$now_proxy" != "'none'" ] && [ "$now_proxy" != absent ]; then echo "@@PAUSE-FAILED GNOME proxy mode is still $now_proxy"; return 1; fi
  echo "@@PAUSED tun=$(tun_state) proxy=$now_proxy rules=$(ip rule | grep -c 2022)"
}
secret_get() { gdbus call --session --dest org.freedesktop.secrets --object-path "$1" --method org.freedesktop.DBus.Properties.Get "$2" "$3"; }
# The object paths of every item (no secret is read); fails when a listing fails.
keyring_items() {
  collections=$(secret_get /org/freedesktop/secrets org.freedesktop.Secret.Service Collections) || return 1
  for c in $(printf '%s' "$collections" | grep -o "/org/freedesktop/secrets/collection/[^']*"); do
    items=$(secret_get "$c" org.freedesktop.Secret.Collection Items) || return 1
    printf '%s' "$items" | grep -o "/org/freedesktop/secrets/collection/[^']*"
  done | LC_ALL=C sort
}
# The service attribute of an item, to say whose an unexpected item is.
item_service() { secret_get "$1" org.freedesktop.Secret.Item Attributes 2>/dev/null | grep -o "'service': '[^']*'" | head -1; }
record_keyring() {
  default=$(gdbus call --session --dest org.freedesktop.secrets --object-path /org/freedesktop/secrets --method org.freedesktop.Secret.Service.ReadAlias default 2>/dev/null | grep -o "/org/freedesktop/secrets/collection/[^']*")
  [ -n "$default" ] || { echo '@@KEYRING-FAILED no Secret Service with a default collection on the session bus'; return 1; }
  # a locked collection would make the program wait for the user to unlock it
  case "$(secret_get "$default" org.freedesktop.Secret.Collection Locked 2>/dev/null)" in *false*) ;; *) echo "@@KEYRING-FAILED the default collection $default is locked; sign in to the desktop to unlock it"; return 1;; esac
  listing=$(keyring_items) || { echo '@@KEYRING-FAILED the items could not be listed'; return 1; }
  (umask 077; printf '%s\n' "$listing" | grep . > "$state_dir/keyring-$1.txt"; printf '%s\n' "$2" > "$state_dir/keyring-service-$1")
  echo "@@KEYRING-RECORDED $(grep -c . "$state_dir/keyring-$1.txt") items"
}
restore_keyring() {
  for saved in "$state_dir"/keyring-*.txt; do
    [ -f "$saved" ] || continue
    run="${saved##*/keyring-}"; run="${run%.txt}"; service=$(cat "$state_dir/keyring-service-$run" 2>/dev/null)
    case "$service" in ainm-test-?*) ;; *) echo "@@KEYRING-RESTORE-FAILED run $run has no test service recorded"; continue;; esac
    deleted=0
    for item in $(gdbus call --session --dest org.freedesktop.secrets --object-path /org/freedesktop/secrets --method org.freedesktop.Secret.Service.SearchItems "{'service': '$service'}" 2>/dev/null | grep -o "/org/freedesktop/secrets/collection/[^']*"); do
      gdbus call --session --dest org.freedesktop.secrets --object-path "$item" --method org.freedesktop.Secret.Item.Delete >/dev/null 2>&1 && deleted=$((deleted + 1))
    done
    if ! now=$(keyring_items); then
      echo "@@KEYRING-RESTORE-FAILED $service: deleted $deleted; the items could not be listed"
    elif printf '%s\n' "$now" | grep . | cmp -s - "$saved"; then
      echo "@@KEYRING-RESTORED $service: deleted $deleted test items; $(grep -c . "$saved") items as recorded"; rm -f "$saved" "$state_dir/keyring-service-$run"
    else
      diffs=$(printf '%s\n' "$now" | grep . | diff "$saved" - | grep '^[<>]' | head -4 | while read -r side item; do echo "$side $item $(item_service "$item")"; done | tr '\n' ';')
      echo "@@KEYRING-RESTORE-FAILED $service: deleted $deleted; differs from the record (state in $saved; when the difference is not this program's, delete that file to accept it): $diffs"
    fi
  done
}
restore_network() {
  restore_keyring
  for state in "$state_dir"/clash-state-*.json; do
    [ -f "$state" ] || continue
    tun=$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["tun"])' "$state")
    proxy=$(python3 -c 'import json,sys;print(json.load(open(sys.argv[1]))["proxy"])' "$state")
    if [ "$tun" = true ] || [ "$tun" = false ]; then curl -s --max-time 5 --unix-socket "$sock" -X PATCH http://x/configs -d "{\"tun\":{\"enable\":$tun}}" -o /dev/null || true; fi
    saved="${state%.json}.txt"; saved="${saved/clash-state-/gnome-proxy-}"
    dump="${saved%.txt}.dconf"
    if [ -f "$dump" ]; then
      dconf reset -f /system/proxy/ 2>/dev/null; dconf load /system/proxy/ < "$dump" 2>/dev/null || true
    elif [ "$proxy" != absent ]; then gsettings set org.gnome.system.proxy mode "$proxy" 2>/dev/null || true; fi
    sleep 2
    now_tun=$(tun_state); now_proxy=$(proxy_mode)
    gnome_same=yes; if [ -s "$saved" ] && ! gnome_proxy | cmp -s - "$saved"; then gnome_same=no; fi
    if { [ "$tun" = absent ] || [ "$now_tun" = "$tun" ]; } && [ "$now_proxy" = "$proxy" ] && [ $gnome_same = yes ]; then
      echo "@@RESTORED tun=$now_tun proxy=$now_proxy gnome=$(grep -c . "$saved" 2>/dev/null || echo 0)keys rules=$(ip rule | grep -c 2022)"; rm -f "$state" "$saved" "$dump"
    else
      echo "@@RESTORE-FAILED want tun=$tun proxy=$proxy, have tun=$now_tun proxy=$now_proxy; GNOME settings as recorded: $gnome_same $(gnome_proxy | diff "$saved" - 2>/dev/null | grep '^[<>]' | grep -v password | head -6 | tr '\n' ';')"
    fi
  done
}
"""


def restore_network() -> None:
    """Restores whatever a run recorded and did not restore; says what it read back."""
    out = ssh(CLASH_FUNCTIONS + "restore_network", timeout=120, check=False)
    if "@@BUSY" in out:
        raise Failed("test machine: another stack.py run is using it")
    for line in out.splitlines():
        if line.startswith(("@@RESTORE", "@@KEYRING-RESTORE")):
            log(f"test machine: {line[2:]}")
            if line.startswith("@@RESTORE-FAILED"):
                raise Failed(f"test machine: Clash Verge or the proxy setting did not read back as it was: {line}")
            if line.startswith("@@KEYRING-RESTORE-FAILED"):
                raise Failed(f"test machine: the credential store did not read back as it was: {line}")


# -- the run -----------------------------------------------------------------


class Stack(e2e.Run):
    def __init__(self, args: argparse.Namespace) -> None:
        super().__init__()
        self.args = args
        self.module = (REPO / args.module).resolve()
        if not (self.module / "go.mod").is_file():
            raise Failed(f"{args.module} is not a Go module")
        self.network = ""
        self.tunnel: subprocess.Popen | None = None
        self.remote = ""
        self.secret_service = f"ainm-test-{self.id}"
        self.deadline = time.monotonic() + BUDGET_SECONDS

    # -- here ----------------------------------------------------------------

    def tags(self) -> list[str]:
        tags = (["stack"] if self.args.stack else []) + [t for t in self.args.tags.split(",") if t]
        return ["-tags", ",".join(tags)] if tags else []

    def vet(self) -> None:
        tags = self.tags()
        for goos, goarch in TARGETS:
            self.run(f"vet {goos}/{goarch}", ["go", "-C", str(self.module), "vet", *tags, "./..."], env={"GOOS": goos, "GOARCH": goarch, "CGO_ENABLED": "0"}, timeout=600)

    def build_tests(self) -> list[tuple[str, str]]:
        """Compiles one test binary per package that has tests. Returns (package dir, binary name)."""
        tags = self.tags()
        listed = self.run("list packages", ["go", "-C", str(self.module), "list", *tags, "-f", "{{.Dir}}\t{{len .TestGoFiles}}\t{{len .XTestGoFiles}}", "./..."], env={"GOOS": "linux", "GOARCH": "amd64"}, capture=True, timeout=300)
        out = self.tmp / "bin"
        out.mkdir()
        binaries = []
        for line in listed.splitlines():
            directory, tests, xtests = line.split("\t")
            if int(tests) + int(xtests) == 0:
                continue
            rel = os.path.relpath(directory, self.module)
            name = (rel.replace(os.sep, "_") if rel != "." else "root") + ".test"
            self.run(f"build {rel}", ["go", "test", "-c", *tags, "-o", str(out / name), "."], cwd=Path(directory), env={"GOOS": "linux", "GOARCH": "amd64", "CGO_ENABLED": "0"}, timeout=600)
            binaries.append((rel, name))
        if not binaries:
            raise Failed(f"{self.args.module}: no package has tests")
        return binaries

    def build_program(self) -> None:
        """With --desktop: the program of --program (MODULE by default), for the tests to start (bin/program)."""
        tags = self.tags()
        program = (REPO / self.args.program).resolve() if self.args.program else self.module
        if not (program / "go.mod").is_file():
            raise Failed(f"{program} is not a Go module")
        name = self.run("list program", ["go", "-C", str(program), "list", *tags, "-f", "{{.Name}}", "."], env={"GOOS": "linux", "GOARCH": "amd64"}, capture=True, timeout=300).strip()
        if name != "main":
            raise Failed(f"{program}: --desktop needs a program at the module's root, found package {name}")
        self.run("build program", ["go", "build", *tags, "-o", str(self.tmp / "bin" / "program"), "."], cwd=program, env={"GOOS": "linux", "GOARCH": "amd64", "CGO_ENABLED": "0"}, timeout=600)

    def kernel(self) -> tuple[Path, Path]:
        """The pinned archive (downloaded once into the cache) and the binary unpacked from it."""
        archive = MIHOMO_CACHE / MIHOMO_VERSION / MIHOMO_ARCHIVE
        if not archive.exists():
            archive.parent.mkdir(parents=True, exist_ok=True)
            url = f"https://github.com/MetaCubeX/mihomo/releases/download/{MIHOMO_VERSION}/{MIHOMO_ARCHIVE}"
            log(f"kernel: downloading {url}")
            with urllib.request.urlopen(url, timeout=120) as response:
                partial = archive.with_suffix(".part")
                partial.write_bytes(response.read())
                partial.rename(archive)
        if hashlib.sha256(archive.read_bytes()).hexdigest() != MIHOMO_SHA256:
            raise Failed(f"kernel: {archive} does not have the pinned SHA-256")
        binary = self.tmp / "mihomo"
        binary.write_bytes(gzip.decompress(archive.read_bytes()))
        binary.chmod(0o755)
        return archive, binary

    # -- the server stack ----------------------------------------------------

    def dk(self, step: str, *argv: str, timeout: int = 300) -> str:
        return self.run(step, [self.docker, *argv], capture=True, timeout=timeout)

    def address(self, container: str) -> str:
        return self.dk("inspect", "inspect", "-f", f'{{{{(index .NetworkSettings.Networks "{self.network}").IPAddress}}}}', container)

    def start_stack(self, binary: Path, remote_ports: set[int]) -> dict:
        users = self.args.users
        database_url = self.start_database()
        self.network = f"ainm-stack-{self.id}"
        self.dk("network", "network", "create", "--label", f"{e2e.LABEL}={self.id}", self.network)
        for image in (XUI_IMAGE, CADDY_IMAGE):
            if subprocess.run([self.docker, "image", "inspect", image], capture_output=True).returncode != 0:
                self.dk("pull", "pull", "--quiet", image, timeout=900)

        # The probe behind Caddy, which terminates TLS with a certificate of this run's CA.
        certs = self.tmp / "certs"
        certs.mkdir()
        self.certificates(certs)
        caddy = self.dk("caddy", "create", "--label", f"{e2e.LABEL}={self.id}", "--network", self.network, "--network-alias", PROBE_HOST, CADDY_IMAGE)
        (certs / "Caddyfile").write_text(f"{PROBE_HOST} {{\n tls /etc/caddy/probe.pem /etc/caddy/probe.key\n reverse_proxy anm-probe-{self.id}:8081 {{\n  header_up X-Forwarded-For {{remote_host}}\n }}\n}}\n")
        for name in ("Caddyfile", "probe.pem", "probe.key"):
            self.dk("caddy", "cp", str(certs / name), f"{caddy}:/etc/caddy/{name}")
        self.dk("caddy", "start", caddy)
        probe = self.dk("probe", "create", "--label", f"{e2e.LABEL}={self.id}", "--name", f"anm-probe-{self.id}", "--network", self.network,
                            "--env", "ANM_PROBE_LISTEN=0.0.0.0:8081", "--env", f"ANM_TRUSTED_PROXIES={self.address(caddy)}", "--entrypoint", "/anm-api", CADDY_IMAGE, "probe")
        self.dk("probe", "cp", str(binary), f"{probe}:/anm-api")
        self.dk("probe", "start", probe)

        # The egress hosts: 3x-ui panels on the stack's network, each with one inbound port published here.
        self.panel_seed(self.address(caddy))
        ports = self.ports(2 * users + 1, remote_ports)
        api_port, inbound_ports = ports[0], ports[1:]
        panels = [self.create_panel(i, port) for i, port in enumerate(inbound_ports)]
        with concurrent.futures.ThreadPoolExecutor(max_workers=8) as pool:
            panels = list(pool.map(self.ready_panel, panels))

        api = self.serve(binary, database_url, api_port)
        panels_file = self.tmp / "panels.json"
        panels_file.write_text(json.dumps(panels))
        panels_file.chmod(0o600)
        seed = self.tmp / "seed.json"
        self.run("seed", ["node", str(HERE / "seed.mjs")], cwd=HERE, timeout=900, env={
            "STACK_API": api, "STACK_FIRST_ADMIN": str(self.tmp / "first-admin.json"), "STACK_PANELS": str(panels_file), "STACK_USERS": str(users), "STACK_OUT": str(seed),
        })
        with urllib.request.urlopen(f"{api}/client/v1/signing-keys", timeout=10) as response:
            keys = json.load(response)["keys"]
        seeded = json.loads(seed.read_text())
        return {
            "schema": 1, "api_url": api, "probe_url": f"https://{PROBE_HOST}/", "probe_host": PROBE_HOST,
            "signing_keys": keys, "access_token_seconds": ACCESS_TOKEN_SECONDS, "admin": seeded["admin"], "users": seeded["users"],
            "ports": ports,
        }

    def certificates(self, certs: Path) -> None:
        o = lambda step, *argv: self.run(step, ["openssl", *argv], cwd=certs, capture=True, timeout=60)  # noqa: E731
        o("ca", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-keyout", "ca.key", "-out", "ca.pem", "-days", "2",
          "-subj", f"/CN=ainm stack CA {self.id}", "-addext", "basicConstraints=critical,CA:TRUE", "-addext", "keyUsage=critical,keyCertSign")
        o("probe certificate", "req", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-keyout", "probe.key", "-out", "probe.csr", "-subj", f"/CN={PROBE_HOST}")
        (certs / "ext").write_text(f"subjectAltName=DNS:{PROBE_HOST}\nextendedKeyUsage=serverAuth\n")
        o("probe certificate", "x509", "-req", "-in", "probe.csr", "-CA", "ca.pem", "-CAkey", "ca.key", "-CAcreateserial", "-days", "2", "-out", "probe.pem", "-extfile", "ext")
        (certs / "probe.key").chmod(0o644)  # read by Caddy in its container; the key dies with this run

    def ports(self, count: int, remote: set[int]) -> list[int]:
        chosen: list[int] = []
        while len(chosen) < count:
            port = e2e.free_port()
            if port not in remote and port not in chosen:
                chosen.append(port)
        return chosen

    def panel_seed(self, probe_ip: str) -> Path:
        """The panels' Xray template, as an operator sets it in 3x-ui: 3x-ui 3.12's default
        (xray-default.json), which blocks every private address, with one exception for the
        probe, which lives on the stack's private network."""
        template = json.loads((HERE / "xray-default.json").read_text())
        template.pop("inbounds", None)
        template["inbounds"] = [{"listen": "127.0.0.1", "port": 62789, "protocol": "tunnel", "settings": {"rewriteAddress": "127.0.0.1"}, "tag": "api"}]
        template["routing"]["rules"].insert(1, {"type": "field", "domain": [f"full:{PROBE_HOST}"], "outboundTag": "direct"})
        direct = next(o for o in template["outbounds"] if o.get("tag") == "direct")
        direct["settings"]["finalRules"].insert(0, {"action": "allow", "ip": [f"{probe_ip}/32"], "port": "443"})
        value = json.dumps(template).replace("'", "''")
        seed = self.tmp / "panel.sql"
        seed.write_text("CREATE TABLE settings (id integer primary key autoincrement, key text, value text);\n"
                        f"INSERT INTO settings(key,value) VALUES ('xrayTemplateConfig','{value}');\n")
        return seed

    def create_panel(self, index: int, port: int) -> dict:
        step = f"panel {index}"
        boot = """set -eu
/app/x-ui migrate-db -restore /tmp/panel.sql -out /etc/x-ui/x-ui.db
/app/x-ui setting -username stack-admin -password "$(cat /proc/sys/kernel/random/uuid)" -port 2053 -webBasePath / | grep -F "Username and password updated successfully" >/dev/null
exec /app/DockerEntrypoint.sh"""
        container = self.dk(step, "create", "--label", f"{e2e.LABEL}={self.id}", "--network", self.network, "--entrypoint", "/bin/sh", "--env", "XUI_ENABLE_FAIL2BAN=false",
                                "--publish", "127.0.0.1::2053", "--publish", f"127.0.0.1:{port}:{port}", XUI_IMAGE, "-ec", boot)
        self.panels.append(container)
        self.dk(step, "cp", str(self.tmp / "panel.sql"), f"{container}:/tmp/panel.sql")
        self.dk(step, "start", container)
        return {"index": index, "container": container, "port": port}

    def ready_panel(self, panel: dict) -> dict:
        step = f"panel {panel['index']}"
        container = panel["container"]
        address = subprocess.run([self.docker, "port", container, "2053/tcp"], capture_output=True, text=True, timeout=30).stdout.splitlines()[0]
        if not address.startswith("127.0.0.1:"):
            raise Failed(f"{step}: published on {address}, not on the loopback address only")

        def token(scope: str) -> str:
            out = subprocess.run([self.docker, "exec", container, "/app/x-ui", "setting", "-getApiToken", "-tokenName", f"stack-{scope}", "-tokenScope", scope], capture_output=True, text=True, timeout=60).stdout
            for line in out.splitlines():
                if line.strip().startswith("apiToken:") and line.split(":", 1)[1].strip():
                    return line.split(":", 1)[1].strip()
            raise Failed(f"{step}: no {scope} token was printed")

        direct = f"http://{address}"
        deadline = time.monotonic() + 120
        while True:
            try:
                admin = token("admin")
                request = urllib.request.Request(f"{direct}/panel/api/server/status", headers={"Authorization": f"Bearer {admin}"})
                with urllib.request.urlopen(request, timeout=5) as response:
                    if (json.load(response).get("obj") or {}).get("panelVersion", "").lstrip("v").startswith("3.12."):
                        break
            except (Failed, OSError, ValueError):
                pass
            if time.monotonic() > deadline:
                raise Failed(f"{step}: the panel did not become ready")
            time.sleep(1)
        egress = self.address(container)
        log(f"{step}: {direct}, inbound port {panel['port']}, egress {egress}")
        return {"name": f"stack-panel-{panel['index']}-{self.id}", "direct": direct, "adminToken": admin, "syncToken": token("node-sync"), "egress": egress, "port": panel["port"]}

    def serve(self, binary: Path, database_url: str, port: int) -> str:
        key_file = self.tmp / "master_key"
        key_file.write_text(__import__("base64").b64encode(secrets.token_bytes(32)).decode())
        key_file.chmod(0o600)
        env = {"ANM_DATABASE_URL": database_url, "ANM_MASTER_KEY_FILE": str(key_file)}
        self.run("migrate", [str(binary), "migrate", "up"], env=env, timeout=120)
        username = "root.admin"
        password = self.run("first admin", [str(binary), "admin", "create-superadmin", "--username", username], env=env, capture=True, timeout=60)
        first = self.tmp / "first-admin.json"
        first.touch(mode=0o600)
        first.write_text(json.dumps({"username": username, "password": password}))
        api = f"http://127.0.0.1:{port}"
        process = self.start("api", [str(binary), "serve"], env={
            **env, "ANM_LISTEN": f"127.0.0.1:{port}", "ANM_COOKIE_SECURE": "false", "GIN_MODE": "release",
            "ANM_CLIENT_API_HOSTS": "127.0.0.1", "ANM_PROBE_URL": f"https://{PROBE_HOST}/", "ANM_ACCESS_TOKEN_TTL_SECONDS": str(ACCESS_TOKEN_SECONDS),
        }, output=self.tmp / "api.log")
        self.wait_http("api", f"{api}/healthz", process)
        if not e2e.listens(process.pid, port):
            raise Failed(f"api: port {port} answers, but our process does not listen on it")
        return api

    # -- there ---------------------------------------------------------------

    def remote_ports(self) -> set[int]:
        out = ssh("ss -ltnH", timeout=30)
        return {int(m.group(1)) for m in re.finditer(r":(\d+)\s", out)}

    def upload(self, binaries: list[tuple[str, str]], archive: Path, kernel: Path, fixture: dict | None) -> None:
        uname = ssh("uname -m", timeout=30).strip()
        if uname != "x86_64":
            raise Failed(f"test machine: {uname}, the binaries are for x86_64")
        self.remote = ssh(f"mkdir -p {REMOTE_CACHE}/runs && chmod 700 {REMOTE_CACHE} && mktemp -d {REMOTE_CACHE}/runs/{self.id}-XXXXXX", timeout=30).strip()
        bundle = self.tmp / "upload.tar.gz"
        with tarfile.open(bundle, "w:gz") as tar:
            tar.add(self.module, arcname="src", filter=lambda info: None if any(part in (".git", "node_modules") for part in Path(info.name).parts) else info)
            tar.add(self.tmp / "bin", arcname="bin")
            tar.add(kernel, arcname="kernel/mihomo")
            tar.add(archive, arcname=f"cache/{MIHOMO_VERSION}/{MIHOMO_ARCHIVE}")
            if fixture is not None:
                tar.add(self.tmp / "certs" / "ca.pem", arcname="ca.pem")
                path = self.tmp / "fixture.json"
                path.write_text(json.dumps(fixture, indent=1))
                path.chmod(0o600)
                tar.add(path, arcname="fixture.json")
        ssh(f"tar -xzf - -C {shlex.quote(self.remote)} && chmod -R go-rwx {shlex.quote(self.remote)}", stdin=bundle.read_bytes(), timeout=600)
        log(f"test machine: {len(binaries)} test binaries, the kernel and {'the fixture' if fixture else 'no fixture'} in {self.remote}")

    def open_tunnels(self, ports: list[int], api: str) -> None:
        forwards = [arg for port in ports for arg in ("-R", f"127.0.0.1:{port}:127.0.0.1:{port}")]
        self.tunnel = self.start("tunnels", [*SSH, "-N", "-o", "ExitOnForwardFailure=yes", *forwards, HOST])
        deadline = time.monotonic() + 30
        while True:
            if self.tunnel.poll() is not None:
                raise Failed(f"tunnels: ssh exited with code {self.tunnel.returncode}")
            if ssh(f"curl -s -o /dev/null -w '%{{http_code}}' --max-time 3 {api}/healthz", check=False, timeout=30).strip() == "200":
                break
            if time.monotonic() > deadline:
                raise Failed("tunnels: the API did not answer on the test machine")
            time.sleep(1)
        log(f"tunnels: {len(ports)} ports of 127.0.0.1 here answer on the test machine's 127.0.0.1")

    def run_tests(self, binaries: list[tuple[str, str]]) -> None:
        r = shlex.quote(self.remote)
        # AINM_SYSPROXY_TEST: tests that change the system proxy run only where it is set (here and in CI)
        env = [f"AINM_MIHOMO_CACHE={r}/cache", f"AINM_KERNEL={r}/kernel/mihomo", f"TMPDIR={r}/tmp", "AINM_SYSPROXY_TEST=1"]
        if self.args.stack:
            env += [f"AINM_STACK_FIXTURE={r}/fixture.json", f"SSL_CERT_FILE={r}/certs.pem"]
        run_filter = f" -test.run {shlex.quote(self.args.run)}" if self.args.run else ""
        remaining = int(self.deadline - time.monotonic()) - 120
        if remaining < 60:
            raise Failed(f"no time left for the tests within {BUDGET_SECONDS}s")
        # a signal ends the script (bash would otherwise go on with the next binary after the handler)
        # Programs the tests started may outlive them (a window hides to the tray): stop everything run from the
        # run directory before restoring, so nothing changes the proxy or the credential store after the read-back.
        kill_run = f"kill_run() {{ for d in /proc/[0-9]*; do e=$(readlink $d/exe 2>/dev/null); c=$(readlink $d/cwd 2>/dev/null); case \"$e $c\" in *{self.remote}/*|*{self.remote}) kill -9 ${{d#/proc/}} 2>/dev/null && echo \"@@KILLED ${{d#/proc/}} $e\";; esac; done; sleep 1; }}"
        lines = [CLASH_FUNCTIONS, kill_run, "trap 'trap \"\" PIPE; kill_run; restore_network' EXIT", "trap 'exit 129' HUP INT TERM PIPE", f"mkdir -p {r}/tmp", f"end=$(( $(date +%s) + {remaining} ))"]
        if self.args.stack:
            lines.append(f"cat {r}/ca.pem /etc/ssl/certs/ca-certificates.crt > {r}/certs.pem")
            lines.append(f"python3 - {r}/fixture.json {r} <<'EOF'\nimport json,sys\np,r=sys.argv[1],sys.argv[2]\nf=json.load(open(p))\nf['ca_file']=r+'/ca.pem'\nf['kernel']={{'path':r+'/kernel/mihomo','sha256':'{self.kernel_sha}','version':'{MIHOMO_VERSION}'}}\njson.dump(f,open(p,'w'))\nEOF")
        # the GNOME session's bus and desktop, which an SSH login lacks
        lines.append("shell_pid=$(pgrep -u $(id -u) -x gnome-shell | head -1); session() { tr '\\0' '\\n' < /proc/$shell_pid/environ 2>/dev/null | sed -n \"s/^$1=//p\"; }")
        lines.append("desktop=$(session XDG_CURRENT_DESKTOP); bus=$(session DBUS_SESSION_BUS_ADDRESS)")
        lines.append("{ [ -n \"$desktop\" ] && [ -n \"$bus\" ]; } || { echo '@@NOSESSION'; exit 3; }; export DBUS_SESSION_BUS_ADDRESS=\"$bus\"")
        env += ["XDG_CURRENT_DESKTOP=\"$desktop\"", "DBUS_SESSION_BUS_ADDRESS=\"$bus\""]
        if self.args.desktop:
            # the session's display, which systemd keeps for the user's services
            lines.append("user_env() { systemctl --user show-environment 2>/dev/null | sed -n \"s/^$1=//p\"; }")
            lines.append("display=$(user_env DISPLAY); wayland=$(user_env WAYLAND_DISPLAY); xauth=$(user_env XAUTHORITY); session_type=$(user_env XDG_SESSION_TYPE)")
            lines.append("{ [ -n \"$display\" ] || [ -n \"$wayland\" ]; } || { echo '@@NOSESSION'; exit 3; }")
            env += ["DISPLAY=\"$display\"", "WAYLAND_DISPLAY=\"$wayland\"", "XAUTHORITY=\"$xauth\"", "XDG_SESSION_TYPE=\"$session_type\"", "XDG_RUNTIME_DIR=/run/user/$(id -u)",
                    "AINM_DESKTOP_TEST=1", f"AINM_DESKTOP_BIN={r}/bin/program", f"AINM_SECRET_SERVICE={self.secret_service}"]
            lines.append(f"record_keyring {self.id} {self.secret_service} || exit 4")
        lines.append(f"pause_network {self.id} || exit 4")
        for rel, name in binaries:
            lines.append(f"left=$(( end - $(date +%s) )); [ $left -gt {self.args.timeout} ] && left={self.args.timeout}; if [ $left -lt 60 ]; then echo '@@END {name} 124 no time left'; else "
                         f"echo '@@BEGIN {name}'; (cd {r}/src/{shlex.quote(rel)} && env {' '.join(env)} timeout $left {r}/bin/{name} 9>&- -test.v -test.count=1 -test.timeout=$(( left - 20 ))s{run_filter} 2>&1); echo \"@@END {name} $?\"; fi")
        script = "\n".join(lines) + "\n"
        log(f"test machine: running {len(binaries)} test binaries")
        process = subprocess.Popen([*SSH, HOST, "bash -s"], stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, start_new_session=True)
        self.steps.append(process)
        assert process.stdin and process.stdout
        process.stdin.write(script.encode())
        process.stdin.close()
        results: dict[str, int] = {}
        runs = skips = 0
        paused = restored = recorded = keyring = ""
        killed: list[str] = []
        for raw in process.stdout:
            line = raw.decode(errors="replace").rstrip("\n")
            print(f"    | {line}", flush=True)
            if line.startswith("@@BUSY"):
                raise Failed("test machine: another stack.py run is using it")
            if line.startswith("@@NOSESSION"):
                raise Failed("test machine: no GNOME session (gnome-shell) is running; nobody is signed in to the desktop")
            if line.startswith("@@END "):
                _, name, code = line.split()[:3]
                results[name] = int(code)
            elif line.startswith("=== RUN"):
                runs += 1
            elif line.lstrip().startswith("--- SKIP"):
                skips += 1
            elif line.startswith("@@PAUSE-FAILED"):
                paused = ""
                log(f"test machine: {line[2:]}")
            elif line.startswith("@@PAUSED"):
                paused = line
            elif line.startswith("@@RESTORE"):
                restored = line
            elif line.startswith(("@@KEYRING-RECORDED", "@@KEYRING-FAILED")):
                recorded = line
            elif line.startswith("@@KEYRING-RESTORE"):
                keyring = line
            elif line.startswith("@@KILLED"):
                killed.append(line[2:])
        process.wait()
        self.steps.remove(process)
        if self.args.desktop:
            if not recorded.startswith("@@KEYRING-RECORDED"):
                raise Failed(f"test machine: the credential store could not be recorded; no test ran: {recorded or 'no answer'}")
            if not keyring.startswith("@@KEYRING-RESTORED"):
                raise Failed(f"test machine: the credential store did not read back as recorded: {keyring or 'no answer'}")
            log(f"test machine: {recorded[2:]}; {keyring[2:]}")
        if not paused:
            raise Failed("test machine: the network was not paused; no test ran")
        if killed:
            raise Failed(f"test machine: processes the tests started were still running after them (killed before restoring): {killed[:5]}")
        if not restored.startswith("@@RESTORED"):
            raise Failed(f"test machine: Clash Verge or the proxy setting was not restored: {restored or 'no answer'}")
        log(f"test machine: {paused[2:]}; {restored[2:]}")
        failed = [name for _, name in binaries if results.get(name) != 0]
        if failed:
            raise Failed(f"tests failed: {', '.join(f'{n} (exit {results.get(n)})' for n in failed)}")
        if skips:
            raise Failed(f"{skips} tests were skipped; a skipped test is a failure here")
        if runs == 0:
            raise Failed("no test ran")
        log(f"tests passed: {runs} tests in {len(binaries)} binaries")

    def clean_remote(self) -> None:
        if not self.remote:
            return
        r = shlex.quote(self.remote)
        # Processes whose program or working directory is in the run directory: the test binaries and the kernels they started.
        find = f"for d in /proc/[0-9]*; do e=$(readlink $d/exe 2>/dev/null); c=$(readlink $d/cwd 2>/dev/null); case \"$e $c\" in *{self.remote}/*|*{self.remote}) echo ${{d#/proc/}} $e;; esac; done"
        out = ssh(f"{find} | while read p e; do kill -9 $p; echo killed $p $e; done; sleep 1; {find}; rm -rf {r}; test ! -e {r} && echo removed", check=False, timeout=60)
        for line in out.splitlines():
            if line.startswith("killed "):
                log(f"test machine: {line}")
        killed = [line for line in out.splitlines() if line.startswith("killed ")]
        left = [line for line in out.splitlines() if line and line != "removed" and not line.startswith("killed ")]
        self.remote = ""
        if "removed" not in out:
            raise Failed(f"test machine: the run directory could not be removed: {out[:300]}")
        if left:
            raise Failed(f"test machine: processes were left running: {left[:5]}")
        if killed:
            raise Failed(f"test machine: processes were left running after the tests (now killed): {killed[:5]}")
        log("test machine: run directory removed, nothing left running")

    def main(self) -> None:  # noqa: D102
        restore_network()  # a run that died earlier
        self.vet()
        binaries = self.build_tests()
        if self.args.desktop:
            self.build_program()
        archive, kernel = self.kernel()
        self.kernel_sha = hashlib.sha256(kernel.read_bytes()).hexdigest()
        fixture = None
        if self.args.stack:
            self.run("docker", [self.docker, "version", "--format", "{{.Server.Version}}"], capture=True, timeout=60)
            api_binary = self.build_api()
            fixture = self.start_stack(api_binary, self.remote_ports())
        self.upload(binaries, archive, kernel, fixture)
        if fixture is not None:
            self.open_tunnels(fixture.pop("ports"), fixture["api_url"])
        self.run_tests(binaries)

    def cleanup(self) -> None:
        problems = []
        for step in (self.clean_remote, restore_network):
            try:
                step()
            except Exception as error:  # noqa: BLE001 - every cleanup step runs
                problems.append(str(error))
        super().cleanup()
        if self.network:
            subprocess.run([self.docker, "network", "rm", self.network], capture_output=True)
            log(f"removed network {self.network}")
        if problems:
            raise Failed("; ".join(problems))


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("module", help="the Go module, relative to the repository (for example packages/clientcore)")
    parser.add_argument("--stack", action="store_true", help="start the server stack and build with -tags stack")
    parser.add_argument("--desktop", action="store_true", help="tests that open windows, the tray or the credential store: the session's display, the program, a test credential service")
    parser.add_argument("--program", default="", help="with --desktop: the Go module whose root program the tests start (default: MODULE)")
    parser.add_argument("--users", type=int, default=4, help="users to prepare (each gets two egress hosts)")
    parser.add_argument("--tags", default="", help="more build tags, comma-separated (for example sysproxy)")
    parser.add_argument("--run", default="", help="only tests matching this regular expression")
    parser.add_argument("--timeout", type=int, default=1200, help="seconds for each test binary")
    args = parser.parse_args()
    if args.program and not args.desktop:
        parser.error("--program needs --desktop")

    def interrupted(*_):
        raise KeyboardInterrupt

    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGHUP, interrupted)
    code = 1
    stack = None
    LOCAL_LOCK.parent.mkdir(parents=True, exist_ok=True)
    lock = open(LOCAL_LOCK, "w")
    try:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except OSError:
        log("FAILED: another stack.py run is in progress on this machine")
        return 1
    try:
        stack = Stack(args)
        log(f"run {stack.id}: {args.module}{' with the server stack' if args.stack else ''} on {HOST}")
        stack.main()
        code = 0
    except (Failed, e2e.StepFailed) as failure:
        log(f"FAILED: {failure}")
    except KeyboardInterrupt:
        log("FAILED: interrupted")
    except Exception as error:  # noqa: BLE001
        traceback.print_exc(file=sys.stdout)
        log(f"FAILED: unexpected {type(error).__name__}: {error}")
    finally:
        if stack is not None:
            try:
                stack.cleanup()
            except Failed as failure:
                log(f"FAILED: cleanup: {failure}")
                code = 1
    if code == 0:
        log(f"PASSED: {args.module}")
    return code


if __name__ == "__main__":
    sys.exit(main())
