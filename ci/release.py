"""What goes into the desktop client's packages besides the program
(docs/plan/M3d-plan.md 2.1, 4.1 and decision 2), and what must stay out.

- The Mihomo kernel: the official release archive of the pinned version,
  checked against the archive hash packages/mihomo pins, unpacked into
  apps/desktop/resources/<goos>-<goarch>/bin/, then checked against the
  executable hash the program pins (apps/desktop/internal/shell/options.go).
  MyGo merges that directory into the resource directory of the package.
- On Linux only, the helper (docs/plan/M4b-plan.md 4.7): apps/helper built
  with that kernel embedded (build tag ainm_kernel) in a temporary copy,
  put in apps/desktop/resources/<goos>-<goarch>/ so that it lands next to
  the program; its file name, hash and version are written into the program.
- The license texts of apps/desktop/resources/licenses, shipped as they are.
- The release program: no test package, no test build's override file or
  variable, no automation plugin, and a license entry for every
  third-party module it is built from.

The hashes are read from the Go sources that pin them, so the program and
its packaging cannot disagree. Standard library only.
"""
import gzip
import hashlib
import io
import json
import os
import re
import shutil
import subprocess
import tarfile
import tempfile
import urllib.request
import zipfile
from pathlib import Path

from lib import CIError, executable_arch, require, sha256

ROOT = Path(__file__).resolve().parent.parent
APP_DIR = ROOT / "apps" / "desktop"
RELEASE_GO = ROOT / "packages" / "mihomo" / "release.go"
OPTIONS_GO = APP_DIR / "internal" / "shell" / "options.go"
LICENSES_DIR = APP_DIR / "resources" / "licenses"
DOWNLOAD_URL = "https://github.com/MetaCubeX/mihomo/releases/download/{version}/{name}"

MODULE = "github.com/jumpsre/ainm"
AUTOMATION = "github.com/egoist/mygo/plugins/automation"
# The variables only test builds read (M3d plan 4.2).
OVERRIDE_VARIABLES = ("AINM_DATA_DIR", "AINM_SECRET_SERVICE", "AINM_KERNEL", "AINM_EXPORT_PATH")
# The build tags of the test builds.
TEST_TAGS = ("desktop", "e2e")


def _go_map(path, name):
    """The string-to-string map literal `var name = map[string]string{...}` of a Go file."""
    text = Path(path).read_text(encoding="utf-8")
    m = re.search(r"var " + re.escape(name) + r" = map\[string\]string\{(.*?)\n\}", text, re.S)
    require(m is not None, f"{Path(path).name}: no map {name}")
    pairs = dict(re.findall(r'"([a-z0-9]+/[a-z0-9]+)":\s*"([0-9a-f]{64})"', m.group(1)))
    require(len(pairs) == m.group(1).count(":"), f"{Path(path).name}: {name} has an entry that is not a target and a SHA-256")
    return pairs


def kernel_version(release_go=RELEASE_GO):
    m = re.search(r'^const Version = "(v[0-9][0-9.]*)"$', Path(release_go).read_text(encoding="utf-8"), re.M)
    require(m is not None, f"{Path(release_go).name}: no Mihomo version")
    return m.group(1)


def archive_digests(release_go=RELEASE_GO):
    """The pinned SHA-256 of every target's release archive."""
    return _go_map(release_go, "digests")


def executable_hashes(options_go=OPTIONS_GO):
    """The pinned SHA-256 of every target's kernel executable."""
    return _go_map(options_go, "kernelHashes")


def archive_name(goos, goarch, version):
    return f"mihomo-{goos}-{goarch}-{version}" + (".zip" if goos == "windows" else ".gz")


def kernel_name(goos):
    return "mihomo.exe" if goos == "windows" else "mihomo"


def kernel_dir(goos, goarch, app_dir=APP_DIR):
    """Where the kernel goes before packaging; MyGo ships this directory
    only with its own target and merges it into the resource directory."""
    return Path(app_dir) / "resources" / f"{goos}-{goarch}" / "bin"


def kernel_in_resources(resources, goos):
    """The kernel's path in an installed program's resource directory."""
    return Path(resources) / "bin" / kernel_name(goos)


