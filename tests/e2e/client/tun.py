#!/usr/bin/env python3
"""Full-device (TUN) mode end to end, on the real test machines.

    python3 tests/e2e/client/tun.py

docs/plan/M4b-plan.md section 6 (E2E) and section 8; tunenv/ holds what is
deployed on the machines and TUN.md the machines' prerequisites. This
script:

  1. checks both machines first: the polkit rule, the desktop session and
     its credential store on Ubuntu; nothing of an earlier run is left
     (it removes leftovers, then requires a clean state);
  2. here: builds the Linux deb with `ci/desktop.py linux-amd64 --build-only`
     (the helper embedded with the kernel, its hash written into the
     program) and the API; starts PostgreSQL in Docker and the API, both on
     loopback addresses; the API's egress probe is https://ipinfo.io/
     (D-027: the node cannot reach the Ubuntu machine's public address);
  3. Windows node: 3x-ui 3.12 from its official release, SHA-256 pinned,
     installed only when missing; the panel listens on 127.0.0.1 only and
     the API reaches it through an SSH local forward; ops add one inbound
     on port 9443, the platform synchronises it (tunenv/seed.mjs);
  4. Ubuntu: `apt install` of the deb; a timer that runs `ainm-helper
     restore` if the run has not finished within 15 minutes; an SSH
     reverse tunnel makes the API answer on Ubuntu's 127.0.0.1;
  5. as ainm-tester, in the GNOME session: starts the installed program
     from its desktop entry and operates it with simulated mouse and
     keyboard (tunenv/ui.py: finds controls in the accessibility tree,
     acts only through xdotool), a screenshot after every step: signs in
     against this run's server, installs the service (pkexec), chooses
     TUN and connects;
  6. checks, connected through TUN: curl, which never reads the GNOME
     proxy, egresses through the node; with one regular user (decision 7
     A) the resolver is in the tunnel and a capture of eth0 does not carry
     a test name; with a second regular user, after reconnecting, the
     resolver is outside the tunnel (the capture does carry it), the
     settings and the DNS check say so; other users egress with Ubuntu's
     own address; the reverse tunnel keeps working;
  7. switches to the system proxy and back; kills the program with
     SIGKILL: the kernel stops and routes and rules are restored; removes
     the service in the program: nothing is left; `apt remove`;
  8. always cleans up: the program, the service, the package, the test
     users, the program's data and credential store items, this run's
     inbound on the node (3x-ui stays installed), and everything here;
     then reads both machines' state back.

It fails, and never skips, when a machine or Docker is not available or a
prerequisite is missing, when any check fails, or when something is left
behind. Screenshots and the run's notes are kept in
~/.cache/ainm-test/tun-runs/<run>/. The whole run stays within 1800 s.
"""
from __future__ import annotations

import base64
import concurrent.futures
import fcntl
import hashlib
import json
import re
import secrets
import shlex
import shutil
import signal
import subprocess
import sys
import threading
import time
import traceback
import urllib.request
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parent.parent.parent
ENV = HERE / "tunenv"
sys.path.insert(0, str(HERE.parent))
sys.path.insert(0, str(HERE))
import run as e2e  # noqa: E402  Docker, PostgreSQL, the API
import stack  # noqa: E402  the SSH options and the test machine lock

UBUNTU = "47.96.142.70"
TESTER = "ainm-tester"
WINDOWS = "118.31.65.98"
WINDOWS_USER = "administrator"
NODE_PORT = 9443
# The egress probe (D-027): answers JSON with the caller's address in "ip".
PROBE_URL = "https://ipinfo.io/"
# 3x-ui on the node: the official Windows release, pinned by SHA-256.
XUI_VERSION = "3.12.0"
XUI_ZIP = "x-ui-windows-amd64.zip"
XUI_URL = f"https://github.com/MHSanaei/3x-ui/releases/download/v{XUI_VERSION}/{XUI_ZIP}"
XUI_SHA256 = "bd5009fa0e197546d5e01b529c5479d7b01f22dce9e72087a03178363396fb7c"
XUI_CACHE = Path.home() / ".cache" / "ainm-test" / "3x-ui" / XUI_VERSION
# The package, as ci/desktop.py builds it (slug of mygo.json's name).
SLUG = "ai-network-manager"
PROGRAM = f"/opt/{SLUG}/{SLUG}"
DATA_DIR = "/home/ainm-tester/.config/AI Network Manager"
SECRET_SERVICE = "com.ainm.desktop"
# DevKit stops a check after 1800 s: the steps get BUDGET, the screenshots and the cleanup the rest.
BUDGET_SECONDS = 1380
SCREENSHOT_SECONDS = 60
CLEANUP_SECONDS = 300
FALLBACK_SECONDS = 900
RUNS = Path.home() / ".cache" / "ainm-test" / "tun-runs"
# Services that answer the caller's address as plain text, for the egress of users outside the tunnel
# (other services than the probe: the comparison does not rest on one of them alone).
ECHO = ["https://checkip.amazonaws.com", "https://icanhazip.com", "https://ifconfig.me/ip", "https://ip.3322.net"]
POLKIT_RULE = "/etc/polkit-1/rules.d/49-ainm-tester.rules"
POLKIT_TEXT = """// /etc/polkit-1/rules.d/49-ainm-tester.rules
polkit.addRule(function (action, subject) {
  if (action.id == "org.freedesktop.policykit.exec" && subject.user == "ainm-tester") {
    var p = action.lookup("program");
    if (p == "/opt/ai-network-manager/ainm-helper" || p == "/usr/lib/ainm/ainm-helper")
      return polkit.Result.YES;
  }
});
"""

# English names of the program's controls (apps/desktop/internal/ui/i18n_en.go).
T = {
    "advanced": "Advanced", "server": "Server address", "server_apply": "Use this server", "trust": "Fingerprints match, confirm",
    "user": "User name or email", "password": "Password", "remember": "Stay signed in (kept in the system credential store)", "sign_in": "Sign in",
    "pw_current": "Current (temporary) password", "pw_next": "New password", "pw_repeat": "New password again", "pw_submit": "Change password and continue",
    "connect": "Connect", "disconnect": "Disconnect", "connected": "Connected", "disconnected": "Disconnected",
    "nav_console": "Console", "nav_settings": "Settings", "nav_diag": "Diagnostics",
    "tun": "Full-device mode (TUN)", "system_proxy": "System proxy (default)", "install": "Install service", "remove": "Remove service", "remove_confirm": "Remove",
    "ready": "Ready v", "not_installed": "Not installed", "dns_note": "This computer has several users, so name lookups don't go through the proxy.",
    "method_tun": "Full-device (TUN)", "rerun": "Check all again", "dns_pass": "Resolved by the kernel", "dns_fail": "A test name was not resolved by the kernel",
}

# -- shell on the Ubuntu machine (as root) --------------------------------------

