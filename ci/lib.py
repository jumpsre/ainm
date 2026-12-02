"""Shared pieces of the CI scripts: the targets, package format checks,
executable architecture detection and hashing. Standard library only."""
import gzip
import hashlib
import json
import os
import re
import shutil
import subprocess
import struct
import tarfile
from pathlib import Path


class CIError(Exception):
    """A check failed. The message says which one."""


def require(condition, message):
    if not condition:
        raise CIError(message)


# target -> (GOOS, GOARCH, runner label, package formats that must exist)
TARGETS = {
    "macos-arm64": ("darwin", "arm64", "macos-15", (".dmg",)),
    "macos-amd64": ("darwin", "amd64", "macos-15-intel", (".dmg",)),
    "windows-amd64": ("windows", "amd64", "windows-2025", (".exe",)),
    "windows-arm64": ("windows", "arm64", "windows-11-arm", (".exe",)),
    "linux-amd64": ("linux", "amd64", "ubuntu-24.04", (".deb", ".tar.gz")),
    "linux-arm64": ("linux", "arm64", "ubuntu-24.04-arm", (".deb", ".tar.gz")),
}

PACKAGE_KINDS = (".tar.gz", ".dmg", ".exe", ".deb")


def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for block in iter(lambda: f.read(1 << 20), b""):
            h.update(block)
    return h.hexdigest()


def package_kind(path):
    name = Path(path).name.lower()
    return next((k for k in PACKAGE_KINDS if name.endswith(k)), None)


def check_package(path):
    """Checks the structure of a package file and returns its kind.

    This screens for truncated, empty or mislabelled files on any machine.
    It does not replace installing the package on its own platform.
    """
    path = Path(path)
    try:
        return _check_package(path)
    except (OSError, ValueError, UnicodeError, struct.error, EOFError, tarfile.TarError) as e:
        raise CIError(f"{path.name}: invalid package: {e}") from e


def _check_package(path):
    kind = package_kind(path)
    size = path.stat().st_size
    require(kind is not None, f"{path.name}: not a package this project ships")
    require(size > 0, f"{path.name}: empty file")
    if kind == ".dmg":
        _check_dmg(path, size)
    elif kind == ".exe":
        pe_machine(path)
    elif kind == ".deb":
        _check_deb(path, size)
    else:
        _check_tar_gz(path)
    return kind


def _check_dmg(path, size):
    # A UDIF image ends with a 512-byte "koly" trailer locating the data fork.
    require(size > 512, f"{path.name}: truncated disk image")
    with open(path, "rb") as f:
        f.seek(-512, 2)
        trailer = f.read(512)
    require(trailer[:4] == b"koly", f"{path.name}: no UDIF trailer")
    require(struct.unpack_from(">I", trailer, 8)[0] == 512, f"{path.name}: bad UDIF trailer size")
    offset, length = struct.unpack_from(">QQ", trailer, 24)
    require(length > 0 and offset + length <= size - 512, f"{path.name}: bad UDIF data fork")


PE_MACHINES = {0x014C: "386", 0x8664: "amd64", 0xAA64: "arm64"}


def pe_machine(path):
    """Checks the PE headers of a Windows executable and returns its architecture."""
    path = Path(path)
    size = path.stat().st_size
    with open(path, "rb") as f:
        dos = f.read(64)
        require(len(dos) == 64 and dos[:2] == b"MZ", f"{path.name}: no DOS header")
        offset = struct.unpack_from("<I", dos, 60)[0]
        require(64 <= offset <= size - 24, f"{path.name}: bad PE offset")
        f.seek(offset)
        head = f.read(24)
        require(len(head) == 24 and head[:4] == b"PE\0\0", f"{path.name}: no PE signature")
        machine, sections = struct.unpack_from("<HH", head, 4)
        optional = struct.unpack_from("<H", head, 20)[0]
        require(machine in PE_MACHINES, f"{path.name}: unknown PE machine {machine:#x}")
        require(1 <= sections <= 96 and optional >= 96, f"{path.name}: bad PE header counts")
        require(offset + 24 + optional + 40 * sections <= size, f"{path.name}: truncated PE headers")
        require(f.read(2) in (b"\x0b\x01", b"\x0b\x02"), f"{path.name}: bad PE optional header")
    return PE_MACHINES[machine]