def cache_dir(version):
    """Where downloaded archives are kept, as packages/mihomo keeps them."""
    if os.environ.get("AINM_MIHOMO_CACHE"):
        base = Path(os.environ["AINM_MIHOMO_CACHE"])
    elif os.name == "nt":
        base = Path(os.environ.get("LOCALAPPDATA", Path.home())) / "ainm-test" / "mihomo"
    elif os.uname().sysname == "Darwin":
        base = Path.home() / "Library" / "Caches" / "ainm-test" / "mihomo"
    else:
        base = Path(os.environ.get("XDG_CACHE_HOME") or Path.home() / ".cache") / "ainm-test" / "mihomo"
    return base / version


def download(url, dest, opener=urllib.request.urlopen):
    """Downloads url to dest through a temporary file beside it."""
    dest = Path(dest)
    dest.parent.mkdir(parents=True, exist_ok=True)
    print(f"downloading {url}", flush=True)
    fd, tmp = tempfile.mkstemp(dir=dest.parent, prefix=".download-")
    try:
        with os.fdopen(fd, "wb") as out, opener(url, timeout=120) as res:
            shutil.copyfileobj(res, out)
        os.replace(tmp, dest)
    finally:
        if os.path.exists(tmp):
            os.remove(tmp)


def fetch_archive(goos, goarch, version=None, digests=None, cache=None, opener=urllib.request.urlopen):
    """The target's release archive, downloaded unless the cache has it,
    and checked against its pinned hash either way."""
    version = version or kernel_version()
    digests = archive_digests() if digests is None else digests
    want = digests.get(f"{goos}/{goarch}")
    require(want, f"no pinned Mihomo archive for {goos}/{goarch}")
    name = archive_name(goos, goarch, version)
    path = Path(cache or cache_dir(version)) / name
    if not path.is_file():
        download(DOWNLOAD_URL.format(version=version, name=name), path, opener)
    got = sha256(path)
    if got != want:
        # A damaged copy is not kept to fail the next run too.
        path.unlink()
        raise CIError(f"{name}: SHA-256 {got}, want the pinned archive hash {want}")
    return path


def unpack_executable(archive, goos, goarch):
    """The kernel executable's bytes from a verified release archive."""
    archive = Path(archive)
    if goos != "windows":
        with gzip.open(archive, "rb") as f:
            return f.read()
    want = f"mihomo-{goos}-{goarch}.exe"
    with zipfile.ZipFile(archive) as z:
        names = [n for n in z.namelist() if not n.endswith("/")]
        require(names == [want], f"{archive.name}: holds {names}, want [{want!r}]")
        return z.read(want)


def place_kernel(goos, goarch, app_dir=APP_DIR, hashes=None, **fetch):
    """Puts the pinned kernel where MyGo packages it for the target.

    Both levels are checked: the archive against packages/mihomo's hash,
    the executable against the program's. The target's directory is
    replaced, so nothing left from an earlier run is packaged."""
    hashes = executable_hashes() if hashes is None else hashes
    want = hashes.get(f"{goos}/{goarch}")
    require(want, f"no pinned Mihomo executable for {goos}/{goarch}")
    data = unpack_executable(fetch_archive(goos, goarch, **fetch), goos, goarch)
    got = sha256_bytes(data)
    require(got == want, f"Mihomo executable for {goos}/{goarch}: SHA-256 {got}, want the pinned {want}")
    target_dir = Path(app_dir) / "resources" / f"{goos}-{goarch}"
    if target_dir.exists():
        require(target_dir.is_dir() and not target_dir.is_symlink(), f"{target_dir}: not a directory")
        shutil.rmtree(target_dir)
    bin_dir = kernel_dir(goos, goarch, app_dir)
    bin_dir.mkdir(parents=True)
    path = bin_dir / kernel_name(goos)
    path.write_bytes(data)
    path.chmod(0o755)
    print(f"kernel: {path.relative_to(app_dir)} SHA-256 {got} (archive and executable match the pinned hashes)", flush=True)
    return path


# The program's variable for the signed kernel's hash (macOS), written at
# build time with -ldflags -X (docs/plan/M3d1-plan.md section 2.1).
SIGNED_HASH_VAR = "github.com/jumpsre/ainm/apps/desktop/internal/shell.signedKernelHash"