UBUNTU_FUNCTIONS = r"""
set -u
# The helper's kernel: the embedded Mihomo, unpacked as /var/lib/ainm/kernel-<sha256> (apps/helper/kernel_embed_linux.go).
kernel_pids() { for p in /proc/[0-9]*; do case "$(readlink $p/exe 2>/dev/null)" in /var/lib/ainm/*) echo ${p#/proc/};; esac; done; }
leftovers() {
  dpkg-query -W -f='${Status}' ai-network-manager 2>/dev/null | grep -q 'install ok installed' && echo 'package ai-network-manager installed'
  [ -e /opt/ai-network-manager ] && echo '/opt/ai-network-manager exists'
  [ -e /etc/systemd/system/ainm-helper.service ] && echo 'unit file ainm-helper.service'
  systemctl is-active --quiet ainm-helper.service && echo 'ainm-helper.service is active'
  for d in /usr/lib/ainm /etc/ainm /var/lib/ainm /run/ainm; do [ -e $d ] && echo "$d exists"; done
  ip link show ainm0 >/dev/null 2>&1 && echo 'interface ainm0'
  [ -n "$(ip route show table 2042 2>/dev/null)" ] && echo 'IPv4 routes in table 2042'
  [ -n "$(ip -6 route show table 2042 2>/dev/null)" ] && echo 'IPv6 routes in table 2042'
  ip rule | awk -F: '$1 >= 9041 && $1 <= 9052 { print "IPv4 rule " $0 }'
  ip -6 rule | awk -F: '$1 >= 9041 && $1 <= 9052 { print "IPv6 rule " $0 }'
  ls /usr/local/share/ca-certificates/ 2>/dev/null | grep '^ainm-e2e' | sed 's/^/test CA /'
  ls /etc/ssl/certs/ 2>/dev/null | grep '^ainm-e2e' | sed 's/^/test CA in the store /'
  getent passwd | awk -F: '$1 ~ /^ainm-e2e/ { print "test user " $1 }'
  systemctl list-units --all --no-legend --plain 'ainm-e2e-*' 2>/dev/null | awk '{ print "unit " $1 }'
  { [ -n "$(kernel_pids)" ] || pgrep -x mihomo >/dev/null; } && echo 'a mihomo process runs'
  pgrep -f '^/opt/ai-network-manager/' >/dev/null && echo 'the desktop program runs'
  [ -e /root/ainm-e2e ] && echo '/root/ainm-e2e exists'
  [ -e "/home/ainm-tester/.config/AI Network Manager" ] && echo "the program's data in ainm-tester's home"
  ls -d /home/ainm-tester/.cache/ainm-test/tun-* 2>/dev/null | sed 's/^/run directory /'
  true
}
# Regular users as the helper counts them (UID 1000-59999 with a login shell).
regular_users() { getent passwd | awk -F: '$3 >= 1000 && $3 <= 59999 && $7 !~ /(nologin|false)$/ { print $1 }' | sort | tr '\n' ' '; }
cleanup() {
  pkill -KILL -f '^/opt/ai-network-manager/ai-network-manager' && echo 'killed the desktop program'
  if [ -x /usr/lib/ainm/ainm-helper ]; then
    /usr/lib/ainm/ainm-helper uninstall >/dev/null 2>&1 && echo 'helper uninstalled' || { /usr/lib/ainm/ainm-helper restore >/dev/null 2>&1; /usr/lib/ainm/ainm-helper uninstall >/dev/null 2>&1 && echo 'helper restored and uninstalled' || echo 'CLEANUP-FAILED helper uninstall'; }
  elif [ -x /opt/ai-network-manager/ainm-helper ] && { ip link show ainm0 >/dev/null 2>&1 || ip rule | grep -q '^90[45][0-9]:'; }; then
    /opt/ai-network-manager/ainm-helper restore >/dev/null 2>&1 && echo 'network restored'
  fi
  # Rules the product left at its priorities after its own restore: recorded (the run fails), then removed so that
  # the test machine routes as before.
  for f in -4 -6; do
    left=$(ip $f rule | awk -F: '$1 >= 9041 && $1 <= 9052' | tr '\t\n' ' ;')
    if [ -n "$left" ]; then
      echo "CLEANUP-FAILED rules left after the helper's restore (IPv${f#-}): $left"
      for p in $(seq 9041 9052); do while ip $f rule del pref $p 2>/dev/null; do :; done; done
    fi
  done
  if [ -e /etc/systemd/system/ainm-helper.service ]; then
    systemctl disable --now ainm-helper.service >/dev/null 2>&1; rm -f /etc/systemd/system/ainm-helper.service; systemctl daemon-reload; echo 'removed a stray unit file'
  fi
  if dpkg-query -W -f='${Status}' ai-network-manager 2>/dev/null | grep -q 'install ok installed'; then
    DEBIAN_FRONTEND=noninteractive apt-get remove -y -q ai-network-manager >/dev/null 2>&1 && echo 'package removed' || echo 'CLEANUP-FAILED apt-get remove'
  fi
  for unit in $(systemctl list-units --all --no-legend --plain 'ainm-e2e-*' 2>/dev/null | awk '{ print $1 }'); do
    systemctl stop "$unit" >/dev/null 2>&1; systemctl reset-failed "$unit" >/dev/null 2>&1; echo "stopped $unit"
  done
  # A test CA: only runs before D-027 installed one (the probe was on this machine then).
  if ls /usr/local/share/ca-certificates/ainm-e2e-*.crt >/dev/null 2>&1; then
    rm -f /usr/local/share/ca-certificates/ainm-e2e-*.crt; update-ca-certificates --fresh >/dev/null 2>&1; echo 'test CA removed'
  fi
  for u in $(getent passwd | awk -F: '$1 ~ /^ainm-e2e/ { print $1 }'); do
    pkill -KILL -u "$u" 2>/dev/null; userdel -r "$u" >/dev/null 2>&1; echo "test user $u removed"
  done
  rm -rf /root/ainm-e2e /home/ainm-tester/.cache/ainm-test/tun-* "/home/ainm-tester/.config/AI Network Manager"
  true
}
"""

# -- shell on the Ubuntu machine (as ainm-tester): the session's bus -----------------

TESTER_FUNCTIONS = r"""
export DBUS_SESSION_BUS_ADDRESS="unix:path=/run/user/$(id -u)/bus"
secret_items() {
  gdbus call --session --dest org.freedesktop.secrets --object-path /org/freedesktop/secrets --method org.freedesktop.Secret.Service.SearchItems "{'service': '$1'}" 2>/dev/null | grep -o "/org/freedesktop/secrets/collection/[^']*"
}
keyring_state() {
  default=$(gdbus call --session --dest org.freedesktop.secrets --object-path /org/freedesktop/secrets --method org.freedesktop.Secret.Service.ReadAlias default 2>/dev/null | grep -o "/org/freedesktop/secrets/collection/[^']*")
  [ -n "$default" ] || { echo 'KEYRING no default collection'; return; }
  locked=$(gdbus call --session --dest org.freedesktop.secrets --object-path "$default" --method org.freedesktop.DBus.Properties.Get org.freedesktop.Secret.Collection Locked 2>/dev/null)
  case "$locked" in *false*) echo "KEYRING unlocked $default";; *) echo "KEYRING locked $default";; esac
}
keyring_clean() {
  n=0; for item in $(secret_items "$1"); do gdbus call --session --dest org.freedesktop.secrets --object-path "$item" --method org.freedesktop.Secret.Item.Delete >/dev/null 2>&1 && n=$((n + 1)); done
  echo "KEYRING-DELETED $n"
}
"""


def log(message: str) -> None:
    print(f"[tun] {message}", flush=True)


# What ssh says when the connection itself failed, before the command ran.
CONNECTION_FAILED = re.compile(r"kex_exchange_identification|Connection closed by .* port 22|Connection reset|Connection timed out|timed out during banner|mux_client|master failed|Broken pipe|Could not resolve|No route to host|Connection refused")


def jump(target: str) -> list[str]:
    """The Windows node is reached through the Ubuntu machine (its security group admits only that address)."""
    return ["-o", f"ProxyJump=root@{UBUNTU}"] if target.startswith(WINDOWS_USER) else []


class Failed(Exception):
    pass


class OutOfTime(Exception):
    pass


def fingerprint_lines(public_key: str) -> tuple[str, str]:
    """The trust dialog's two lines of the key's SHA-256 (as tests/e2e/client/app does)."""
    padded = public_key.rstrip("=")
    try:
        raw = base64.urlsafe_b64decode(padded + "=" * (-len(padded) % 4))
    except ValueError:
        raw = base64.b64decode(public_key)
    fp = hashlib.sha256(raw).hexdigest()
    groups = [fp[i:i + 4] for i in range(0, len(fp), 4)]
    half = (len(groups) + 1) // 2
    return " ".join(groups[:half]), " ".join(groups[half:])


def probe_ip(answer: str) -> str:
    """The "ip" of the probe's JSON answer (ipinfo.io prints it over several lines), or ""."""
    try:
        ip = json.loads(answer.strip()).get("ip")
        return ip if isinstance(ip, str) else ""
    except (ValueError, AttributeError):
        found = re.search(r'"ip"\s*:\s*"([0-9A-Fa-f.:]+)"', answer)
        return found.group(1) if found else ""


