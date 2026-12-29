# Full-device (TUN) end to end: `tun.py`

`python3 tests/e2e/client/tun.py` runs the end-to-end test of docs/plan/M4b-plan.md section 6 (E2E). It uses the test machines of section 8 (D-026) and the public probe of D-027. It takes no arguments and no environment variables. It exits 0 only when every step passed and both machines read back clean. The run's docstring lists the steps.

## Machines

| Role | Host | Reached as |
|---|---|---|
| Server: PostgreSQL in Docker, the API | this development machine, loopback addresses only | — |
| Linux client | Ubuntu 24.04, `47.96.142.70` | `root@` (setup, checks, captures); `ainm-tester@` (the desktop session, the SSH reverse tunnel) |
| Proxy node | Windows Server 2022, `118.31.65.98` | `administrator@`, **through Ubuntu as a jump host** (`ssh -J root@47.96.142.70 …`). Its security group admits only `47.96.142.70`. Key authentication only. |
| Egress probe | `https://ipinfo.io/` | from the client (through the node) and from the node itself |

The traffic path:
1. The client on Ubuntu sends traffic into the TUN interface `ainm0`.
2. The kernel forwards it to the Windows node's inbound on port 9443 (VMess over TCP).
3. The node sends it on to the probe `https://ipinfo.io/`, which answers JSON with the caller's address in `ip`, so the probe sees the node's address.

Why a public probe (D-027): both hosts are in the same VPC, and the node cannot reach Ubuntu's public address, so the probe cannot run on Ubuntu. No test CA is installed any more. A probe URL with a port (`probe_port`) is covered by the helper's and the client core's unit tests, not here.

All machines are reached with the current user's SSH key. No password is used, written or printed.

## Prerequisites, set up once

### Ubuntu (as root)

1. The polkit rule below, verbatim, in `/etc/polkit-1/rules.d/49-ainm-tester.rules` (root, 0644).
   - It lets `ainm-tester` run only the two root-owned helper paths through `pkexec` without a password.
   - It gives that user no other root rights.
   - `tun.py` compares the file with this text and stops at once, saying so, when it is missing or differs. It never waits at an authentication dialog.
   - It stays on the machine after the run.

   ```js
   // /etc/polkit-1/rules.d/49-ainm-tester.rules
   polkit.addRule(function (action, subject) {
     if (action.id == "org.freedesktop.policykit.exec" && subject.user == "ainm-tester") {
       var p = action.lookup("program");
       if (p == "/opt/ai-network-manager/ainm-helper" || p == "/usr/lib/ainm/ainm-helper")
         return polkit.Result.YES;
     }
   });
   ```

2. `ainm-tester` (UID 1000, password locked) is the only regular user (UID 1000–59999 with a login shell). It is signed in automatically to a GNOME **Xorg** session on `:0`.
   - xdotool needs X; Wayland is on the manual checklist.
   - Installed packages: `xdotool`, `imagemagick` (`import`), `tcpdump`, `python3-gi` with `gir1.2-atspi-2.0`, `dconf-cli`, `curl`.
3. `ainm-tester`'s credential store has an **unlocked default collection**.
   - The program keeps its device key in the default collection from the first start. Without one, gnome-keyring would open a prompt and the run would hang.
   - The user has no password, so the collection is an empty-password "Login" keyring. It was created once through gnome-keyring's D-Bus interface (`CreateWithMasterPassword` with an empty secret, then `SetAlias default`).
   - `tun.py` checks this before it starts.
4. `ainm-tester`'s screen neither blanks nor locks (a blank or locked screen cannot be operated or photographed). Set once as that user:
   - `gsettings set org.gnome.desktop.session idle-delay 0`
   - `gsettings set org.gnome.desktop.screensaver lock-enabled false`
   - `gsettings set org.gnome.settings-daemon.plugins.power sleep-inactive-ac-type nothing`
   - `gsettings set org.gnome.desktop.notifications show-banners false`

   `tun.py` checks the first two and wakes the display (`loginctl unlock-sessions`, `xset dpms force on`).
5. Security group: inbound 22 open. Outbound access to `ipinfo.io` and to the plain-text address services `tun.py` asks for the egress of users outside the tunnel (`checkip.amazonaws.com`, `icanhazip.com`, `ifconfig.me`, `ip.3322.net`; one that answers is enough).

### Windows node

- OpenSSH server with key authentication for `administrator`, reachable from Ubuntu.
- PowerShell 5 and `curl.exe`; the OS firewall is off. Outbound access to `ipinfo.io`.
- Account lockout threshold 0, so that internet brute force cannot lock the key login out.
- 3x-ui is installed by `tun.py` itself when missing:
  - The official `x-ui-windows-amd64.zip` of v3.12.0, SHA-256 `bd5009fa0e197546d5e01b529c5479d7b01f22dce9e72087a03178363396fb7c`. It is checked here after the download and again on the node.
  - It goes to `C:\ainm\x-ui`, with `tunenv/xui.ps1` in `C:\ainm`.
  - The panel is bound to `127.0.0.1:2053` with a random login nobody needs, since only API tokens are used.
  - It runs as the scheduled task `ainm-3x-ui` (SYSTEM, at startup, restarted on failure).
  - It stays installed after the run. Each run creates and deletes only its own inbound (`ainm-tun-<run>`, port 9443).

