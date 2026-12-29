# ainm-helper IPC 1.0.1-m4b

How the desktop program talks to `ainm-helper`, the Linux system service that runs the Mihomo kernel with a TUN interface (docs/plan/M4b-plan.md 4). `helper-ipc.schema.json` is the authoritative definition of the messages; this file describes the channel, the operations and the behaviour.

## Channel

- **Socket:** `/run/ainm/helper.sock`, a Unix stream socket, mode 0666.
  - `/run/ainm` is created by systemd (`RuntimeDirectory=ainm`, 0755, root), so nobody can create it in advance.
  - The socket is bound with umask 0111 and nothing else in that directory is used.
- **Who may call:**
  - The helper reads the peer's UID with `SO_PEERCRED` as soon as it accepts a connection. It closes the connection at once, without reading, unless the UID is the one registered at install time (`/etc/ainm/helper.json`). root is not served either.
  - At most 4 connections are open at a time; more are closed on accept.
- **Framing:**
  - UTF-8 JSON, one object per line (`\n`), in each direction.
  - Each request gets exactly one response with the same `id`. Requests on one connection are answered in order.
  - A line longer than 1 MiB, or one that is not a `Request`, gets `bad_request`, with `id` "" when the line had no readable id, and the connection is closed. Responses are at most 1 MiB too.
  - The schema's `format: uuid` and `format: date-time` are checked by the helper (JSON Schema does not enforce `format` by default).
  - A request line must arrive within 10 seconds of its first byte.
  - A connection idle for 5 minutes is closed unless a kernel was started on it (see below).
- **Unknown fields** are refused everywhere (`additionalProperties: false`).

## Operations

Each `op` has its own params and result type in the schema (`<Op>Params`, `<Op>Result`; `{}` where none).

| op | params | result | notes |
|---|---|---|---|
| `Status` | none | `StatusResult` | Always allowed. |
| `StartCore` | `StartCoreParams` | `StartCoreResult` | Starts the kernel, or reloads it when already running. The kernel belongs to this connection (see "Lifetime"). |
| `StopCore` | none | `{}` | Stops the kernel and removes the TUN interface, its routes and rules. Succeeds when already idle. |
| `RestoreNetwork` | none | `{}` | Like `StopCore`; from M4c it also removes the product's firewall rules. Meant for recovery. Succeeds when there is nothing to restore. |
| `ApplyPolicy` | `{strict}` | `{}` | `not_available` in 1.0.1-m4b; M4c implements it. |
| `Select` | `{allocation_id}` | `{}` | Switches the kernel's `PROXY` group to an allocation of the running configuration. |
| `Delay` | `{allocation_id, timeout_ms}` | `{delay_ms}` | Measures an allocation's delay with the same URL the desktop program uses in system proxy mode, built by the helper as `https://<probe_host>/`, or `https://<probe_host>:<probe_port>/` when `probe_port` is given and is not 443; the URL is not the caller's to choose. |
| `Traffic` | none | `{upload, download}` | The kernel's current rates, in bytes per second. |
| `Connections` | none | `{connections: [...]}` | The kernel's active connections; at most 1000. |
| `CloseConnections` | `{id?}` | `{}` | Closes one connection, or all when `id` is absent. |
| `DNSSeen` | `{name}` | `{seen}` | Whether the kernel has answered a lookup for exactly this name since `StartCore` (case-insensitive, without a trailing dot). The helper keeps the last 256 names the kernel resolved, whatever log level it shows in `Logs`. For the DNS diagnostic. |
| `Logs` | `{after}` | `{entries: [...], next}` | Kernel log lines (level `info` and above) kept since the kernel started, after cursor `after` (0 for the oldest); at most 200 per call, each at most 1000 characters; the helper keeps the last 2000. Before keeping a line, the helper replaces every credential and REALITY key of the running configuration that appears in it with `***`. |

