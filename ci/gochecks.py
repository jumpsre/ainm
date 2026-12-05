"""Runs `go vet` and verbose `go test` for every Go module of
the repository. A module that is expected but missing is an error.

The system proxy's platform tests (packages/sysproxy, build tag `sysproxy`)
change the system's proxy settings. They run only on a disposable
GitHub-hosted runner, with AINM_SYSPROXY_TEST=1, and on Linux in a D-Bus
session of their own (dbus-run-session, where dconf keeps the settings).
Anywhere else the module is vetted with the tag, which compiles those
tests, and only its tests that change nothing run (docs/plan/M3c-plan.md
section 8: the development machine never changes the system proxy).

    python ci/gochecks.py
"""
import os
import platform
import shutil
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from lib import CIError, require  # noqa: E402

ROOT = Path(__file__).resolve().parent.parent

# Modules that must exist. Others found in the tree are checked as well.
REQUIRED = ("apps/desktop", "apps/desktop/port", "packages/clientcore", "packages/design-tokens", "packages/diagnostics", "packages/mihomo", "packages/sysproxy")

# Modules whose tests open a window.
NEEDS_DISPLAY = ("apps/desktop",)

# The module whose tagged tests change the system proxy, the tag, and what
# those tests need in their environment.
SYSPROXY = "packages/sysproxy"
SYSPROXY_TAGS = ["-tags", "sysproxy"]
SYSPROXY_ENV = {"AINM_SYSPROXY_TEST": "1"}

SKIP_DIRS = {".git", "node_modules", "build", ".devkit", ".output", ".artifact"}


def modules(root=ROOT):
    """The repository's Go modules, as sorted paths relative to its root."""
    found = []
    for dirpath, dirnames, filenames in os.walk(root):
        dirnames[:] = [d for d in dirnames if d not in SKIP_DIRS]
        if "go.mod" in filenames:
            found.append(Path(dirpath).relative_to(root).as_posix())
    return sorted(found)


def on_hosted_runner():
    """Whether this is a disposable GitHub-hosted runner."""
    return os.environ.get("GITHUB_ACTIONS") == "true" and os.environ.get("RUNNER_ENVIRONMENT") == "github-hosted"


def commands(module, system=None, have_xvfb=None, hosted=None, have_dbus=None):
    """The checks of one module, as argv lists."""
    system = system or platform.system()
    have_xvfb = shutil.which("xvfb-run") is not None if have_xvfb is None else have_xvfb
    hosted = on_hosted_runner() if hosted is None else hosted
    have_dbus = shutil.which("dbus-run-session") is not None if have_dbus is None else have_dbus
    if module == SYSPROXY:
        return sysproxy_commands(system, hosted, have_dbus)
    test = ["go", "-C", module, "test", "-count=1", "-v", "./..."]
    if module in NEEDS_DISPLAY and system == "Linux" and not have_xvfb and os.environ.get("GITHUB_ACTIONS") == "true":
        raise CIError("xvfb-run is missing on the runner; the real-window test would be skipped")
    if module in NEEDS_DISPLAY and system == "Linux" and have_xvfb:
        # Without a display the real-window test would be skipped.
        test = ["xvfb-run", "-a", *test]
    return [["go", "-C", module, "vet", "./..."], test]


def sysproxy_commands(system, hosted, have_dbus):
    """The system proxy's checks: tagged tests on a hosted runner only."""
    vet = ["go", "-C", SYSPROXY, "vet", *SYSPROXY_TAGS, "./..."]
    if not hosted:
        if os.environ.get("GITHUB_ACTIONS") == "true":
            raise CIError(f"{SYSPROXY}: its tests change the system proxy and run only on a GitHub-hosted runner")
        return [vet, ["go", "-C", SYSPROXY, "test", "-count=1", "-v", "./..."]]
    test = ["go", "-C", SYSPROXY, "test", *SYSPROXY_TAGS, "-count=1", "-v", "./..."]
    if system == "Linux":
        # GNOME's settings live in dconf, which needs a session bus; the runner has none.
        require(have_dbus, "dbus-run-session is missing on the runner; the GNOME proxy tests need a session bus")
        test = ["dbus-run-session", "--", *test]
    return [vet, test]


def environment(argv):
    """What a check needs in its environment beyond the runner's own."""
    tagged = "test" in argv and any(argv[i : i + 2] == SYSPROXY_TAGS for i in range(len(argv)))
    return dict(SYSPROXY_ENV) if tagged else {}


def main():
    found = modules()
    missing = [m for m in REQUIRED if m not in found]
    require(not missing, f"expected Go modules are missing: {missing}")
    env = dict(os.environ, GOWORK="off") if not (ROOT / "go.work").exists() else dict(os.environ)
    for module in found:
        for argv in commands(module):
            print("+", " ".join(argv), flush=True)
            result = subprocess.run(argv, cwd=ROOT, env=dict(env, **environment(argv)))
            require(result.returncode == 0, f"{' '.join(argv)}: exit code {result.returncode}")
    print(f"checked {len(found)} modules: {', '.join(found)}")


if __name__ == "__main__":
    try:
        main()
    except CIError as e:
        print(f"gochecks: {e}", file=sys.stderr)
        sys.exit(1)