class Tun(e2e.Run):
    def __init__(self) -> None:
        super().__init__()
        self.deadline = time.monotonic() + BUDGET_SECONDS
        self.out = RUNS / self.id
        self.out.mkdir(parents=True, exist_ok=True)
        self.control = self.tmp / "cm"
        self.control.mkdir(mode=0o700)
        self.remote = f"/root/ainm-e2e/{self.id}"
        self.tester_dir = f"/home/ainm-tester/.cache/ainm-test/tun-{self.id}"
        self.kept: dict[str, subprocess.Popen] = {}
        self.restarts: dict[str, int] = {}
        self.stopping = False
        self.panel: dict = {}
        self.seed: dict = {}
        self.api = ""
        self.api_port = 0
        self.egress = ""
        self.ubuntu_ip = ""
        self.windows_before: dict = {}
        self.proxy_before = ""
        self.second_user = ""
        self.launches = 0
        self.notes: list[str] = []
        self.secrets: set[str] = set()

    # -- machines --------------------------------------------------------------

    def ssh_argv(self, target: str) -> list[str]:
        return [*stack.SSH, *jump(target), "-o", "ControlMaster=auto", "-o", f"ControlPath={self.control}/%C", "-o", "ControlPersist=900", target]

    def ssh(self, target: str, command: str, *, timeout: int = 120, check: bool = True, stdin: bytes | None = None) -> str:
        """Runs a command there. A connection that fails to open (or whose shared connection broke) is retried for up
        to three minutes: the path to both machines drops new SSH connections now and then (TUN.md); a command that
        ran and failed is not retried."""
        waited = 0
        while True:
            self.time_left(timeout if timeout < 60 else 30)
            try:
                done = subprocess.run([*self.ssh_argv(target), command], input=stdin, capture_output=True, timeout=timeout)
            except subprocess.TimeoutExpired:
                raise Failed(f"{target}: `{command.strip()[-80:]}` did not finish within {timeout}s") from None
            out = done.stdout.decode(errors="replace")
            err = done.stderr.decode(errors="replace")
            if done.returncode == 255 and not out and CONNECTION_FAILED.search(err) and waited < 180:
                subprocess.run(["ssh", "-O", "exit", "-o", f"ControlPath={self.control}/%C", target], capture_output=True, timeout=30)
                log(f"{target}: the connection failed ({err.strip().splitlines()[-1][:80]}); again in 15 s")
                time.sleep(15)
                waited += 15
                continue
            if check and done.returncode != 0:
                raise Failed(f"{target}: `{command.strip()[-100:]}` exited {done.returncode}: {self.scrub((err + out).strip()[-600:])}")
            return out

    def root(self, command: str, **kwargs) -> str:
        return self.ssh(f"root@{UBUNTU}", UBUNTU_FUNCTIONS + command, **kwargs)

    def tester(self, command: str, **kwargs) -> str:
        return self.ssh(f"{TESTER}@{UBUNTU}", TESTER_FUNCTIONS + command, **kwargs)

    def win(self, script: str, **kwargs) -> str:
        encoded = base64.b64encode(script.encode("utf-16-le")).decode()
        return self.ssh(f"{WINDOWS_USER}@{WINDOWS}", f"powershell -NoProfile -NonInteractive -EncodedCommand {encoded}", **kwargs)

    def scp(self, source: Path, target: str, *, timeout: int = 600) -> None:
        self.time_left(30)
        argv = ["scp", "-q", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", *jump(target), "-o", "ControlMaster=auto", "-o", f"ControlPath={self.control}/%C", "-o", "ControlPersist=900", str(source), target]
        for attempt in range(8):
            try:
                done = subprocess.run(argv, capture_output=True, timeout=timeout)
            except subprocess.TimeoutExpired:
                raise Failed(f"scp {source.name}: did not finish within {timeout}s") from None
            err = done.stderr.decode(errors="replace")
            if done.returncode == 0:
                return
            if not CONNECTION_FAILED.search(err) or attempt == 7:
                raise Failed(f"scp {source.name} -> {target}: {err.strip()[:300]}")
            log(f"scp {source.name}: the connection failed; again in 15 s")
            time.sleep(15)

    def keep(self, name: str, argv: list[str]) -> None:
        """Keeps an SSH forward open: started again when the connection drops (the path drops connections now and then)."""
        self.kept[name] = self.start(name, argv)

        def watch() -> None:
            while not self.stopping:
                process = self.kept[name]
                if process.poll() is not None and not self.stopping:
                    self.restarts[name] = self.restarts.get(name, 0) + 1
                    log(f"{name}: ssh exited with code {process.returncode}; opening it again")
                    time.sleep(5)
                    if not self.stopping:
                        self.kept[name] = self.start(name, argv)
                time.sleep(2)

        threading.Thread(target=watch, daemon=True).start()

    def time_left(self, need: int = 0) -> int:
        left = int(self.deadline - time.monotonic())
        if left < need:
            raise OutOfTime(f"the run's {BUDGET_SECONDS}s are used up")
        return left

    def scrub(self, text: str) -> str:
        for value in self.secrets:
            if value:
                text = text.replace(value, "***")
        return text

    def note(self, message: str) -> None:
        log(message)
        self.notes.append(message)

    # -- the program's window (tunenv/ui.py, as ainm-tester) ---------------------------

    def ui(self, *args: str, stdin: bytes | None = None, timeout: int = 120) -> object:
        command = " ".join(shlex.quote(a) for a in ["python3", f"{self.tester_dir}/ui.py", f"{self.tester_dir}/shots", *args])
        out = self.ssh(f"{TESTER}@{UBUNTU}", command, stdin=stdin, timeout=timeout, check=False)
        line = out.strip().splitlines()[-1] if out.strip() else "{}"
        try:
            answer = json.loads(line)
        except ValueError:
            answer = {"error": f"no answer: {out[-300:]}"}
        if "error" in answer:
            self.shot("failure", quiet=True)
            raise Failed(f"window: {' '.join(args[:2])}: {answer['error']}")
        return answer["ok"]

    def shot(self, name: str, *, quiet: bool = False) -> None:
        try:
            command = f"python3 {self.tester_dir}/ui.py {self.tester_dir}/shots shot {shlex.quote(name)}"
            out = self.ssh(f"{TESTER}@{UBUNTU}", command, timeout=60, check=not quiet)
            if not quiet:
                log(f"screenshot {json.loads(out.strip().splitlines()[-1])['ok']}")
        except (Failed, OutOfTime, ValueError, KeyError, IndexError):
            if not quiet:
                raise

    def click(self, name: str, role: str = "", seconds: int = 30) -> None:
        self.ui("click", name, role, str(seconds), timeout=seconds + 90)

    def wait(self, name: str, role: str = "", seconds: int = 30) -> dict:
        return self.ui("wait", name, role, str(seconds), timeout=seconds + 60)  # type: ignore[return-value]

    def present(self, name: str, role: str = "", seconds: int = 30) -> dict:
        """Until the node is in the window, whether in view or scrolled out of it (the settings page scrolls)."""
        return self.ui("present", name, role, str(seconds), timeout=seconds + 60)  # type: ignore[return-value]

    def show(self, name: str, role: str = "", seconds: int = 30) -> dict:
        """Until the node is in view, scrolling the page with the mouse wheel when needed."""
        return self.ui("show", name, role, str(seconds), timeout=seconds + 90)  # type: ignore[return-value]

    def gone(self, name: str, role: str = "", seconds: int = 30) -> None:
        self.ui("gone", name, role, str(seconds), timeout=seconds + 60)

    def fill(self, name: str, text: str, role: str = "") -> None:
        self.ui("fill", name, role, stdin=text.encode())

    def names(self) -> list[str]:
        return [n["name"] for n in self.ui("tree") if n["name"]]  # type: ignore[union-attr]

    # -- 1. both machines first ---------------------------------------------------------

    def check_machines(self) -> None:
        rule = self.root(f"cat {POLKIT_RULE} 2>/dev/null || true", timeout=30)
        if rule.strip() != POLKIT_TEXT.strip():
            raise Failed(f"Ubuntu: the polkit rule {POLKIT_RULE} is missing or differs from TUN.md; install it as root first "
                         "(without it pkexec would wait for an administrator's password in a dialog)")
        session = self.tester("pgrep -u $(id -u) -x gnome-shell >/dev/null && echo shell; tr '\\0' '\\n' < /proc/$(pgrep -u $(id -u) -x gnome-shell | head -1)/environ 2>/dev/null | grep -c '^DISPLAY=:'; keyring_state; "
                              "gsettings get org.gnome.desktop.session idle-delay; gsettings get org.gnome.desktop.screensaver lock-enabled", timeout=30)
        lines = session.split("\n")
        if "shell" not in lines or "1" not in lines:
            raise Failed(f"Ubuntu: {TESTER} has no GNOME session on an X display (see TUN.md): {session.strip()}")
        if "KEYRING unlocked" not in session:
            raise Failed(f"Ubuntu: {TESTER}'s credential store has no unlocked default collection (see TUN.md); the program would wait at a keyring prompt: {session.strip()}")
        if "uint32 0" not in session or "false" not in session:
            raise Failed(f"Ubuntu: the screen of {TESTER} blanks or locks when idle (see TUN.md): {session.strip()}")
        cleaned = self.root("cleanup", timeout=300)
        for line in cleaned.splitlines():
            log(f"Ubuntu, left from an earlier run: {line}")
        self.tester(f"keyring_clean {SECRET_SERVICE}", timeout=30)
        left = self.root("leftovers", timeout=60).strip()
        if left:
            raise Failed(f"Ubuntu is not clean before the run: {left}")
        users = self.root("regular_users", timeout=30).split()
        if users != [TESTER]:
            raise Failed(f"Ubuntu: the regular users are {users}; decision 7 A's single-user case needs {TESTER} alone")
        self.proxy_before = self.tester("gsettings list-recursively org.gnome.system.proxy | LC_ALL=C sort", timeout=30)
        self.ubuntu_ip = self.echo_ip("root")
        if self.ubuntu_ip != UBUNTU:
            raise Failed(f"Ubuntu egresses with {self.ubuntu_ip}, not {UBUNTU}")
        # The display may have blanked since: wake it (a no-op when it is on).
        self.root("loginctl unlock-sessions; true", timeout=30)
        self.tester("export DISPLAY=:0 XAUTHORITY=/run/user/$(id -u)/gdm/Xauthority; xset dpms force on 2>/dev/null; xset s reset 2>/dev/null; true", timeout=30)
        log(f"Ubuntu: polkit rule, GNOME session, unlocked credential store; clean; one regular user; egress {self.ubuntu_ip}")

    def echo_ip(self, user: str) -> str:
        """The address an outside service sees for traffic of `user` on Ubuntu (curl ignores the GNOME proxy)."""
        tries = " ".join(shlex.quote(u) for u in ECHO)
        command = f"for u in {tries}; do ip=$(runuser -u {user} -- env -u http_proxy -u https_proxy -u all_proxy curl -4 -s --noproxy '*' --max-time 8 \"$u\" | tr -d '[:space:]'); case \"$ip\" in *.*.*.*) echo \"$ip\"; exit 0;; esac; done; exit 1"
        out = self.root(command, timeout=60, check=False).strip()
        if not re.fullmatch(r"\d+\.\d+\.\d+\.\d+", out):
            raise Failed(f"no address service answered the egress of {user}: {out[:200]}")
        return out

    def windows_state(self) -> dict:
        out = self.win(f"if (Test-Path C:\\ainm\\xui.ps1) {{ & C:\\ainm\\xui.ps1 -Action state }} else {{ '{{\"version\":\"\",\"task\":\"absent\",\"panel\":[],\"port9443\":[]}}' }}", timeout=60)
        return json.loads(out.strip().splitlines()[-1])

    # -- 2. here ---------------------------------------------------------------------------

    def build_package(self) -> Path:
        self.run("deb", [sys.executable, str(REPO / "ci" / "desktop.py"), "linux-amd64", "--build-only"], timeout=900)
        manifest = json.loads((REPO / "ci" / ".artifact" / "manifest.json").read_text())
        debs = [p for p in manifest["packages"] if p["format"] == ".deb"]
        if len(debs) != 1 or not manifest.get("helper"):
            raise Failed(f"ci/desktop.py did not produce one deb with the helper: {[p['file'] for p in manifest['packages']]}")
        deb = REPO / "ci" / ".artifact" / debs[0]["file"]
        if hashlib.sha256(deb.read_bytes()).hexdigest() != debs[0]["sha256"]:
            raise Failed(f"{deb.name} does not have the manifest's SHA-256")
        if debs[0]["contents"].get("helper_sha256") != manifest["helper"]["sha256"]:
            raise Failed("the deb's helper is not the one whose hash was written into the program")
        copy = self.tmp / deb.name
        shutil.copy2(deb, copy)
        log(f"deb: {deb.name}, helper {manifest['helper']['file']} v{manifest['helper']['version']} SHA-256 {manifest['helper']['sha256'][:16]}…")
        return copy

    def start_api(self, binary: Path) -> None:  # noqa: D102 - the API as stack.py starts it, with the public probe
        database_url = self.start_database()
        key_file = self.tmp / "master_key"
        key_file.write_text(base64.b64encode(secrets.token_bytes(32)).decode())
        key_file.chmod(0o600)
        env = {"ANM_DATABASE_URL": database_url, "ANM_MASTER_KEY_FILE": str(key_file)}
        self.run("migrate", [str(binary), "migrate", "up"], env=env, timeout=120)
        password = self.run("first admin", [str(binary), "admin", "create-superadmin", "--username", "root.admin"], env=env, capture=True, timeout=60)
        self.secrets.add(password)
        first = self.tmp / "first-admin.json"
        first.touch(mode=0o600)
        first.write_text(json.dumps({"username": "root.admin", "password": password}))
        self.api_port = e2e.free_port()
        self.api = f"http://127.0.0.1:{self.api_port}"
        process = self.start("api", [str(binary), "serve"], env={
            **env, "ANM_LISTEN": f"127.0.0.1:{self.api_port}", "ANM_COOKIE_SECURE": "false", "GIN_MODE": "release",
            "ANM_CLIENT_API_HOSTS": "127.0.0.1", "ANM_PROBE_URL": PROBE_URL, "ANM_ACCESS_TOKEN_TTL_SECONDS": str(stack.ACCESS_TOKEN_SECONDS),
        }, output=self.api_log)
        self.wait_http("api", f"{self.api}/healthz", process)
        if not e2e.listens(process.pid, self.api_port):
            raise Failed(f"api: port {self.api_port} answers, but our process does not listen on it")

    # -- 3. the Windows node -----------------------------------------------------------------

    def ensure_node(self) -> None:
        self.win("New-Item -ItemType Directory -Force -Path C:\\ainm | Out-Null", timeout=60)
        self.scp(ENV / "xui.ps1", f"{WINDOWS_USER}@{WINDOWS}:C:/ainm/xui.ps1", timeout=120)
        self.windows_before = self.windows_state()
        log(f"Windows before: {self.windows_before}")
        if self.windows_before.get("port9443"):
            raise Failed(f"Windows: port {NODE_PORT} is already in use: {self.windows_before['port9443']}")
        zip_arg = ""
        if self.windows_before.get("version") != XUI_VERSION:
            archive = XUI_CACHE / XUI_ZIP
            if not archive.exists() or hashlib.sha256(archive.read_bytes()).hexdigest() != XUI_SHA256:
                archive.parent.mkdir(parents=True, exist_ok=True)
                log(f"3x-ui: downloading {XUI_URL}")
                with urllib.request.urlopen(XUI_URL, timeout=300) as response:
                    partial = archive.with_suffix(".part")
                    partial.write_bytes(response.read())
                if hashlib.sha256(partial.read_bytes()).hexdigest() != XUI_SHA256:
                    partial.unlink()
                    raise Failed(f"3x-ui: {XUI_URL} does not have the pinned SHA-256")
                partial.rename(archive)
            self.scp(archive, f"{WINDOWS_USER}@{WINDOWS}:C:/ainm/{XUI_ZIP}", timeout=900)
            zip_arg = f"-Zip C:\\ainm\\{XUI_ZIP} -Sha256 {XUI_SHA256}"
            log(f"3x-ui {XUI_VERSION}: not installed on the node ({self.windows_before.get('version') or 'nothing'}); installing")
        state = json.loads(self.win(f"& C:\\ainm\\xui.ps1 -Action ensure {zip_arg}", timeout=300).strip().splitlines()[-1])
        if zip_arg:
            self.win(f"Remove-Item -Force C:\\ainm\\{XUI_ZIP}", timeout=60)
        if state.get("version") != XUI_VERSION or state.get("panel") != ["127.0.0.1"]:
            raise Failed(f"Windows: 3x-ui is not ready as required: {state}")
        tokens = json.loads(self.win("& C:\\ainm\\xui.ps1 -Action tokens", timeout=120).strip().splitlines()[-1])
        self.secrets.update(tokens.values())
        port = e2e.free_port()
        self.keep("forward", [*stack.SSH, *jump(WINDOWS_USER), "-N", "-o", "ExitOnForwardFailure=yes", "-L", f"127.0.0.1:{port}:127.0.0.1:2053", f"{WINDOWS_USER}@{WINDOWS}"])
        direct = f"http://127.0.0.1:{port}"
        deadline = time.monotonic() + 90
        while True:
            try:
                request = urllib.request.Request(f"{direct}/panel/api/server/status", headers={"Authorization": f"Bearer {tokens['admin']}"})
                with urllib.request.urlopen(request, timeout=5) as response:
                    version = (json.load(response).get("obj") or {}).get("panelVersion", "")
                if version.lstrip("v").startswith("3.12."):
                    break
            except (OSError, ValueError):
                pass
            if time.monotonic() > deadline:
                raise Failed("Windows: the panel did not answer through the SSH forward")
            time.sleep(1)
        self.panel = {"direct": direct, "adminToken": tokens["admin"], "syncToken": tokens["node-sync"]}
        log(f"Windows: 3x-ui {version} on 127.0.0.1:2053, here at {direct}")

    def xui(self, path: str, body: dict | None = None) -> object:
        request = urllib.request.Request(f"{self.panel['direct']}/panel/api/{path}", method="GET" if body is None else "POST",
                                         data=None if body is None else json.dumps(body).encode(),
                                         headers={"Authorization": f"Bearer {self.panel['adminToken']}", "Content-Type": "application/json"})
        with urllib.request.urlopen(request, timeout=20) as response:
            answer = json.load(response)
        if not answer.get("success"):
            raise Failed(f"3x-ui {path}: {answer.get('msg')}")
        return answer.get("obj")

    def node_egress(self) -> str:
        """What the probe answers for the node: the expected egress of the allocation."""
        out = self.win(f"curl.exe -sS --ssl-no-revoke --max-time 20 -H 'Accept: application/json' {PROBE_URL} 2>&1", timeout=60, check=False)
        ip = probe_ip(out)
        if not ip:
            raise Failed(f"Windows: the probe {PROBE_URL} did not answer with an address: {out[:200]}")
        if ip != WINDOWS:
            raise Failed(f"the probe sees the node as {ip}, not {WINDOWS}")
        return ip

    def seed_data(self) -> None:
        panel_file = self.tmp / "panel.json"
        panel_file.touch(mode=0o600)
        panel_file.write_text(json.dumps(self.panel))
        out = self.tmp / "seed.json"
        self.run("seed", ["node", str(ENV / "seed.mjs")], cwd=ENV, timeout=300, env={
            "STACK_API": self.api, "STACK_FIRST_ADMIN": str(self.tmp / "first-admin.json"), "TUN_PANEL": str(panel_file),
            "TUN_NODE_ADDRESS": WINDOWS, "TUN_EGRESS": self.egress, "TUN_PORT": str(NODE_PORT), "TUN_RUN": self.id, "TUN_OUT": str(out),
        })
        self.seed = json.loads(out.read_text())
        self.secrets.add(self.seed["password"])

    # -- 4. Ubuntu -----------------------------------------------------------------------------

    def prepare_ubuntu(self, deb: Path) -> None:
        r = self.remote
        self.root(f"install -d -m 700 /root/ainm-e2e {r}", timeout=30)
        # The fallback: restore the network if the run has not finished within 15 minutes.
        restore = ("if [ -x /usr/lib/ainm/ainm-helper ]; then /usr/lib/ainm/ainm-helper restore; "
                   "elif [ -x /opt/ai-network-manager/ainm-helper ]; then /opt/ai-network-manager/ainm-helper restore; fi; "
                   "pkill -KILL -f ^/opt/ai-network-manager/ai-network-manager; true")
        self.root(f"systemd-run --quiet --unit ainm-e2e-restore-{self.id} --on-active={FALLBACK_SECONDS} --timer-property=AccuracySec=1s /bin/sh -c {shlex.quote(restore)}", timeout=30)
        log(f"Ubuntu: fallback timer ainm-e2e-restore-{self.id} runs `ainm-helper restore` in {FALLBACK_SECONDS}s unless the run ends first")
        self.scp(deb, f"root@{UBUNTU}:{r}/{deb.name}", timeout=900)
        out = self.root(f"DEBIAN_FRONTEND=noninteractive apt-get install -y -q {r}/{deb.name} 2>&1 | tail -3; "
                        f"dpkg-query -W -f='${{Status}} ${{Version}}' {SLUG}; echo; stat -c '%U %a %n' /opt/{SLUG}/ainm-helper {PROGRAM}", timeout=600)
        if "install ok installed" not in out or f"root 755 /opt/{SLUG}/ainm-helper" not in out:
            raise Failed(f"Ubuntu: apt install did not install the package as expected: {out[-400:]}")
        log(f"Ubuntu: apt installed {deb.name}; /opt/{SLUG}/ainm-helper is root's, 0755")
        self.tester(f"install -d -m 700 {self.tester_dir} {self.tester_dir}/shots", timeout=30)
        self.scp(ENV / "ui.py", f"{TESTER}@{UBUNTU}:{self.tester_dir}/ui.py", timeout=60)

    def open_tunnel(self) -> None:
        self.keep("tunnel", [*stack.SSH, "-N", "-o", "ExitOnForwardFailure=yes", "-R", f"127.0.0.1:{self.api_port}:127.0.0.1:{self.api_port}", f"{TESTER}@{UBUNTU}"])
        deadline = time.monotonic() + 60
        while not self.tunnel_works():
            if time.monotonic() > deadline:
                raise Failed("tunnel: the API did not answer on Ubuntu")
            time.sleep(1)
        log(f"tunnel: the API answers on Ubuntu's 127.0.0.1:{self.api_port}")

    def tunnel_works(self) -> bool:
        out = self.tester(f"curl -s -o /dev/null -w '%{{http_code}}' --max-time 5 {self.api}/healthz", check=False, timeout=30)
        return out.strip() == "200" and "tunnel" in self.kept and self.kept["tunnel"].poll() is None

    # -- network state on Ubuntu ----------------------------------------------------------------------

    def network(self) -> dict:
        out = self.root("ip -br link show ainm0 2>/dev/null | head -1; echo '--'; { ip rule; ip -6 rule; } | awk -F: '$1 >= 9041 && $1 <= 9052'; echo '--';"
                        " { ip route show table 2042; ip -6 route show table 2042; } 2>/dev/null | head -5; echo '--';"
                        " kernel_pids | head -1; echo '--'; systemctl is-active ainm-helper.service 2>/dev/null; true", timeout=30)
        link, rules, routes, kernel, service = (part.strip() for part in out.split("--\n"))
        return {"link": link, "rules": rules.splitlines(), "routes": routes.splitlines(), "kernel": kernel, "service": service}

    def wait_network(self, tun: bool, what: str, seconds: int = 30) -> dict:
        deadline = time.monotonic() + seconds
        while True:
            state = self.network()
            up = bool(state["link"]) and any(line.startswith("9042:") for line in state["rules"]) and bool(state["kernel"])
            down = not state["link"] and not state["rules"] and not state["routes"] and not state["kernel"]
            if (tun and up) or (not tun and down):
                return state
            if time.monotonic() > deadline:
                raise Failed(f"{what}: the network did not become {'TUN' if tun else 'restored'} within {seconds}s: {state}")
            time.sleep(1)

    def probe_as(self, user: str, proxy: str = "") -> str:
        flags = f"-x {shlex.quote(proxy)}" if proxy else "--noproxy '*'"
        out = self.root(f"runuser -u {user} -- env -u http_proxy -u https_proxy -u all_proxy curl -s --max-time 20 -H 'Accept: application/json' {flags} {PROBE_URL}", timeout=60, check=False)
        ip = probe_ip(out)
        if not ip:
            raise Failed(f"the probe did not answer {user}{' through ' + proxy if proxy else ''}: {out[:200]}")
        return ip

    def dns_capture(self, user: str) -> tuple[str, int, str]:
        """Looks a new name up as `user` through the system resolver while root captures eth0. Returns the name, the
        captured lines carrying it, and the first of them with the resolver's upstream servers (to say who sent them)."""
        label = f"ainm{secrets.token_hex(6)}"
        name = f"{label}.example.com"
        out = self.root(f"cap={self.remote}/dns-{label}.txt; timeout 14 tcpdump -i eth0 -n -l -A -s 0 'not port 22' > $cap 2>/dev/null & sleep 2; "
                        f"runuser -u {user} -- getent ahosts {name} >/dev/null; sleep 6; wait; grep -c {label} $cap; grep -m4 ' IP .*{label}' $cap | cut -c1-200; "
                        f"echo \"resolver upstream: $(resolvectl dns 2>/dev/null | tr '\\n' ';')\"", timeout=60, check=False)
        lines = out.strip().splitlines()
        count = int(lines[0]) if lines and lines[0].isdigit() else -1
        if count < 0:
            raise Failed(f"the capture on eth0 did not run: {out[:300]}")
        return name, count, " | ".join(line.strip() for line in lines[1:])

    # -- 5. the program -----------------------------------------------------------------------

    def launch(self) -> None:
        # As GNOME starts an app from its desktop entry: the entry's command, in a unit of the user's manager,
        # which holds the session's environment (display, desktop, language).
        self.launches += 1
        # A session left in the overview or app grid keeps the new window behind it, and clicks land on the
        # grid. Escape twice leaves the app grid, then the overview; on the plain desktop it does nothing.
        out = self.tester(f"pgrep -f '^{PROGRAM}' && {{ echo 'the program already runs'; exit 1; }}; "
                          "(export DISPLAY=:0 XAUTHORITY=/run/user/$(id -u)/gdm/Xauthority; xdotool key Escape; sleep 0.5; xdotool key Escape; sleep 0.5); "
                          f"exec=$(sed -n 's/^Exec=//p' /usr/share/applications/{SLUG}.desktop | head -1); [ \"$exec\" = {PROGRAM} ] || {{ echo \"desktop entry: Exec=$exec\"; exit 1; }}; "
                          f"systemd-run --user --collect --quiet --unit ainm-e2e-app-{self.id}-{self.launches} -E DBUS_SESSION_BUS_ADDRESS=$DBUS_SESSION_BUS_ADDRESS $exec && echo started", timeout=60)
        if "started" not in out:
            raise Failed(f"the program could not be started: {out.strip()}")
        self.ui("place", timeout=120)

    def pid(self) -> str:
        return self.tester(f"pgrep -u $(id -u) -f '^{PROGRAM}' | head -1", timeout=30, check=False).strip()

    def sign_in(self) -> None:
        self.wait(T["sign_in"], "push button", 60)
        self.shot("sign-in")
        self.click(T["advanced"])
        self.fill(T["server"], self.api)
        self.shot("server-entered")
        self.click(T["server_apply"])
        self.wait(T["trust"], "push button", 60)
        with urllib.request.urlopen(f"{self.api}/client/v1/signing-keys", timeout=10) as response:
            keys = json.load(response)["keys"]
        shown = " | ".join(self.names())
        for key in keys:
            first, second = fingerprint_lines(key["public_key"])
            if key["kid"] not in shown or first not in shown or second not in shown:
                raise Failed(f"the trust dialog does not show key {key['kid']} as {first!r} / {second!r}: {shown[:600]}")
        self.shot("trust-dialog")
        self.click(T["trust"], "push button")
        self.gone(T["trust"], "push button")
        self.fill(T["user"], self.seed["username"])
        self.fill(T["password"], self.seed["password"], "password text")
        remember = self.wait(T["remember"], "check box")
        if "checked" not in remember["states"]:
            self.click(T["remember"], "check box")
        if "checked" not in self.wait(T["remember"], "check box")["states"]:
            raise Failed("Stay signed in did not become checked")
        self.shot("signing-in")
        self.click(T["sign_in"], "push button")
        self.wait(T["pw_current"], "", 60)
        new_password = "Tun-" + secrets.token_hex(8) + "-Pw9"
        self.secrets.add(new_password)
        self.fill(T["pw_current"], self.seed["password"])
        self.fill(T["pw_next"], new_password)
        self.fill(T["pw_repeat"], new_password)
        self.shot("password-change")
        self.click(T["pw_submit"], "push button")
        self.wait(T["connect"], "push button", 90)
        self.shot("console")
        log("window: signed in against this run's server (keys confirmed by fingerprint), password changed")

    def install_service_and_choose_tun(self) -> None:
        self.click(T["nav_settings"])
        self.wait(T["tun"], "radio button")
        self.shot("settings")
        self.click(T["tun"], "radio button")
        self.wait(T["install"], "push button")
        self.shot("install-dialog")
        # The dialog's button (the settings row has one of the same name behind it): the last one.
        self.click_last(T["install"], "push button")
        # The service's row is below the method on a page that scrolls: in the window first, then brought into view.
        self.present(f"~{T['ready']}", "", 120)
        node = self.present(T["tun"], "radio button")
        if "checked" not in node["states"]:
            raise Failed(f"after installing the service, TUN is not the chosen method: {node}")
        self.show(f"~{T['ready']}")
        self.shot("service-installed")
        out = self.root("systemctl is-active ainm-helper.service; systemctl show -p User,Type,Restart,ProtectSystem,ProtectHome,NoNewPrivileges,CapabilityBoundingSet ainm-helper.service; "
                        "stat -c '%U %a %n' /usr/lib/ainm/ainm-helper /etc/ainm/helper.json /var/lib/ainm /run/ainm/helper.sock; "
                        "python3 -c 'import json;print(\"UID\",json.load(open(\"/etc/ainm/helper.json\"))[\"uid\"])'; "
                        "journalctl -u polkit --since -5min --no-pager | grep -c 'ainm-helper' ; true", timeout=30)
        if not out.startswith("active") or "root 755 /usr/lib/ainm/ainm-helper" not in out or "UID 1000" not in out or "ProtectSystem=strict" not in out:
            raise Failed(f"Ubuntu: the service installed from the window is not as expected:\n{out}")
        log(f"window: service installed through pkexec and TUN chosen ({out.splitlines()[0]}, registered UID 1000)")

    def click_last(self, name: str, role: str) -> None:
        nodes = [n for n in self.ui("tree") if n["name"] == name and n["role"] == role and n["box"] and "showing" in n["states"]]  # type: ignore[union-attr]
        if not nodes:
            raise Failed(f"no {role} {name!r}")
        x, y, w, h = nodes[-1]["box"]
        self.tester(f"export DISPLAY=:0 XAUTHORITY=/run/user/$(id -u)/gdm/Xauthority; xdotool mousemove --sync {x + w // 2} {y + h // 2} click 1", timeout=30)
        time.sleep(0.5)

    def connect(self, what: str) -> None:
        self.click(T["nav_console"])
        self.click(T["connect"], "push button")
        self.wait_connected(what)

    def wait_connected(self, what: str) -> None:
        deadline = time.monotonic() + 120
        while True:
            names = self.names()
            if T["disconnect"] in names and T["connected"] in names and self.egress in names:
                break
            if time.monotonic() > deadline:
                self.shot(f"{what}-not-connected", quiet=True)
                raise Failed(f"{what}: the console does not show Connected with egress {self.egress}: {names[:60]}")
            time.sleep(1)
        self.shot(f"{what}-connected")

    def disconnect(self, what: str) -> None:
        self.click(T["nav_console"])
        self.click(T["disconnect"], "push button")
        self.wait(T["connect"], "push button", 60)
        self.shot(f"{what}-disconnected")

    # -- 6. checks while connected through TUN ---------------------------------------------------

    def check_tun(self) -> None:
        state = self.wait_network(True, "TUN connected")
        names = self.names()
        if T["method_tun"] not in names:
            raise Failed(f"the console does not show the method {T['method_tun']!r}: {names[:60]}")
        got = self.probe_as(TESTER)
        if got != self.egress:
            raise Failed(f"curl as {TESTER} (no proxy) egresses with {got}, not the allocation's {self.egress}")
        proxy = self.tester("gsettings get org.gnome.system.proxy mode", timeout=30).strip()
        if proxy != "'none'":
            raise Failed(f"TUN set the GNOME proxy: mode {proxy}")
        self.note(f"TUN: ainm0 up ({state['link'].split()[1] if state['link'] else '?'}), rules {[r.split(':')[0] for r in state['rules']]}; "
                  f"curl as {TESTER} without a proxy egresses with {got} (the node); GNOME proxy mode none")

    def check_single_user(self) -> None:
        names = self.names()
        if T["dns_note"] in names:
            raise Failed("with one regular user the settings say name lookups are not proxied")
        rules = self.network()["rules"]
        resolver = self.root("id -u systemd-resolve", timeout=30).strip()
        if not any(r.startswith("9041:") and f"uidrange {resolver}-{resolver}" in r for r in rules):
            raise Failed(f"with one regular user, no 9041 rule names the resolver's UID {resolver}: {rules}")
        name, count, sample = self.dns_capture(TESTER)
        if count != 0:
            raise Failed(f"decision 7 A, one user: {count} captured lines on eth0 carry the test name {name}: {sample}")
        self.diagnostics(expect_dns=True, what="single-user")
        self.note(f"decision 7 A, one regular user: the resolver (UID {resolver}) is in the tunnel; eth0 carried 0 packets with {name}; DNS check: {T['dns_pass']}")

    def check_multi_user(self) -> None:
        self.second_user = f"ainm-e2e-{self.id[:6]}"
        self.root(f"useradd -m -s /bin/bash {self.second_user} && echo added", timeout=30)
        users = self.root("regular_users", timeout=30).split()
        if sorted(users) != sorted([TESTER, self.second_user]):
            raise Failed(f"the regular users are {users}")
        self.disconnect("multi-user")
        self.wait_network(False, "disconnected")
        self.connect("multi-user")
        self.wait_network(True, "reconnected with two users")
        resolver = self.root("id -u systemd-resolve", timeout=30).strip()
        rules = self.network()["rules"]
        if any(r.startswith("9041:") and f"uidrange {resolver}-{resolver}" in r for r in rules):
            raise Failed(f"with two regular users the resolver's UID {resolver} is still in a 9041 rule: {rules}")
        self.click(T["nav_settings"])
        self.present(T["dns_note"], "", 30)
        self.show(T["dns_note"])
        self.shot("multi-user-dns-note")
        name, count, _ = self.dns_capture(TESTER)
        if count == 0:
            raise Failed(f"with two users, the lookup of {name} did not show on eth0: the resolver should be outside the tunnel")
        self.diagnostics(expect_dns=False, what="multi-user")
        own = self.echo_ip(self.second_user)
        if own != self.ubuntu_ip:
            raise Failed(f"the other user {self.second_user} egresses with {own}, not Ubuntu's {self.ubuntu_ip}")
        root_ip = self.echo_ip("root")
        tester_ip = self.echo_ip(TESTER)
        if root_ip != self.ubuntu_ip or tester_ip != self.egress:
            raise Failed(f"egress: root {root_ip} (want {self.ubuntu_ip}), {TESTER} {tester_ip} (want {self.egress})")
        if self.probe_as(TESTER) != self.egress:
            raise Failed("after reconnecting, the probe does not see the node")
        if not self.tunnel_works():
            raise Failed("the SSH reverse tunnel to the development machine stopped working under TUN")
        self.note(f"two regular users: the resolver is outside the tunnel; eth0 carried {count} packets with {name}; settings: {T['dns_note']!r}; "
                  f"DNS check: {T['dns_fail']}; {self.second_user} and root egress with {own}, {TESTER} with {tester_ip}; the SSH reverse tunnel answers")

    def diagnostics(self, *, expect_dns: bool, what: str) -> None:
        self.click(T["nav_diag"])
        self.click(T["rerun"], "push button", 60)
        deadline = time.monotonic() + 120
        want = T["dns_pass"] if expect_dns else T["dns_fail"]
        selected = False
        while True:
            names = self.names()
            if any(want in n for n in names) and not any("Checking" in n for n in names):
                break
            if not selected and any(n.startswith("Verdict:") for n in names) and not any("Checking" in n for n in names):
                # The detail panel shows the egress check first; the DNS result shows once its row is chosen.
                self.click("DNS")
                selected = True
            if time.monotonic() > deadline:
                self.shot(f"{what}-diagnostics", quiet=True)
                raise Failed(f"{what}: the DNS check does not say {want!r}: {names[:80]}")
            time.sleep(2)
        if expect_dns and any(T["dns_fail"] in n for n in names):
            raise Failed(f"{what}: the diagnostics say {T['dns_fail']!r}")
        self.shot(f"{what}-diagnostics")

    # -- 7. switch, kill, remove ------------------------------------------------------------------

    def switch_and_back(self) -> None:
        self.click(T["nav_settings"])
        self.click(T["system_proxy"], "radio button")
        self.wait_network(False, "switched to the system proxy", 60)
        self.click(T["nav_console"])
        self.wait_connected("system-proxy")
        out = self.tester("gsettings get org.gnome.system.proxy mode; gsettings get org.gnome.system.proxy.http host; gsettings get org.gnome.system.proxy.http port", timeout=30).split()
        if out[0] != "'manual'":
            raise Failed(f"system proxy mode: the GNOME proxy is {out}")
        proxy = f"http://{out[1].strip(chr(39))}:{out[2]}"
        got = self.probe_as(TESTER, proxy)
        if got != self.egress:
            raise Failed(f"through the system proxy {proxy} the probe sees {got}")
        self.note(f"switched to the system proxy: ainm0, table 2042 and rules 9041-9052 gone, GNOME proxy {proxy}, egress {got}")
        self.click(T["nav_settings"])
        self.click(T["tun"], "radio button")
        self.wait_network(True, "switched back to TUN", 60)
        self.click(T["nav_console"])
        self.wait_connected("back-to-tun")
        proxy_mode = self.tester("gsettings get org.gnome.system.proxy mode", timeout=30).strip()
        if proxy_mode != "'none'" or self.probe_as(TESTER) != self.egress:
            raise Failed(f"back in TUN: GNOME proxy {proxy_mode}, or the probe does not see the node")
        self.note("switched back to TUN: ainm0 up, the GNOME proxy restored to none, egress through the node")

    def kill_program(self) -> None:
        pid = self.pid()
        if not pid:
            raise Failed("the program does not run")
        self.root(f"kill -9 {pid}", timeout=30)
        state = self.wait_network(False, "after SIGKILL of the program", 30)
        if state["service"] != "active":
            raise Failed(f"after the program was killed the service is {state['service']}")
        self.shot("after-sigkill")
        self.note(f"SIGKILL of the program (pid {pid}): the helper stopped the kernel; ainm0, table 2042 and rules 9041-9052 (IPv4 and IPv6) gone; the service stays active")

    def remove_service(self) -> None:
        self.launch()
        self.wait(T["connect"], "push button", 90)
        self.shot("restarted-signed-in")
        self.click(T["nav_settings"])
        self.click(T["remove"], "push button")
        self.wait(T["remove_confirm"], "push button")
        self.shot("remove-dialog")
        self.click(T["remove_confirm"], "push button")
        self.present(T["not_installed"], "", 120)
        self.show(T["not_installed"])
        self.shot("service-removed")
        left = [line for line in self.root("leftovers", timeout=60).splitlines()
                if line.startswith(("unit file", "ainm-helper.service", "/usr/lib/ainm", "/etc/ainm", "/var/lib/ainm", "/run/ainm", "interface", "IPv4", "IPv6", "a mihomo"))]
        if left:
            raise Failed(f"after removing the service in the window, left behind: {left}")
        self.note("removed the service in the window: no unit, /usr/lib/ainm, /etc/ainm, /var/lib/ainm, ainm0, table 2042 or rules 9041-9052 (IPv4 and IPv6)")
        pid = self.pid()
        self.tester(f"kill -TERM {pid}; for i in $(seq 20); do kill -0 {pid} 2>/dev/null || exit 0; sleep 0.5; done; exit 1", timeout=60)
        out = self.root(f"DEBIAN_FRONTEND=noninteractive apt-get remove -y -q {SLUG} 2>&1 | tail -2; dpkg-query -W -f='${{Status}}' {SLUG} 2>/dev/null; echo; ls /opt/{SLUG} 2>&1 | head -2", timeout=300)
        if "install ok installed" in out or "No such file" not in out:
            raise Failed(f"apt remove left the package: {out[-300:]}")
        self.note(f"the program quit on SIGTERM; apt remove {SLUG}: package and /opt/{SLUG} gone")

    # -- the run -----------------------------------------------------------------------------------

    def main(self) -> None:  # noqa: D102
        for tool in ("ssh", "scp", "node", "go", self.docker):
            if shutil.which(tool) is None:
                raise Failed(f"{tool} is not available here")
        self.run("docker", [self.docker, "version", "--format", "{{.Server.Version}}"], capture=True, timeout=60)
        self.check_machines()
        with concurrent.futures.ThreadPoolExecutor(max_workers=3) as pool:
            deb = pool.submit(self.build_package)
            api = pool.submit(self.build_api)
            node = pool.submit(self.ensure_node)
            api_binary = api.result()
            node.result()
            self.start_api(api_binary)
            deb_file = deb.result()
        self.prepare_ubuntu(deb_file)
        self.egress = self.node_egress()
        log(f"the probe {PROBE_URL} sees the node as {self.egress}")
        self.seed_data()
        self.open_tunnel()

        log("step: start the program, sign in")
        self.launch()
        self.sign_in()
        log("step: install the service in the window, choose TUN, connect")
        self.install_service_and_choose_tun()
        self.connect("tun")
        self.check_tun()
        log("step: decision 7 A, one regular user")
        self.check_single_user()
        log("step: decision 7 A, two regular users")
        self.check_multi_user()
        self.root(f"pkill -KILL -u {self.second_user}; userdel -r {self.second_user} >/dev/null 2>&1; echo removed", timeout=30)
        log("step: system proxy and back")
        self.switch_and_back()
        log("step: SIGKILL")
        self.kill_program()
        log("step: remove the service in the window, apt remove")
        self.remove_service()

    def cleanup(self) -> None:
        signal.alarm(0)
        problems: list[str] = []
        self.deadline = time.monotonic() + CLEANUP_SECONDS
        if self.panel:
            try:
                for inbound in self.xui("inbounds/list") or []:  # type: ignore[union-attr]
                    if str(inbound.get("remark", "")).startswith("ainm-tun-"):
                        self.xui(f"inbounds/del/{inbound['id']}", {})
                        log(f"Windows: deleted inbound {inbound['remark']}")
                left = [i.get("remark") for i in self.xui("inbounds/list") or [] if str(i.get("remark", "")).startswith("ainm-tun-")]  # type: ignore[union-attr]
                if left:
                    problems.append(f"Windows: inbounds left: {left}")
            except Exception as error:  # noqa: BLE001 - every cleanup step runs
                problems.append(f"Windows inbound: {error}")
        # Ubuntu is cleaned whatever happened before: check_machines may have changed it too.
        try:
            for line in self.root("cleanup", timeout=240).splitlines():
                log(f"Ubuntu cleanup: {line}")
                if line.startswith("CLEANUP-FAILED"):
                    problems.append(f"Ubuntu: {line}")
            deleted = self.tester(f"systemctl --user stop 'ainm-e2e-*' 2>/dev/null; systemctl --user reset-failed 'ainm-e2e-*' 2>/dev/null; keyring_clean {SECRET_SERVICE}", timeout=60).strip()
            log(f"Ubuntu: {deleted} credential store items of {SECRET_SERVICE}")
            left = self.root("leftovers", timeout=60).strip()
            left_items = self.tester(f"secret_items {SECRET_SERVICE} | wc -l", timeout=30).strip()
            user_units = self.tester("systemctl --user list-units --all --no-legend --plain 'ainm-e2e-*' | awk '{ print $1 }'", timeout=30).split()
            if user_units:
                problems.append(f"Ubuntu: units of {TESTER}'s manager left: {user_units}")
            users = self.root("regular_users", timeout=30).split()
            proxy = self.tester("gsettings list-recursively org.gnome.system.proxy | LC_ALL=C sort", timeout=30)
            if left:
                problems.append(f"Ubuntu: left behind: {left}")
            if left_items != "0":
                problems.append(f"Ubuntu: {left_items} credential store items of {SECRET_SERVICE} left")
            if users != [TESTER]:
                problems.append(f"Ubuntu: regular users {users}")
            if self.proxy_before and proxy != self.proxy_before:
                problems.append("Ubuntu: the GNOME proxy settings of ainm-tester differ from before the run")
            if not problems:
                log(f"Ubuntu after: clean (no package, service, program data, test user, ainm0, table 2042, IPv4 or IPv6 rules 9041-9052); regular users {users}; GNOME proxy as before")
        except Exception as error:  # noqa: BLE001
            problems.append(f"Ubuntu: {error}")
        try:
            after = self.windows_state()
            log(f"Windows after: {after}")
            if after.get("port9443"):
                problems.append(f"Windows: port {NODE_PORT} is still in use: {after['port9443']}")
            if self.windows_before and (after.get("version") != XUI_VERSION or after.get("panel") != ["127.0.0.1"]):
                problems.append(f"Windows: 3x-ui is not as left: {after}")
        except Exception as error:  # noqa: BLE001
            problems.append(f"Windows: {error}")
        self.stopping = True
        super().cleanup()
        for target in (f"root@{UBUNTU}", f"{TESTER}@{UBUNTU}", f"{WINDOWS_USER}@{WINDOWS}"):
            subprocess.run(["ssh", "-O", "exit", "-o", f"ControlPath={self.control}/%C", target], capture_output=True, timeout=30)
        if problems:
            raise Failed("; ".join(self.scrub(p) for p in problems))


def main() -> int:
    def interrupted(*_):
        raise KeyboardInterrupt

    def out_of_time(*_):
        raise OutOfTime(f"the run took longer than {BUDGET_SECONDS}s")

    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGHUP, interrupted)
    signal.signal(signal.SIGALRM, out_of_time)
    stack.LOCAL_LOCK.parent.mkdir(parents=True, exist_ok=True)
    lock = open(stack.LOCAL_LOCK, "w")
    try:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except OSError:
        log("FAILED: another stack.py or tun.py run is in progress on this machine")
        return 1
    code = 1
    run = None
    try:
        run = Tun()
        signal.alarm(BUDGET_SECONDS)
        log(f"run {run.id}: Ubuntu {UBUNTU} (client), Windows {WINDOWS} (node), probe {PROBE_URL}; screenshots in {run.out}")
        run.main()
        code = 0
    except (Failed, OutOfTime, e2e.StepFailed) as failure:
        log(f"FAILED: {run.scrub(str(failure)) if run else failure}")
    except KeyboardInterrupt:
        log("FAILED: interrupted")
    except Exception as error:  # noqa: BLE001
        traceback.print_exc(file=sys.stdout)
        log(f"FAILED: unexpected {type(error).__name__}: {error}")
    finally:
        if run is not None:
            try:
                pull_screenshots(run)
                run.cleanup()
            except Exception as failure:  # noqa: BLE001
                log(f"FAILED: cleanup: {failure}")
                code = 1
            (run.out / "notes.txt").write_text("\n".join(run.notes) + "\n")
    if code == 0 and run is not None:
        log("checked:")
        for line in run.notes:
            log(f"  - {line}")
        log(f"PASSED: TUN end to end on {UBUNTU} through {WINDOWS}; screenshots in {run.out}")
    return code


def pull_screenshots(run: Tun) -> None:
    """Copies the screenshots of the run directory on Ubuntu here, before the cleanup removes it."""
    try:
        signal.alarm(0)
        run.deadline = time.monotonic() + SCREENSHOT_SECONDS
        listing = run.ssh(f"{TESTER}@{UBUNTU}", f"ls {run.tester_dir}/shots 2>/dev/null", timeout=20, check=False).split()
        if listing:
            data = subprocess.run([*run.ssh_argv(f"{TESTER}@{UBUNTU}"), f"tar -C {run.tester_dir}/shots -cf - ."], capture_output=True, timeout=30).stdout
            subprocess.run(["tar", "-C", str(run.out), "-xf", "-"], input=data, capture_output=True, timeout=30)
        log(f"{len(list(run.out.glob('*.png')))} screenshots in {run.out}")
    except Exception as error:  # noqa: BLE001
        log(f"screenshots could not be copied: {error}")


if __name__ == "__main__":
    sys.exit(main())