### This machine

Docker, Go, Node.js, ssh/scp.

## What a run does

1. **Checks before anything else.**
   - The prerequisites above.
   - The other run lock (`stack.py`'s).
   - It removes whatever an earlier run left on Ubuntu, then requires a clean state: no package, service, `/usr/lib/ainm`, `/etc/ainm`, `/var/lib/ainm`, `ainm0`, table 2042, IPv4 or IPv6 rules 9041–9052, test user, run directory or program data (and no test CA or probe unit of a run before D-027).
   - It records `ainm-tester`'s GNOME proxy settings and the Windows panel's state.
2. **Builds here** (in parallel with the node's setup):
   - the deb with `ci/desktop.py linux-amd64 --build-only`, whose manifest must match the package (helper hash and version);
   - the API, started with `ANM_PROBE_URL=https://ipinfo.io/`.
3. **Node.**
   - `xui.ps1 ensure` installs or confirms 3x-ui; `xui.ps1 tokens` prints fresh admin and node-sync tokens.
   - An SSH local forward through Ubuntu gives the API the panel.
   - The node asks the probe itself; the answer must be `118.31.65.98` and becomes the allocation's expected egress.
   - `tunenv/seed.mjs`:
     1. the first super admin signs in;
     2. ops add the run's VMess inbound in 3x-ui;
     3. the panel is registered with `server_address` `118.31.65.98`, and the platform synchronises it;
     4. one user gets one allocation, whose expected egress is the address the probe sees for the node.
4. **Ubuntu.**
   - A systemd timer `ainm-e2e-restore-<run>` runs `ainm-helper restore` after 15 minutes unless the run ends first.
   - `apt install` of the deb.
   - An SSH reverse tunnel puts the API on Ubuntu's 127.0.0.1.
5. **Operating the program** as `ainm-tester`:
   - It is started from its desktop entry, as a unit of the user's systemd manager with the session's environment.
   - `tunenv/ui.py` finds controls in the accessibility tree the program publishes (AT-SPI, by role and English name). It acts only with xdotool mouse and keyboard and never calls accessibility actions.
   - The settings page scrolls (the window is 960×690): a control that is scrolled out of view is brought into view with the mouse wheel before it is clicked or photographed.
   - Typed text comes from stdin and never appears on a command line.
   - A screenshot is taken after every step.
   - Steps:
     1. sign in, under Advanced, to this run's server;
     2. confirm its keys by their fingerprints;
     3. do the forced password change;
     4. Settings → Full-device mode (TUN) → Install service (pkexec);
     5. connect.
6. **Checks with TUN connected:**
   - `curl`, which ignores the GNOME proxy, asks the probe and the probe sees the node.
   - The GNOME proxy is untouched.
   - One regular user: the 9041 rules include the resolver's UID. A root capture of all of eth0 (except SSH) shows no packet carrying a new test name looked up through the system resolver. The DNS check says "Resolved by the kernel".
   - Two regular users (a temporary `ainm-e2e-*` user with a login shell), after reconnecting:
     - the resolver's UID is no longer in the 9041 rules;
     - the capture does carry the name;
     - Settings says "name lookups don't go through the proxy";
     - the DNS check says "DNS not resolved through the proxy";
     - the other user and root egress with Ubuntu's own address, and `ainm-tester` with the node's (asked of the plain-text address services, and of the probe for `ainm-tester`);
     - the SSH reverse tunnel still answers.
7. **Switch, kill, remove:**
   - Switch to the system proxy: `ainm0`, table 2042 and the rules are gone, GNOME's proxy is manual, and the egress goes through the node via it. Switch back to TUN.
   - `kill -9` the program: within 30 s the kernel is gone, along with `ainm0`, table 2042 and the IPv4 and IPv6 rules 9041–9052. The service stays active.
   - Start the program again (still signed in), then Settings → Remove service → Remove. No unit and no helper files are left, and the same network checks pass.
   - Quit the program with SIGTERM, then `apt remove`.
8. **Cleanup, always:**
   - Ubuntu: the program, the service, the package, test users, the fallback timer, the run directories, the program's data and its credential store items.
   - Windows: the run's inbound; 3x-ui stays.
   - Here: the Docker containers and processes.
   - Then both machines are read back. A difference fails the run.

The whole run stays within 1800 s. The steps get 1380 s (SIGALRM), copying the screenshots 60 s and the cleanup 300 s.

Screenshots and the list of what was checked go to `~/.cache/ainm-test/tun-runs/<run>/` (`NN-step.png`, `notes.txt`).

SSH connections that fail to open are retried for up to three minutes, and dropped forwards are reopened (and logged). The route from this machine to both hosts dropped new connections for a few minutes at times. A command that ran and failed is never retried.

## Not covered here

- IPv6 traffic: the test machines have none; the CI privileged tests cover it. The IPv6 rules at 9041–9052 are still read back here.
- Wayland, sleep and wake, a real reboot, a multi-user machine in daily use: these are on the manual checklist (M4b-RP).
