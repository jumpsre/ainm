"""Disposable hosted-Linux fixtures, invoked by the helper-tagged Go test."""
import contextlib
import difflib
import hashlib
import http.server
import ipaddress
import json
import os
from pathlib import Path
import pwd
import select
import shutil
import signal
import socket
import socketserver
import ssl
import struct
import subprocess
import sys
import threading
import time

MODE, ROOT, EXE, *ARGS = sys.argv[1:]
ROOT = Path(ROOT)
UNIT = "ainm-helper.service"
NODE = "198.51.100.22"
PROBE = "203.0.113.10"
UPSTREAM = "203.0.113.53"
V6 = "2001:db8:1::10"
UID = 12001
OTHER = 12002
ALLOC = "00000000-0000-4000-8000-000000000001"


def run(*args, **kwargs):
    try:
        return subprocess.run(args, check=True, text=True, capture_output=True,
                              timeout=45, **kwargs).stdout.strip()
    except (subprocess.CalledProcessError, subprocess.TimeoutExpired) as exc:
        print(f"stdout: {exc.stdout}\nstderr: {exc.stderr}", file=sys.stderr)
        raise


def wait(check, timeout=12):
    end = time.monotonic() + timeout
    while True:
        if result := check():
            return result
        if time.monotonic() >= end:
            raise AssertionError(f"timeout waiting for {check}")
        time.sleep(.08)