def sign_kernel(path, run=subprocess.run):
    """Signs the placed kernel ad hoc, as a macOS bundle needs, checks the
    signature and returns the signed file's SHA-256.

    MyGo signs code among the resources that has no signature, which
    rewrites it; code that is validly signed it leaves as it is in an ad hoc
    build. Signing here, before the build, makes the file the package ships
    the one hashed now."""
    for argv in (["codesign", "--force", "--sign", "-", str(path)], ["codesign", "--verify", "--strict", str(path)]):
        print("+", " ".join(argv), flush=True)
        done = run(argv, capture_output=True, text=True)
        require(done.returncode == 0, f"{argv[0]} {argv[1]}: exit code {done.returncode}: {(done.stderr or '').strip()}")
    digest = sha256(path)
    print(f"kernel: signed for macOS, SHA-256 {digest}", flush=True)
    return digest


def ldflags_with_signed_hash(existing, digest):
    """MYGO_LDFLAGS with the signed kernel's hash added after what was there."""
    require(re.fullmatch(r"[0-9a-f]{64}", digest or "") is not None, f"not a SHA-256: {digest!r}")
    return " ".join(x for x in ((existing or "").strip(), f"-X {SIGNED_HASH_VAR}={digest}") if x)


def sha256_bytes(data):
    return hashlib.sha256(data).hexdigest()


# The helper (docs/plan/M4b-plan.md 4.7). Only the Linux packages ship it,
# next to the program: /opt/<slug>/ in the .deb, the root of the .tar.gz.

HELPER_DIR = ROOT / "apps" / "helper"
HELPER_NAME = "ainm-helper"
# The build tag under which the helper embeds the kernel, and the file it
# embeds beside its sources (apps/helper/kernel_embed_linux.go).
HELPER_KERNEL_TAG = "ainm_kernel"
HELPER_KERNEL_FILE = "mihomo"
# The helper's own version (apps/helper/doc.go), which its Status reports.
HELPER_OWN_VERSION_VAR = "main.version"
# The program's variables for the helper its package ships
# (apps/desktop/internal/shell/helper.go), written with -ldflags -X.
HELPER_VARS = {
    "file": "github.com/jumpsre/ainm/apps/desktop/internal/shell.helperFile",
    "sha256": "github.com/jumpsre/ainm/apps/desktop/internal/shell.helperHash",
    "version": "github.com/jumpsre/ainm/apps/desktop/internal/shell.helperVersion",
}


def ships_helper(goos):
    """Whether a target's packages carry the helper."""
    return goos == "linux"


def helper_path(goos, goarch, app_dir=APP_DIR):
    """Where the helper goes before packaging: the target's own resource
    directory, which MyGo merges into the program's directory on Linux."""
    return kernel_dir(goos, goarch, app_dir).parent / HELPER_NAME


def absolute_replaces(src, origin, env=None, run=subprocess.run):
    """Rewrites the relative `replace` paths of the go.mod in src, a copy of
    the module in origin, so that they name the same directories."""
    done = run(["go", "mod", "edit", "-json"], cwd=src, env=env, capture_output=True, text=True)
    require(done.returncode == 0, f"go mod edit -json: {(done.stderr or '').strip()}")
    for replace in json.loads(done.stdout).get("Replace") or []:
        old, new = replace["Old"], replace["New"]
        if new.get("Version") or os.path.isabs(new["Path"]):
            continue
        name = old["Path"] + ("@" + old["Version"] if old.get("Version") else "")
        argv = ["go", "mod", "edit", f"-replace={name}={(Path(origin) / new['Path']).resolve()}"]
        done = run(argv, cwd=src, env=env, capture_output=True, text=True)
        require(done.returncode == 0, f"{' '.join(argv)}: {(done.stderr or '').strip()}")