- `Select`, `Delay`, `Traffic`, `Connections`, `CloseConnections`, `DNSSeen` and `Logs` get `not_available` while no kernel runs.
- `StartCore`, `StopCore`, `RestoreNetwork` and `ApplyPolicy` run one at a time. While one runs, another gets `busy`.
- Rate limits per helper: `StartCore` 10 a minute, `Delay` 60 a minute, `Connections` and `Logs` 120 a minute each; beyond that `busy`.

There is no other way to reach the kernel. Its own control interface is a socket in the helper's private state directory, and the desktop program never uses it.

### StartCore

1. The params are checked against the schema. `selected` must be one of `allocations`.
   - **Non-public addresses** are loopback, link-local, private, shared (100.64.0.0/10), multicast and unspecified addresses, and the cloud metadata address 169.254.169.254.
   - **Node servers:** every node `server` that is a host name is resolved once, by the helper. Any non-public answer, or a literal non-public `server`, gets `bad_request`. Otherwise the configuration uses the resolved address, so a later answer cannot point it elsewhere. `sni` and `ws_host` keep the name.
   - **Nameservers:** each must be `udp://`, `tcp://`, `tls://` or `https://` (or a bare address, meaning `udp://`) with a public address or a host name that resolves only to public addresses; `https://` takes the path `/dns-query` and no query string. Anything else gets `bad_request`.
2. The kernel configuration is built only with the `packages/mihomo` whitelist generator, in its TUN form (below). The caller cannot set TUN options, the interface name, ports, listeners, the control interface, file paths, providers or scripts.
3. The kernel is the copy embedded in the helper. It is unpacked into the helper's state directory (`/var/lib/ainm`, 0700) and checked against its SHA-256 before every start. The kernel's working directory is that directory, and it is started with no network access to geodata (no GEOIP rules; see the schema).
4. The new configuration is checked with `mihomo -t`.
   - Not running: the kernel starts, and the call returns once the kernel answers on its control interface and `ainm0` is up.
   - Already running: the kernel loads the new configuration. If loading fails, the previous one is restored and the call returns `core_failed`.

### TUN form of the configuration

- **TUN:**
  - `stack: mixed`, `auto-route: true`, `auto-detect-interface: true`, `strict-route: true`;
  - device `ainm0`;
  - fixed `iproute2-table-index` 2042 and `iproute2-rule-index` 9042;
  - `dns-hijack: [any:53]`.
- **Whose traffic:** `include-uid` lists the registered UID. When the computer has exactly one regular user (UID 1000–59999 with a login shell; plan 4.1, decision 7 A), it also lists the system resolver's UID (`systemd-resolve`), so that the names the user looks up are resolved through the tunnel, and `StartCore` returns `resolver_in_tunnel: true`. When systemd-resolved runs, the helper also gives `ainm0` a DNS server address that the kernel takes over, the routing domain `~.` and default-route, because systemd-resolved binds queries for an upstream on a physical link to that link, which bypasses routing rules; these settings go away with `ainm0`. If they cannot be set, `StartCore` fails and cleans up. The helper decides this at every `StartCore`; the caller cannot choose.
- **DNS:**
  - `enhanced-mode` is `redir-host` whatever the policy says, and `respect-rules: true`, so that upstream queries follow the rules and leave through the node. The answers stay real, so local users and services outside the tunnel keep working. The helper logs that it overrode the policy's mode.
  - `sniffer` is on for HTTP and TLS with `override-destination: false`, so that the policy's domain rules still apply to connections made by address.
  - The helper adds its own rule at priority 9041, so that DNS to a private resolver (a home router) is not left outside the tunnel: `ip rule add uidrange <UIDs> ipproto udp dport 53 lookup 2041`, the same for tcp and for IPv6, with the UIDs listed in `include-uid`. Table 2041 belongs to the helper and holds only a default route, IPv4 and IPv6, through `ainm0`, added once `ainm0` is up. It cannot be the kernel's table 2042, which leaves out the private ranges (see *Outside the tunnel*), so a query to a private resolver would fall through to the main table and leave on the physical link.