def digest(path):
    with open(path, "rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def connect(path, uid):
    conn = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    conn.settimeout(25)
    try:
        os.seteuid(uid)
        conn.connect(str(path))
    finally:
        os.seteuid(0)
    return conn


class Client:
    def __init__(self, path, uid):
        self.conn = connect(path, uid)
        self.reader = self.conn.makefile("rb")
        self.seq = 0

    def close(self):
        self.reader.close()
        self.conn.close()

    def call(self, op, params=None):
        self.seq += 1
        req = dict(id=str(self.seq), op=op)
        if params is not None:
            req["params"] = params
        self.conn.sendall(json.dumps(req).encode() + b"\n")
        line = self.reader.readline(1048577)
        assert len(line) <= 1048576
        reply = json.loads(line)
        assert reply["id"] == req["id"] and reply["ok"], (op, reply)
        return reply["result"]


def assert_no_product_routing(ns):
    for family in ("-4", "-6"):
        for line in run(*ns, "ip", family, "rule", "show").splitlines():
            assert int(line.split(":")[0]) not in range(9041, 9053), (family, line)
        for line in run(*ns, "ip", family, "route", "show", "table", "all").splitlines():
            assert "table 2041" not in line and "table 2042" not in line, (family, line)


def systemd():
    paths = [Path("/etc/systemd/system") / UNIT, Path("/etc/ainm"),
             Path("/usr/lib/ainm"), Path("/var/lib/ainm"), Path("/run/ainm")]
    assert not any(p.exists() or p.is_symlink() for p in paths)
    assert not Path("/sys/class/net/ainm0").exists()
    before = network_snapshot([])
    assert_no_product_routing([])
    user = pwd.getpwnam(os.environ.get("SUDO_USER", "runner")).pw_uid
    exe = Path("/usr/lib/ainm/ainm-helper")
    try:
        run(EXE, "install", "--user", str(user), "--sha256", digest(EXE))
        # Type=simple can return before systemd creates RuntimeDirectory.
        sock = paths[4]/"helper.sock"
        wait(paths[4].is_dir)
        wait(sock.is_socket)
        for path, mode in [(exe, 0o755), (paths[0], 0o644), (paths[1]/"helper.json", 0o644),
                           (paths[3], 0o700), (paths[4], 0o755), (sock, 0o666)]:
            st = path.stat()
            assert st.st_uid == 0 and st.st_mode & 0o777 == mode, path
        assert run("systemctl", "is-active", UNIT) == "active"
        assert run("systemctl", "is-enabled", UNIT) == "enabled"
        def connect_helper():
            # bind creates the socket before listen accepts connections.
            try:
                return Client(sock, user)
            except (FileNotFoundError, ConnectionRefusedError):
                return None
        with contextlib.closing(wait(connect_helper)) as client:
            assert client.call("Status")["state"] == "idle"
        assert json.loads((paths[1]/"helper.json").read_text())["sha256"] == digest(exe)
        # Seed inert rules and routes so uninstall has real residue to remove.
        for family, src in (("-4", "192.0.2.29"), ("-6", "2001:db8::29")):
            run("ip", family, "route", "add", "blackhole", src, "table", "2041")
            run("ip", family, "rule", "add", "pref", "9052", "from", src, "table", "main")
    finally:
        if exe.exists():
            run(exe, "uninstall")
    assert not any(p.exists() or p.is_symlink() for p in paths)
    assert_no_product_routing([])
    assert_network_restored([], before)


def network_snapshot(ns):
    # Snapshot rules, routes referencing the product and the TUN device. On
    # the isolated guest also compare all static routes after cleanup.
    result = []
    for family in ("-4", "-6"):
        result.append(run(*ns, "ip", family, "rule", "show"))
        routes = run(*ns, "ip", family, "route", "show", "table", "all")
        result.extend(x for x in routes.splitlines()
                      if (ns and " expires " not in x and " cache" not in x)
                      or "ainm0" in x or "table 2041" in x or "table 2042" in x)
    result.append(run(*ns, "ip", "-o", "link", "show", "type", "tun"))
    return result


def assert_network_restored(ns, baseline):
    current = network_snapshot(ns)
    if current != baseline:
        # Rule and link dumps can each contain multiple lines.
        diff = difflib.unified_diff(
            "\n".join(baseline).split("\n"), "\n".join(current).split("\n"),
            fromfile="baseline", tofile="current", lineterm="")
        raise AssertionError("network snapshot changed\n" + "\n".join(diff))


def start_thread(fn):
    threading.Thread(target=fn, daemon=True).start()


class Echo(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        body = self.client_address[0].encode()
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, *args):
        pass


class Proxy(socketserver.StreamRequestHandler):
    def handle(self):
        request = self.rfile.readline(4096).split()
        assert len(request) == 3 and request[0] == b"CONNECT"
        host, port = request[1].decode().rsplit(":", 1)
        assert (host, port) in {(PROBE, "8080"), (PROBE, "8443"), (UPSTREAM, "53")}
        while self.rfile.readline(4096) not in (b"\r\n", b""):
            pass
        with socket.create_connection((host, int(port)), 5, (NODE, 0)) as upstream:
            self.wfile.write(b"HTTP/1.1 200 Connection established\r\n\r\n")
            while True:
                for src in select.select([self.connection, upstream], [], [], 12)[0]:
                    data = src.recv(65536)
                    if not data:
                        return
                    (upstream if src is self.connection else self.connection).sendall(data)


def query_bytes(label="hp-check"):
    qname = bytes([len(label)]) + label.encode() + b"\x07example\x00"
    return struct.pack("!6H", 197, 0x100, 1, 0, 0, 0) + qname + struct.pack("!HH", 1, 1)


def answer(query):
    return (query[:2] + struct.pack("!5H", 0x8180, 1, 1, 0, 0)
            + query[12:query.index(0, 12)+5] + struct.pack("!HHHIH", 0xc00c, 1, 1, 60, 4)
            + socket.inet_aton(PROBE))


class DNS(socketserver.StreamRequestHandler):
    def handle(self):
        while length := self.rfile.read(2):
            reply = answer(self.rfile.read(int.from_bytes(length, "big")))
            self.wfile.write(len(reply).to_bytes(2, "big") + reply)


class PhysicalDNS(socketserver.BaseRequestHandler):
    def handle(self):
        q, sock = self.request
        sock.sendto(answer(q)[:-4] + socket.inet_aton("10.77.0.1"), self.client_address)


class HTTP6(http.server.ThreadingHTTPServer):
    address_family = socket.AF_INET6


def fixture():
    servers = [socketserver.UDPServer(("10.77.0.1", 53), PhysicalDNS),
               socketserver.ThreadingTCPServer((NODE, 1080), Proxy),
               socketserver.ThreadingTCPServer((UPSTREAM, 53), DNS),
               http.server.ThreadingHTTPServer((PROBE, 8080), Echo),
               HTTP6((V6, 8080), Echo)]
    https = http.server.ThreadingHTTPServer((PROBE, 8443), Echo)
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    ctx.load_cert_chain(ROOT/"cert", ROOT/"key")
    https.socket = ctx.wrap_socket(https.socket, server_side=True)
    for server in [*servers, https]:
        start_thread(server.serve_forever)
    # Capture on the physical peer. A control query from the other UID must
    # appear here, a registered UID's query to the same resolver must not.
    with socket.socket(socket.AF_PACKET, socket.SOCK_RAW, socket.htons(0x0800)) as capture:
        capture.bind(("wire0", 0))
        (ROOT/"ready").touch()
        while True:
            packet = capture.recv(65536)
            if len(packet) < 42:
                continue
            offset = 14 + 4 * (packet[14] & 15)
            if packet[23] in (6, 17) and packet[offset+2:offset+4] == b"\0\x35":
                if b"hp-resolved" in packet.lower():
                    (ROOT/"leaked").touch()
                if packet[30:34] != socket.inet_aton("10.77.0.1"):
                    continue
                if b"hp-control" in packet.lower():
                    (ROOT/"physical-control").touch()
                with open(ROOT/"outside-dns", "ab") as seen:
                    seen.write(b".")


def dns_client():
    label = ARGS[1] if len(ARGS) > 1 else "hp-check"
    q = query_bytes(label)
    dest = {"real": ("127.0.0.53", 53), "fake": ("127.0.0.54", 1053)}.get(ARGS[0], ("10.77.0.1", 53))
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as sock:
        sock.settimeout(6)
        if ARGS[0] == "bound-control":
            sock.setsockopt(socket.SOL_SOCKET, socket.SO_BINDTODEVICE, b"eth0\0")
        sock.sendto(q, dest)
        if ARGS[0] == "tunnel" or label == "hp-resolved":
            response = sock.recv(4096)
            assert response[:2] == q[:2] and socket.inet_aton(PROBE) in response[12:]


def setup_resolver(guest, launch):
    # Only called inside unshare --mount. Hide the runner's bus, resolved
    # sockets and networkd state before invoking any resolver commands.
    assert os.stat("/proc/self/ns/mnt").st_ino != os.stat("/proc/1/ns/mnt").st_ino
    for directory in ("/run/dbus", "/run/systemd"):
        run("mount", "-t", "tmpfs", "tmpfs", directory)
    os.environ.pop("DBUS_SYSTEM_BUS_ADDRESS", None)
    daemon = Path("/usr/lib/systemd/systemd-resolved")
    passwd = [line for line in Path("/etc/passwd").read_text().splitlines()
              if int(line.split(":")[2]) < 1000 or int(line.split(":")[2]) >= 60000]
    passwd.append(f"hp:x:{UID}:{UID}::/tmp:/bin/sh")
    if not any(line.startswith("systemd-resolve:") for line in passwd):
        passwd.append("systemd-resolve:x:992:992::/:/usr/sbin/nologin")
    (ROOT/"passwd").write_text("\n".join(passwd)+"\n")
    run("mount", "--bind", ROOT/"passwd", "/etc/passwd")
    resolver = pwd.getpwnam("systemd-resolve")
    if not daemon.exists():
        os.environ["HP_FAKE_RESOLVED"] = "1"
        return False
    os.environ.pop("HP_FAKE_RESOLVED", None)
    # No activation or connection to the host system manager.
    bus = Path("/run/dbus/system_bus_socket")
    config = ROOT/"bus.conf"
    config.write_text(f"""<busconfig><type>system</type><listen>unix:path={bus}</listen>
        <auth>EXTERNAL</auth><policy context="default">
        <allow user="*"/><allow own="*"/><allow send_destination="*"/>
        <allow receive_sender="*"/></policy></busconfig>""")
    dbus = launch([*guest, "dbus-daemon", "--nofork", "--config-file="+str(config)])
    list_names = [*guest, "busctl", "--system", "--acquired", "list"]
    def bus_ready():
        assert dbus.poll() is None, "private dbus-daemon exited"
        if not bus.is_socket():
            return False
        try:
            run(*list_names)
        except subprocess.CalledProcessError:
            return False
        return True
    wait(bus_ready)
    runtime = Path("/run/systemd/resolve")
    runtime.mkdir()
    os.chown(runtime, resolver.pw_uid, resolver.pw_gid)
    # Start as root inside the guest so resolved can drop privileges itself.
    log = ROOT/"resolved.log"
    with log.open("wb") as output:
        resolved = launch([*guest, daemon], env=dict(os.environ, SYSTEMD_LOG_TARGET="console"),
                          stdout=output, stderr=subprocess.STDOUT)
    def resolver_ready():
        assert resolved.poll() is None, "systemd-resolved exited before acquiring its bus name"
        return "org.freedesktop.resolve1" in run(*list_names)
    try:
        wait(resolver_ready)
    except (AssertionError, subprocess.SubprocessError):
        code = resolved.poll()
        status = "still running" if code is None else f"exit code {code}"
        print(f"systemd-resolved ({status}):\n{log.read_text(errors='replace')}", file=sys.stderr)
        raise
    run(*guest, "resolvectl", "dns", "eth0", "10.77.0.1")
    run(*guest, "resolvectl", "default-route", "eth0", "yes")
    return True


def bound_resolver():
    # The physical upstream stays bound throughout. A distinct TUN scope
    # only wins when the helper installed both the route domain and DNS.
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as stub, \
            socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as physical:
        stub.bind(("127.0.0.54", 1053))
        physical.setsockopt(socket.SOL_SOCKET, socket.SO_BINDTODEVICE, b"eth0\0")
        while True:
            q, client = stub.recvfrom(4096)
            if (not (ROOT/"link-domain").exists()
                    or (ROOT/"link-domain").read_text() != "ainm0 ~."
                    or (ROOT/"link-default-route").read_text() != "ainm0 yes"):
                physical.sendto(q, ("10.77.0.1", 53))
                continue
            link, target = (ROOT/"link-dns").read_text().split()
            with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as upstream:
                upstream.settimeout(5)
                upstream.setsockopt(socket.SOL_SOCKET, socket.SO_BINDTODEVICE, link.encode()+b"\0")
                upstream.sendto(q, (target, 53))
                stub.sendto(upstream.recv(4096), client)


def netns(stack):
    binary, sha = ARGS
    ns = "hp-" + str(os.getpid())
    peer = ns + "-peer"
    for name in (ns, peer):
        run("ip", "netns", "add", name)
        stack.callback(run, "ip", "netns", "del", name)
        run("ip", "-n", name, "link", "set", "lo", "up")
    run("ip", "-n", ns, "link", "add", "eth0", "type", "veth", "peer", "name", "wire0", "netns", peer)
    for name, link, local, v6 in [(ns, "eth0", "2", "2"), (peer, "wire0", "1", "1")]:
        run("ip", "-n", name, "addr", "add", "10.77.0."+local+"/30", "dev", link)
        run("ip", "-n", name, "-6", "addr", "add", "2001:db8::"+v6+"/64", "dev", link, "nodad")
        run("ip", "-n", name, "link", "set", link, "up")
    run("ip", "-n", ns, "route", "add", "default", "via", "10.77.0.1")
    run("ip", "-n", ns, "-6", "route", "add", "default", "via", "2001:db8::1")
    for addr in (NODE, PROBE, UPSTREAM, V6):
        run("ip", "-n", peer, "addr", "add", addr + ("/128" if ":" in addr else "/32"), "dev", "lo")
    # The veth link-local routes can appear only after IPv6 DAD finishes.
    def dad_complete():
        return all(not run("ip", "-n", name, "-6", "addr", "show", "tentative")
                   for name in (ns, peer))
    wait(dad_complete)
    guest = ["ip", "netns", "exec", ns]
    def as_user(uid):
        return [*guest, "setpriv", "--reuid", str(uid), "--regid", str(uid), "--clear-groups"]
    def curl(uid, host):
        return run(*as_user(uid), "curl", "-gfsS", "--noproxy", "*", "--max-time", "5",
                   "http://" + host + ":8080/")
    def launch(argv, **kwargs):
        child = subprocess.Popen(argv, **kwargs)
        def stop():
            if child.poll() is None:
                child.kill()
            child.wait(timeout=8)
        stack.callback(stop)
        return child
    run("openssl","req","-x509","-newkey","rsa:2048","-nodes","-days","1","-subj","/CN=hp",
        "-addext", "subjectAltName=IP:"+PROBE,"-keyout",str(ROOT/"key"),"-out",str(ROOT/"cert"))
    script = [sys.executable, __file__]
    launch(["ip","netns","exec",peer,*script,"fixture",ROOT,EXE])
    wait((ROOT/"ready").exists)
    real = setup_resolver(guest, launch)
    if not real:
        launch([*as_user(pwd.getpwnam("systemd-resolve").pw_uid), *script, "bound", ROOT, EXE])
        wait(lambda: ":1053 " in run(*guest, "ss", "-uln"))
    def lookup(label):
        run(*as_user(UID), *script, "query", ROOT, EXE, "real" if real else "fake", label)
    lookup("hp-control")
    wait((ROOT/"physical-control").exists)
    # A foreign rule sits just outside the reserved range and must survive every cleanup.
    run(*guest, "ip", "rule", "add", "pref", "9053", "from", "192.0.2.29", "table", "main")
    baseline = network_snapshot(guest)
    assert curl(UID, PROBE) == "10.77.0.2"
    assert str(ipaddress.ip_address(curl(OTHER, "["+V6+"]"))) == "2001:db8::2"
    state = ROOT/"var/lib/ainm"
    state.mkdir(mode=0o700, parents=True)
    shutil.copy(binary, state/("kernel-"+sha))
    conf = ROOT/"etc/ainm"
    conf.mkdir(parents=True)
    (conf/"helper.json").write_text(json.dumps({"uid": UID, "sha256": digest(EXE)}))
    runtime = ROOT/"run/ainm"
    runtime.mkdir(parents=True)
    sock = runtime/"helper.sock"
    def daemon():
        child = launch([*guest, EXE, "netns-helper", ROOT, binary, sha],
                       env=dict(os.environ, SSL_CERT_FILE=str(ROOT/"cert")))
        def ready():
            assert child.poll() is None, "helper exited"
            try:
                c = Client(sock, UID)
                state = c.call("Status")["state"]
                c.close()
                return state == "idle"
            except (FileNotFoundError, ConnectionRefusedError):
                return False
        wait(ready)
        return child
    child = daemon()
    client = Client(sock, UID)
    stack.callback(client.close)
    params = dict(allocations=[dict(allocation_id=ALLOC, node=dict(protocol="http", server=NODE, port=1080,
                  transport={},credential={}))],selected=ALLOC,mode="rule",ipv6=False,
                  dns=dict(enhanced_mode="fake-ip",nameservers=["tcp://"+UPSTREAM]),
                  rules=[],api_hosts=["10.77.0.1"],probe_host=PROBE,probe_port=8443)
    def start():
        result = client.call("StartCore", params)
        assert result["tun"]["interface"] == "ainm0" and result["resolver_in_tunnel"]
        if real:
            for op, value in (("dns", "198.18.0.2"), ("domain", "~."), ("default-route", "yes")):
                assert value in run(*guest, "resolvectl", op, "ainm0").split()
        assert "UP" in run(*guest, "ip", "link", "show", "dev", "ainm0")
        for family in ("-4", "-6"):
            routes = run(*guest, "ip", family, "route", "show", "table", "2041")
            assert routes.split()[:3] == ["default", "dev", "ainm0"], (family, routes)
    def clean():
        assert_no_product_routing(guest)
        assert_network_restored(guest, baseline)
        if real:
            wait(lambda: "ainm0" not in run(*guest, "resolvectl", "dns"))
            assert "10.77.0.1" in run(*guest, "resolvectl", "dns", "eth0")
    start()
    client.call("Select", {"allocation_id":ALLOC})
    assert curl(UID, PROBE) == NODE
    assert curl(OTHER, PROBE) == "10.77.0.2"
    assert curl(OTHER, "["+V6+"]") == "2001:db8::2"
    try:
        curl(UID, "["+V6+"]")
    except subprocess.CalledProcessError:
        pass
    else:
        raise AssertionError("registered UID used direct IPv6")
    assert client.call("Delay", {"allocation_id":ALLOC,"timeout_ms":5000})["delay_ms"] >= 0
    assert "upload" in client.call("Traffic")
    assert isinstance(client.call("Connections")["connections"], list)
    assert client.call("Logs", {"after":0})["entries"]
    capture = ROOT/"outside-dns"
    before = capture.stat().st_size
    run(*as_user(OTHER), *script, "query", ROOT, EXE, "control")
    wait(lambda: capture.stat().st_size > before)
    # Reproduce the original bypass with 9041 active and the resolver UID.
    # Then exercise the registered user's lookup via the resolver stub.
    before = capture.stat().st_size
    run(*as_user(pwd.getpwnam("systemd-resolve").pw_uid), *script, "query",
        ROOT, EXE, "bound-control", "hp-bound")
    wait(lambda: capture.stat().st_size > before)
    count = capture.stat().st_size
    run(*as_user(UID), *script, "query", ROOT, EXE, "tunnel")
    wait(lambda: client.call("DNSSeen", {"name":"HP-CHECK.example."})["seen"])
    lookup("hp-resolved")
    wait(lambda: client.call("DNSSeen", {"name":"hp-resolved.example"})["seen"])
    assert capture.stat().st_size == count and not (ROOT/"leaked").exists()
    client.call("StopCore")
    clean()
    start()
    client.call("StopCore")
    clean()
    start()
    client.call("RestoreNetwork")
    clean()
    start()
    matches = [pid for pid in run("ip", "netns", "pids", ns).split()
               if Path(f"/proc/{pid}/exe").resolve() == state/("kernel-"+sha)]
    assert len(matches) == 1, matches
    os.kill(int(matches[0]), signal.SIGKILL)
    wait(lambda: client.call("Status")["state"] == "failed")
    clean()
    start()
    child.kill()
    child.wait(timeout=5)
    client.close()
    daemon()
    clean()
    assert not any(state.glob("ainm-mh-*"))


if __name__ == "__main__":
    if MODE == "fixture":
        fixture()
    elif MODE == "bound":
        bound_resolver()
    elif MODE == "query":
        dns_client()
    elif MODE == "systemd":
        systemd()
    elif MODE == "netns":
        with contextlib.ExitStack() as stack:
            netns(stack)
    else:
        raise ValueError(MODE)