def build_helper(goos, goarch, kernel, version, out, helper_dir=HELPER_DIR, run=subprocess.run):
    """Builds the helper with the kernel embedded and returns its SHA-256.

    The kernel is embedded from a file beside the helper's sources, so the
    build happens in a temporary copy of apps/helper: the working tree gets
    no file. The copy is built from the helper's module alone (GOWORK=off),
    as the program is."""
    require(ships_helper(goos), f"no helper is built for {goos}")
    require(re.fullmatch(r"[0-9A-Za-z][0-9A-Za-z.+~-]*", version or "") is not None, f"not a version: {version!r}")
    helper_dir, out = Path(helper_dir), Path(out)
    require(out.is_absolute(), f"{out}: the helper's output path must be absolute")
    stray = helper_dir / HELPER_KERNEL_FILE
    require(not stray.exists() and not stray.is_symlink(), f"{stray}: the kernel belongs in the build's temporary copy, not in the working tree")
    image = Path(kernel).read_bytes()
    require(image, f"{kernel}: empty kernel")
    env = dict(os.environ, GOWORK="off", GOOS=goos, GOARCH=goarch)

    def go(src, *args):
        argv = ["go", *args]
        print("+", " ".join(argv), f"(in a temporary copy of {helper_dir.name})", flush=True)
        done = run(argv, cwd=src, env=env, capture_output=True, text=True)
        require(done.returncode == 0, f"{' '.join(argv[:2])}: exit code {done.returncode}: {(done.stderr or '').strip()}")
        return done.stdout or ""

    with tempfile.TemporaryDirectory(prefix="ainm-helper-") as tmp:
        src = Path(tmp) / "helper"
        shutil.copytree(helper_dir, src, symlinks=True)
        (src / HELPER_KERNEL_FILE).write_bytes(image)
        absolute_replaces(src, helper_dir, env=env, run=run)
        bad = forbidden_packages(go(src, "list", "-tags", HELPER_KERNEL_TAG, "-deps", "-f", "{{.ImportPath}}", ".").split())
        require(not bad, f"the helper links {bad}")
        go(src, "build", "-trimpath", "-buildvcs=false", "-tags", HELPER_KERNEL_TAG, "-ldflags", f"-s -w -X {HELPER_OWN_VERSION_VAR}={version}", "-o", str(out), ".")
    require(out.is_file() and not out.is_symlink(), f"the build wrote no {out.name}")
    # Without the tag the helper still builds, and answers StartCore with not_available.
    require(image in out.read_bytes(), f"{out.name} does not embed the kernel: built without the {HELPER_KERNEL_TAG} tag?")
    out.chmod(0o755)
    return sha256(out)


def place_helper(goos, goarch, kernel, version, app_dir=APP_DIR, build=build_helper):
    """Builds the helper around the placed kernel and puts it where MyGo
    packages it for the target. Returns what the program is told about it."""
    out = helper_path(goos, goarch, app_dir)
    require(out.parent.is_dir(), f"{out.parent}: the kernel is placed first")
    digest = build(goos, goarch, kernel, version, out)
    fmt, arch = executable_arch(out)
    require(fmt == "elf" and arch == goarch, f"{out.name}: built as {fmt}/{arch}, want elf/{goarch}")
    print(f"helper: {out.relative_to(app_dir)} version {version} SHA-256 {digest} (kernel embedded)", flush=True)
    return {"file": HELPER_NAME, "sha256": digest, "version": version}


def ldflags_with_helper(existing, helper):
    """MYGO_LDFLAGS with the shipped helper's file name, hash and version
    added after what was there."""
    require(re.fullmatch(r"[0-9A-Za-z][0-9A-Za-z._-]*", helper.get("file") or "") is not None, f"not a file name: {helper.get('file')!r}")
    require(re.fullmatch(r"[0-9a-f]{64}", helper.get("sha256") or "") is not None, f"not a SHA-256: {helper.get('sha256')!r}")
    require(re.fullmatch(r"[0-9A-Za-z][0-9A-Za-z.+~-]*", helper.get("version") or "") is not None, f"not a version: {helper.get('version')!r}")
    written = [f"-X {variable}={helper[key]}" for key, variable in HELPER_VARS.items()]
    return " ".join(x for x in ((existing or "").strip(), *written) if x)


def license_files(licenses_dir=LICENSES_DIR):
    """The license texts the packages must carry: name -> SHA-256."""
    files = {p.name: sha256(p) for p in sorted(Path(licenses_dir).iterdir()) if p.is_file()}
    require("THIRD_PARTY.txt" in files and "GPL-3.0.txt" in files, f"{licenses_dir}: THIRD_PARTY.txt and GPL-3.0.txt are required")
    return files