_DEB_PART = r"\.tar(?:\.(?:gz|xz|zst|bz2|lzma))?"


def _check_deb(path, size):
    # A .deb is an ar archive: debian-binary, control.tar.*, data.tar.*
    names = []
    with open(path, "rb") as f:
        require(f.read(8) == b"!<arch>\n", f"{path.name}: not an ar archive")
        while f.tell() < size:
            head = f.read(60)
            require(len(head) == 60 and head[58:] == b"`\n", f"{path.name}: bad ar member header")
            name = head[:16].decode("ascii").strip().rstrip("/")
            length = int(head[48:58].decode("ascii").strip())
            require(length > 0 and f.tell() + length <= size, f"{path.name}: truncated ar member {name!r}")
            names.append(name)
            if name == "debian-binary":
                require(length == 4 and f.read(4) == b"2.0\n", f"{path.name}: not Debian format 2.0")
            else:
                f.seek(length, 1)
            if length % 2:
                f.seek(1, 1)
    require(
        len(names) >= 3
        and names[0] == "debian-binary"
        and re.fullmatch("control" + _DEB_PART, names[1])
        and re.fullmatch("data" + _DEB_PART, names[2]),
        f"{path.name}: missing control or data archive (members {names})",
    )


def safe_member_name(name):
    """Reports whether a tar member's name stays inside the extraction directory."""
    name = name.rstrip("/")
    if name.startswith("./"):
        name = name[2:]
    if not name or name.startswith("/") or "\\" in name or ":" in name:
        return False
    return all(part not in ("", ".", "..") for part in name.split("/"))


def _check_tar_gz(path):
    with open(path, "rb") as f:
        require(f.read(2) == b"\x1f\x8b", f"{path.name}: not gzip")
    files = 0
    seen = set()
    # Nothing is extracted. Every member is read to its end, which is what
    # detects a truncated archive.
    with tarfile.open(path, "r:gz") as tf:
        for member in tf:
            if member.name.rstrip("/") in (".", "") and member.isdir():
                continue
            require(safe_member_name(member.name), f"{path.name}: unsafe member name {member.name!r}")
            require(member.isfile() or member.isdir(), f"{path.name}: member {member.name!r} is not a file or directory")
            key = member.name.rstrip("/").removeprefix("./")
            require(key not in seen, f"{path.name}: duplicate member {member.name!r}")
            seen.add(key)
            if member.isfile():
                files += 1
                with tf.extractfile(member) as src:
                    for _ in iter(lambda: src.read(1 << 20), b""):
                        pass
    require(files > 0, f"{path.name}: no files inside")
    with gzip.open(path, "rb") as src:
        for _ in iter(lambda: src.read(1 << 20), b""):
            pass


def go_bin_dir(environ=None, which=shutil.which):
    """The directory of a Go toolchain to start from, or None when `go` is
    already on PATH.

    GitHub's runners ship several Go versions in a tool cache and name
    each one in a variable such as GOROOT_1_24_X64, but do not all put one
    on PATH. Any of them will do: the `go` command fetches the version a
    module asks for.
    """
    environ = os.environ if environ is None else environ
    if which("go"):
        return None
    found = []
    for name, value in environ.items():
        m = re.fullmatch(r"GOROOT_(\d+)_(\d+)_(X64|ARM64)", name)
        if m and value:
            found.append(((int(m.group(1)), int(m.group(2))), value))
    require(found, "no Go toolchain: `go` is not on PATH and the runner names none in GOROOT_*")
    return os.path.join(max(found)[1], "bin")


def ensure_go():
    """Puts a Go toolchain on this process's PATH, for itself and its children."""
    d = go_bin_dir()
    if d:
        os.environ["PATH"] = d + os.pathsep + os.environ.get("PATH", "")
        print(f"using the Go toolchain in {d}", flush=True)