- **IPv6:** the tunnel always takes the user's IPv6 routes. When the policy disables IPv6, the kernel rejects IPv6 connections and AAAA answers, so IPv6 cannot bypass the tunnel.
- **Other:** `auto-redirect: false`; `log-level: info`. Policy nameservers and rules otherwise apply. GEOIP rules are refused, as in system proxy mode.
- **No local listeners:** no `mixed-port`, no DNS `listen`; `find-process-mode: off`.
- **Outside the tunnel:**
  - loopback, link-local and private ranges: 127.0.0.0/8, 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16, 169.254.0.0/16, ::1/128, fc00::/7, fe80::/10;
  - the addresses `api_hosts` resolve to at start (route-exclude plus a DIRECT rule).

### Lifetime

- The kernel belongs to the connection that last called `StartCore`. When that connection closes (the desktop program quit or crashed, or the user logged out), the helper stops the kernel and removes the TUN interface, its routes and rules, as for `StopCore`. The desktop program keeps this connection open while connected.
- **Stopping the kernel:** the helper sends SIGTERM and waits up to 5 seconds so the kernel can remove its own routes and rules, then kills it. Either way it then cleans up as in step 2 below.
- **The kernel exits unexpectedly:** the helper removes the TUN interface, routes and rules. `state` becomes `failed` with `last_error`. The helper does not restart the kernel by itself; the desktop program decides.
- **The helper stops** (crash, `systemctl stop`): systemd starts it again. On start, the helper:
  1. stops any kernel the previous instance left behind;
  2. removes `ainm0` and routing tables 2041 and 2042, plus every rule, IPv4 and IPv6, at a priority from 9041 to 9052 whatever its form (the kernel adds `goto`, `nop`, `unreachable` and other rules after 9042; this priority range belongs to the product);
  3. reports `idle`.
- **Offline recovery:** `ainm-helper restore`, run by root from a terminal, does the same without the desktop program or the network.
- **Before M4c:** without strict protection, traffic goes direct while the kernel is not running (M4c changes this). Without "resolver in the tunnel", names the user looks up go to the system resolver outside the tunnel; the DNS diagnostic reports it.

## Commands (run as root; not IPC)

| Command | What it does |
|---|---|
| `ainm-helper install --user <UID> [--sha256 <hex>]` | See below. |
| `ainm-helper uninstall` | Restores the network first (as `RestoreNetwork`). If that fails, it stops with exit code 1 and the reason. Otherwise it disables and removes the unit, `/usr/lib/ainm`, `/etc/ainm` and `/var/lib/ainm`. |
| `ainm-helper restore` | See "Offline recovery" above. |

`install`:

1. Refuses unless it runs as root.
2. Refuses UID 0 and a UID with no account. Under pkexec, refuses unless `--user` equals `PKEXEC_UID`.
3. Refuses if any of `/usr/lib/ainm`, `/etc/ainm`, `/var/lib/ainm` or their files is a symbolic link or is not owned by root.
4. Opens its own executable once (`/proc/self/exe`). From that one descriptor it:
   - computes the SHA-256; with `--sha256` given, the two must match. This only detects a damaged file, not a replaced one: see the plan, 4.2.
   - copies the bytes to a new temporary file in `/usr/lib/ainm` (`O_EXCL`, root, 0755), syncs it, and renames it to `ainm-helper`.
5. Writes `/etc/ainm/helper.json` (root, 0644: registered UID, version, SHA-256, install time).
6. Writes `/etc/systemd/system/ainm-helper.service` (directives in the plan, 4.2).
7. Enables and starts the service.

Running it again upgrades the installation, or changes the registered user. Every command writes what it did to the system journal.

## Versioning

- 1.0.1-m4b (2026-12-14) adds `StartCoreParams.probe_port`: the server accepts a probe URL with a port, which `probe_host` alone could not carry.

- `protocol` in `Status` is this document's version.
- The desktop program accepts a helper only when its `version` and `protocol` are the ones it was built with. Otherwise it offers to update the helper.
- A change to the messages is a new contract version, approved like any contract.
