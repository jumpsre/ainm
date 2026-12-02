"""Builds, packages, installs and smoke-tests the desktop client for one
target, on that target's native runner.

    python ci/desktop.py linux-amd64            # on a GitHub-hosted runner
    python ci/desktop.py linux-amd64 --build-only   # anywhere: build and check formats

Steps: empty output directory -> `go tool mygo build` -> exactly one package
per required format -> structural check of each -> real installation ->
start the installed program with --devkit-smoke-test and compare the marker
with this run's random token -> check the installed program's architecture
-> write a manifest with every file's SHA-256.

Installation only happens on a disposable GitHub-hosted runner. Nothing is
skipped quietly: a step that cannot run fails the target.
"""
import argparse
import json
import os
import platform
import plistlib
import secrets
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from lib import (  # noqa: E402
    CIError,
    TARGETS,
    check_package,
    executable_arch,
    find_packages,
    require,
    sha256,
)

ROOT = Path(__file__).resolve().parent.parent
APP_DIR = ROOT / "apps" / "desktop"
OUT_DIR = ROOT / "ci" / ".output"
ARTIFACT_DIR = ROOT / "ci" / ".artifact"
SMOKE_FLAG = "--devkit-smoke-test"
SMOKE_TIMEOUT = 120

EXE_FORMAT = {"linux": "elf", "windows": "pe", "darwin": "macho"}


def app_config():
    with open(APP_DIR / "mygo.json", encoding="utf-8") as f:
        return json.load(f)


def slug_of(config):
    """The lower-case hyphenated name MyGo derives for Linux packages."""
    if config.get("slug"):
        return config["slug"]
    out = []
    for ch in config["name"].lower():
        if ch.isalnum():
            out.append(ch)
        elif out and out[-1] != "-":
            out.append("-")
    return "".join(out).strip("-")


def native_target():
    system = {"Darwin": "macos", "Windows": "windows", "Linux": "linux"}.get(platform.system())
    arch = {"x86_64": "amd64", "amd64": "amd64", "arm64": "arm64", "aarch64": "arm64"}.get(platform.machine().lower())
    require(system and arch, f"unsupported machine: {platform.system()} {platform.machine()}")
    return f"{system}-{arch}"


def on_hosted_runner():
    return os.environ.get("GITHUB_ACTIONS") == "true" and os.environ.get("RUNNER_ENVIRONMENT") == "github-hosted"


def run(argv, **kwargs):
    print("+", " ".join(str(a) for a in argv), flush=True)
    result = subprocess.run(argv, **kwargs)
    require(result.returncode == 0, f"{argv[0]}: exit code {result.returncode}")
    return result


def require_empty(path):
    """Everything packaged must come from this build, so the output starts empty."""
    path = Path(path)
    if path.exists():
        require(path.is_dir() and not path.is_symlink(), f"{path}: not a directory")
        leftovers = sorted(p.name for p in path.iterdir())
        require(not leftovers, f"{path}: not empty before the build: {leftovers[:5]}")
    else:
        path.mkdir(parents=True)


def build_env(goos):
    """The environment of the build. On Windows the installer needs NSIS,
    which a fresh install does not put on PATH."""
    env = dict(os.environ)
    if goos == "windows" and shutil.which("makensis") is None:
        for d in (r"C:\Program Files (x86)\NSIS", r"C:\Program Files\NSIS"):
            if (Path(d) / "makensis.exe").is_file():
                env["PATH"] = d + os.pathsep + env.get("PATH", "")
                break
        else:
            raise CIError("makensis (NSIS) is not installed; the Windows installer cannot be built")
    return env


def build(target):
    goos, goarch = TARGETS[target][:2]
    require_empty(OUT_DIR)
    run(["go", "tool", "mygo", "build", "-platform", f"{goos}/{goarch}", "-o", str(OUT_DIR)], cwd=APP_DIR, env=build_env(goos))
    return find_packages(OUT_DIR, target)


def smoke_launch(exe, home, target):
    """Starts the installed program's self-check and verifies its marker."""
    goos, goarch = TARGETS[target][:2]
    fmt, arch = executable_arch(exe)
    require(fmt == EXE_FORMAT[goos] and arch == goarch, f"{exe.name}: installed program is {fmt}/{arch}, want {EXE_FORMAT[goos]}/{goarch}")
    token = secrets.token_hex(24)
    marker = home / "ready.json"
    require(not marker.exists(), "the smoke marker exists before the program ran")
    env = dict(
        os.environ,
        DEVKIT_SMOKE_TOKEN=token,
        DEVKIT_SMOKE_READY=str(marker),
        HOME=str(home),
        XDG_CONFIG_HOME=str(home / "config"),
        XDG_DATA_HOME=str(home / "data"),
        XDG_CACHE_HOME=str(home / "cache"),
    )
    argv = [str(exe), SMOKE_FLAG]
    if goos == "linux":
        argv = ["xvfb-run", "-a", *argv]
    run(argv, cwd=home, env=env, timeout=SMOKE_TIMEOUT)
    verify_marker(marker, token)
    return arch


def verify_marker(marker, token):
    """The marker must be this run's: a small regular file with exactly the token."""
    marker = Path(marker)
    require(marker.is_file() and not marker.is_symlink(), "the program wrote no smoke marker")
    require(marker.stat().st_size <= 4096, "the smoke marker is implausibly large")
    try:
        content = json.loads(marker.read_text(encoding="utf-8"))
    except ValueError as e:
        raise CIError(f"the smoke marker is not JSON: {e}") from e
    require(content == {"token": token, "status": "ready"}, "the smoke marker does not carry this run's token")