# What a package or an installation must contain.

def check_helper(files, goos, program, helper):
    """The helper of a package: on Linux the file the program was told
    about at build time, with that hash; on the other platforms none.
    Returns its hash, or None."""
    if not ships_helper(goos):
        require(helper is None, f"a helper was built for {goos}, whose packages ship none")
        require(HELPER_NAME not in files, f"the package carries {HELPER_NAME}, which only the Linux packages ship")
        return None
    require(helper is not None, f"no helper was built for the {goos} package")
    name = helper["file"]
    require(name in files, f"the package has no {name} next to the program")
    got = sha256_bytes(files[name]())
    require(got == helper["sha256"], f"{name} in the package: SHA-256 {got}, the program was built with {helper['sha256']}")
    data = program()
    for key in HELPER_VARS:
        require(helper[key].encode() in data, f"the program does not contain the helper's {key} {helper[key]!r}")
    return got


def check_contents(files, goos, goarch, program, hashes=None, licenses=None, helper=None):
    """Checks the files of an unpacked package or an installed program.

    files maps paths relative to the resource directory to a callable that
    returns the file's bytes; program returns the program's bytes; helper is
    what the program was told about its helper at build time (None where
    none ships). Returns what was found, for the manifest."""
    hashes = executable_hashes() if hashes is None else hashes
    licenses = license_files() if licenses is None else licenses
    kernel = "bin/" + kernel_name(goos)
    require(kernel in files, f"the package has no {kernel}")
    got = sha256_bytes(files[kernel]())
    want = hashes[f"{goos}/{goarch}"]
    require(got == want, f"{kernel} in the package: SHA-256 {got}, want the pinned {want}")
    found = {}
    for name, digest in licenses.items():
        path = "licenses/" + name
        require(path in files, f"the package has no {path}")
        found[name] = sha256_bytes(files[path]())
        require(found[name] == digest, f"{path} in the package differs from apps/desktop/resources/licenses/{name}")
    leaked = override_strings(program())
    require(not leaked, f"the release program contains the test builds' variables {leaked}")
    contents = {"kernel": kernel, "kernel_sha256": got, "licenses": sorted(found)}
    shipped = check_helper(files, goos, program, helper)
    if shipped:
        contents.update(helper=helper["file"], helper_sha256=shipped)
    return contents


def override_strings(data):
    return [name for name in OVERRIDE_VARIABLES if name.encode() in data]


def _relative(name, root):
    name = name.removeprefix("./")
    return name[len(root):] if name.startswith(root) else None


def tar_files(fileobj, root):
    """The regular files under root/ of a tar stream: relative path -> reader."""
    data = {}
    with tarfile.open(fileobj=fileobj, mode="r:*") as tf:
        for member in tf:
            rel = _relative(member.name, root)
            if rel and member.isfile():
                with tf.extractfile(member) as src:
                    content = src.read()
                data[rel] = lambda c=content: c
    return data


def deb_files(package, slug):
    """The installed files of a .deb under /opt/<slug>/ (dpkg-deb reads every compression)."""
    out = subprocess.run(["dpkg-deb", "--fsys-tarfile", str(package)], capture_output=True, check=False)
    require(out.returncode == 0, f"{Path(package).name}: dpkg-deb --fsys-tarfile: {out.stderr.decode(errors='replace').strip()}")
    return tar_files(io.BytesIO(out.stdout), f"opt/{slug}/")


def tar_gz_files(package):
    """The files of the Linux archive, whose root install.sh unpacks as the
    app directory (~/.local/<slug>.app/)."""
    with open(package, "rb") as f:
        return tar_files(f, "")


def tree_files(resources):
    """The files under an installed program's resource directory."""
    resources = Path(resources)
    return {p.relative_to(resources).as_posix(): (lambda p=p: p.read_bytes()) for p in resources.rglob("*") if p.is_file()}


# The release program's build (go list without test tags).

def go_list(args, goos, goarch, app_dir=APP_DIR):
    # As desktop.py builds the program: for the target, with cgo, from the
    # desktop module alone (the workspace would bring the API's versions).
    env = dict(os.environ, GOOS=goos, GOARCH=goarch, CGO_ENABLED="1", GOWORK="off")
    out = subprocess.run(["go", "list", *args], cwd=app_dir, env=env, capture_output=True, text=True)
    require(out.returncode == 0, f"go list {' '.join(args)}: {out.stderr.strip()}")
    return out.stdout