# The lock files whose tools run on Node.js in the Linux amd64 checks.
NODE_LOCK_FILES = ("apps/admin-web/package-lock.json", "tests/e2e/package-lock.json")

_COMPARATOR = re.compile(r"\s*(\^|~|>=|<=|>|<|=)?\s*v?(\d+)(?:\.(\d+))?(?:\.(\d+))?")


def parse_node_version(text):
    """`v22.14.0` or `22.14.0` as a tuple, or None when it is not a version."""
    m = re.fullmatch(r"v?(\d+)\.(\d+)\.(\d+)", text.strip())
    return tuple(int(g) for g in m.groups()) if m else None


def satisfies(version, expression):
    """Whether a version is in an npm range such as `^20.19.0 || >=22.12.0`.

    Understands what the lock files use: alternatives joined by `||`, each a
    set of comparators (`^`, `~`, `>=`, `>`, `<=`, `<`, `=` or none) on full or
    partial versions, and `*`. Anything else is an error, not a guess.
    """
    for alternative in expression.split("||"):
        text = alternative.strip()
        if text in ("", "*"):
            return True
        position, holds = 0, True
        while position < len(text):
            m = _COMPARATOR.match(text, position)
            require(m is not None and m.end() > position, f"cannot read the Node.js range {expression!r}")
            position = m.end()
            operator = m.group(1) or "="
            given = [int(g) for g in m.groups()[1:] if g is not None]
            low = tuple(given + [0] * (3 - len(given)))
            if operator in ("=", "^", "~"):
                if operator == "=" or len(given) == 1:
                    # `20` and `~20` mean any 20.x; so does `^20`.
                    keep = len(given) if operator == "=" else 1
                elif operator == "~":
                    keep = 2
                else:
                    # A caret keeps the leftmost non-zero part.
                    keep = next((i + 1 for i, part in enumerate(low) if part), 3)
                holds = holds and version >= low and version[:keep] == low[:keep]
            else:
                # npm reads `>14` as `>=15.0.0` and `<=14` as `<15.0.0`. The lock
                # files have no such range; rather than read one differently, refuse it.
                require(len(given) == 3 or operator in (">=", "<"), f"cannot read the Node.js range {expression!r}")
                holds = holds and {">=": version >= low, ">": version > low, "<=": version <= low, "<": version < low}[operator]
        if holds:
            return True
    return False


def node_ranges(root=None):
    """Every Node.js range the tools in the lock files declare, without repeats."""
    root = Path(__file__).resolve().parent.parent if root is None else Path(root)
    ranges = set()
    for name in NODE_LOCK_FILES:
        path = root / name
        require(path.is_file(), f"{name} is missing")
        for package in json.loads(path.read_text(encoding="utf-8")).get("packages", {}).values():
            engines = package.get("engines")
            if isinstance(engines, dict) and isinstance(engines.get("node"), str):
                ranges.add(engines["node"])
    require(ranges, "the lock files declare no Node.js range")
    return sorted(ranges)


def node_accepted(version, ranges):
    """Whether every tool accepts the version."""
    return version is not None and all(satisfies(version, r) for r in ranges)


def node_version(executable):
    """The version a `node` executable reports, or None when it cannot be asked."""
    try:
        done = subprocess.run([executable, "--version"], capture_output=True, text=True, timeout=30)
    except (OSError, subprocess.TimeoutExpired):
        return None
    return parse_node_version(done.stdout) if done.returncode == 0 else None