def install_and_smoke(package, kind, target, config, tmp):
    """Installs one package for real and smoke-tests what it installed."""
    goarch = TARGETS[target][1]
    slug = slug_of(config)
    home = tmp / "home"
    home.mkdir()
    if kind == ".dmg":
        run(["hdiutil", "verify", str(package)])
        mount, dest = tmp / "mount", tmp / "Applications"
        mount.mkdir()
        dest.mkdir()
        run(["hdiutil", "attach", "-readonly", "-nobrowse", "-mountpoint", str(mount), str(package)])
        try:
            apps = [p for p in mount.glob("*.app") if p.is_dir() and not p.is_symlink()]
            require(len(apps) == 1, f"the disk image holds {len(apps)} app bundles, want 1")
            app = dest / apps[0].name
            run(["ditto", str(apps[0]), str(app)])
        finally:
            run(["hdiutil", "detach", str(mount)])
        with open(app / "Contents" / "Info.plist", "rb") as f:
            name = plistlib.load(f)["CFBundleExecutable"]
        require(isinstance(name, str) and Path(name).name == name, "bad CFBundleExecutable")
        exe = app / "Contents" / "MacOS" / name
    elif kind == ".exe":
        dest = tmp / "installed"
        require(not any(ch.isspace() for ch in str(dest)), "the silent install path must not contain spaces")
        run([str(package), "/S", "/D=" + str(dest)])
        exe = dest / (config["name"] + ".exe")
    elif kind == ".deb":
        run(["dpkg-deb", "--info", str(package)])
        run(["dpkg-deb", "--contents", str(package)])
        field = lambda name: subprocess.check_output(["dpkg-deb", "-f", str(package), name], text=True).strip()
        require(field("Package") == slug, f"the Debian package is named {field('Package')!r}, want {slug!r}")
        require(field("Architecture") == goarch, f"the Debian package is for {field('Architecture')!r}, want {goarch!r}")
        exe = Path("/opt") / slug / slug
        require(not exe.exists(), f"{exe} exists before installation")
        run(["sudo", "apt-get", "install", "-y", str(package)])
        status = subprocess.check_output(["dpkg-query", "-W", "-f=${Status}", slug], text=True).strip()
        require(status == "install ok installed", f"dpkg reports {status!r}")
    else:
        script = package.parent / "install.sh"
        require(script.is_file() and not script.is_symlink(), "the archive has no install.sh beside it")
        env = dict(os.environ, HOME=str(home), XDG_CONFIG_HOME=str(home / "config"), XDG_DATA_HOME=str(home / "data"), XDG_CACHE_HOME=str(home / "cache"))
        run(["sh", str(script), str(package)], env=env)
        exe = home / ".local" / (slug + ".app") / slug
    require(exe.is_file(), f"installation produced no {exe}")
    return smoke_launch(exe, home, target)


def commit():
    sha = os.environ.get("GITHUB_SHA")
    if sha:
        return sha
    return subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("target", choices=sorted(TARGETS))
    parser.add_argument("--build-only", action="store_true", help="build and check package formats; install nothing")
    args = parser.parse_args(argv)
    target = args.target

    require(native_target() == target, f"{target} must be built on its native runner; this is {native_target()}")
    if not args.build_only:
        # Installers are only ever run on a machine that is thrown away.
        require(on_hosted_runner(), "installation and the smoke test only run on a GitHub-hosted runner; use --build-only elsewhere")
    require_empty(ARTIFACT_DIR)
    config = app_config()
    if on_hosted_runner() and TARGETS[target][0] == "linux":
        # Without it the tests that open a window would be skipped unnoticed.
        require(shutil.which("xvfb-run") is not None, "xvfb-run is missing on the runner")

    packages = build(target)
    entries = []
    for package in packages:
        kind = check_package(package)
        before = sha256(package)
        entry = {"file": package.name, "format": kind, "sha256": before, "size": package.stat().st_size}
        if args.build_only:
            entry.update(install="not run", launch="not run")
        else:
            with tempfile.TemporaryDirectory(prefix="ainm-smoke-") as tmp:
                entry["installed_arch"] = install_and_smoke(package, kind, target, config, Path(tmp))
            require(sha256(package) == before, f"{package.name} changed while it was being installed")
            entry.update(install="passed", launch="passed")
        shutil.copy2(package, ARTIFACT_DIR / package.name)
        if kind == ".tar.gz":
            script = package.parent / "install.sh"
            shutil.copy2(script, ARTIFACT_DIR / "install.sh")
            entry["install_script_sha256"] = sha256(script)
        entries.append(entry)

    manifest = {
        "schema": 1,
        "target": target,
        "commit": commit(),
        "run_id": os.environ.get("GITHUB_RUN_ID", ""),
        "run_attempt": os.environ.get("GITHUB_RUN_ATTEMPT", ""),
        "runner": {
            "hosted": on_hosted_runner(),
            "os": platform.system(),
            "machine": platform.machine(),
            "image": os.environ.get("ImageOS", ""),
        },
        "signed": False,
        "packages": entries,
    }
    (ARTIFACT_DIR / "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(manifest, indent=2))


if __name__ == "__main__":
    try:
        main()
    except (CIError, subprocess.TimeoutExpired, OSError) as e:
        print(f"desktop: {e}", file=sys.stderr)
        sys.exit(1)