def forbidden_packages(imports):
    """Packages a release program must not link: testing, this repository's
    tests and MyGo's automation plugin."""
    return sorted(p for p in imports if p == "testing" or p.startswith(MODULE + "/tests/") or p == AUTOMATION or p.startswith(AUTOMATION + "/"))


def build_constraint(source):
    """The //go:build expression of a Go file, or ''."""
    for line in source.splitlines():
        line = line.strip()
        if line.startswith("//go:build "):
            return line[len("//go:build "):]
        if line and not line.startswith("//"):
            break
    return ""


def test_build_files(files):
    """Files (path -> source) that a test build tag puts in: a constraint
    naming desktop or e2e without negating it."""
    found = []
    for path, source in files.items():
        expr = build_constraint(source)
        if any(re.search(r"(?<![!\w])" + tag + r"\b", expr) for tag in TEST_TAGS):
            found.append(path)
    return sorted(found)


def third_party_entries(text):
    """The module path -> version entries of THIRD_PARTY.txt."""
    return dict(re.findall(r"^==== (\S+) (\S+) ====$", text, re.M))


def missing_licenses(modules, entries):
    """Third-party modules (path, version) the license list lacks or lists at another version."""
    return sorted(f"{path} {version}" for path, version in modules if not path.startswith(MODULE) and entries.get(path) != version)


def check_release_files(goos, goarch, app_dir=APP_DIR):
    """The release program's dependencies by package and by file: no test
    package, no automation plugin, no file of a test build."""
    imports = go_list(["-deps", "-f", "{{.ImportPath}}", "."], goos, goarch, app_dir).split()
    require(imports, "go list found no packages")
    bad = forbidden_packages(imports)
    require(not bad, f"the release program links {bad}")
    files = {}
    for line in go_list(["-deps", "-f", "{{if .Module}}{{if eq .Module.Path \"" + MODULE + "/apps/desktop\"}}{{.Dir}}\t{{join .GoFiles \" \"}}{{end}}{{end}}", "."], goos, goarch, app_dir).splitlines():
        if not line.strip():
            continue
        d, _, names = line.partition("\t")
        for name in names.split():
            files[str(Path(d, name).relative_to(app_dir))] = Path(d, name).read_text(encoding="utf-8")
    require(any(Path(p).name == "overrides_off.go" for p in files), "the release build's files do not include overrides_off.go")
    tagged = test_build_files(files)
    require(not tagged, f"the release build includes test build files {tagged}")
    return imports, files


def check_release_licenses(goos, goarch, app_dir=APP_DIR, licenses_dir=LICENSES_DIR):
    """Every third-party module the release program is built from, at its
    version, has an entry in THIRD_PARTY.txt. Returns those modules."""
    modules = set()
    for line in go_list(["-deps", "-f", "{{with .Module}}{{.Path}} {{.Version}}{{end}}", "."], goos, goarch, app_dir).splitlines():
        parts = line.split()
        if parts and parts[0].startswith(MODULE):
            continue
        require(len(parts) == 2, f"module {line!r} has no version")
        modules.add(tuple(parts))
    entries = third_party_entries((Path(licenses_dir) / "THIRD_PARTY.txt").read_text(encoding="utf-8"))
    missing = missing_licenses(modules, entries)
    require(not missing, f"apps/desktop/resources/licenses/THIRD_PARTY.txt lacks {missing}")
    return modules


def check_release_build(goos, goarch, app_dir=APP_DIR, licenses_dir=LICENSES_DIR):
    """The release program's dependencies, by package, by file and by module."""
    imports, files = check_release_files(goos, goarch, app_dir)
    modules = check_release_licenses(goos, goarch, app_dir, licenses_dir)
    print(f"release build {goos}/{goarch}: {len(imports)} packages, {len(files)} files of the app, {len(modules)} third-party modules with licenses; no test package, test file or automation plugin", flush=True)
    return {"packages": len(imports), "files": len(files), "modules": len(modules)}