def node_bin_dir(environ=None, which=shutil.which, version_of=node_version, listdir=os.listdir, isfile=os.path.isfile, ranges=None):
    """The directory of a Node.js that every tool in the lock files accepts,
    or None when the `node` on PATH already is one.

    The tools do not agree on one lower bound: several accept only certain
    lines of Node.js (for instance 22 from 22.22.2, 24 from 24.15, not 23).
    So a version is accepted only if it is inside every declared range.

    GitHub's runners keep several Node.js versions in the tool cache, as
    $RUNNER_TOOL_CACHE/node/<version>/<arch>/bin, and put one of them on
    PATH; which one changes with the runner image. The newest accepted one
    in the cache is used when the one on PATH is not accepted.
    """
    environ = os.environ if environ is None else environ
    ranges = node_ranges() if ranges is None else ranges
    on_path = which("node")
    if on_path and node_accepted(version_of(on_path), ranges):
        return None
    found, seen = [], []
    cache = environ.get("RUNNER_TOOL_CACHE")
    if cache:
        base = os.path.join(cache, "node")
        try:
            versions = listdir(base)
        except OSError:
            versions = []
        for name in versions:
            version = parse_node_version(name)
            if version is None:
                continue
            seen.append(name)
            if not node_accepted(version, ranges):
                continue
            try:
                arches = sorted(listdir(os.path.join(base, name)))
            except OSError:
                continue
            for arch in arches:
                d = os.path.join(base, name, arch, "bin")
                if isfile(os.path.join(d, "node")):
                    found.append((version, d))
    have = f"on PATH: {version_of(on_path) if on_path else None}; in the tool cache: {', '.join(sorted(seen)) or 'none'}"
    require(found, f"no Node.js that every tool of the lock files accepts ({have})")
    return max(found)[1]


def ensure_node():
    """Puts an accepted Node.js on this process's PATH, for itself and its children."""
    d = node_bin_dir()
    if d:
        os.environ["PATH"] = d + os.pathsep + os.environ.get("PATH", "")
        print(f"using the Node.js in {d}", flush=True)


ELF_MACHINES = {62: "amd64", 183: "arm64"}
MACHO_CPUS = {0x01000007: "amd64", 0x0100000C: "arm64"}


def executable_arch(path):
    """Returns (format, architecture) of a native executable: ELF, PE or thin Mach-O."""
    path = Path(path)
    require(path.is_file() and not path.is_symlink(), f"{path}: not a regular file")
    with open(path, "rb") as f:
        head = f.read(64)
    if head[:4] == b"\x7fELF":
        require(len(head) >= 20 and head[4] == 2 and head[5] == 1, f"{path.name}: not a 64-bit little-endian ELF")
        machine = struct.unpack_from("<H", head, 18)[0]
        require(machine in ELF_MACHINES, f"{path.name}: unknown ELF machine {machine}")
        return "elf", ELF_MACHINES[machine]
    if head[:2] == b"MZ":
        return "pe", pe_machine(path)
    if head[:4] == b"\xcf\xfa\xed\xfe":
        cpu = struct.unpack_from("<I", head, 4)[0]
        require(cpu in MACHO_CPUS, f"{path.name}: unknown Mach-O CPU {cpu:#x}")
        return "macho", MACHO_CPUS[cpu]
    if head[:4] in (b"\xca\xfe\xba\xbe", b"\xca\xfe\xba\xbf"):
        raise CIError(f"{path.name}: universal Mach-O; a thin binary for the target is expected")
    raise CIError(f"{path.name}: not an ELF, PE or Mach-O executable")


def find_packages(out_dir, target):
    """Returns the package files a target must produce, exactly one per format.

    Missing or ambiguous output is an error: a target never passes by
    producing less than it promises.
    """
    out_dir = Path(out_dir)
    require(out_dir.is_dir(), f"{out_dir}: no build output")
    formats = TARGETS[target][3]
    found = {}
    for path in sorted(p for p in out_dir.rglob("*") if p.is_file() and not p.is_symlink()):
        kind = package_kind(path)
        if kind not in formats:
            continue
        # The build also leaves the plain program next to the Windows
        # installer; only the installer is a package.
        if kind == ".exe" and "setup" not in path.name.lower():
            continue
        require(kind not in found, f"{target}: more than one {kind} package: {found.get(kind)} and {path}")
        found[kind] = path
    missing = [k for k in formats if k not in found]
    require(not missing, f"{target}: no {', '.join(missing)} package was built")
    return [found[k] for k in formats]
