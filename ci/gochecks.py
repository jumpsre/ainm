"""Runs `go vet` and verbose `go test` for every Go module of
the repository. A module that is expected but missing is an error.

The system proxy's platform tests (packages/sysproxy, build tag `sysproxy`)
change the system's proxy settings. They run only on a disposable
GitHub-hosted runner, with AINM_SYSPROXY_TEST=1, and on Linux in a D-Bus
session of their own (dbus-run-session, where dconf keeps the settings).
Anywhere else the module is vetted with the tag, which compiles those
tests, and only its tests that change nothing run (docs/plan/M3c-plan.md
section 8: the development machine never changes the system proxy).

The helper's privileged tests (apps/helper, build tag `helper`) take root,
create network namespaces and install a systemd service. They run only on
a disposable GitHub-hosted Linux runner (GITHUB_ACTIONS=true and
RUNNER_ENVIRONMENT=github-hosted): the test binary is compiled first, as
the runner's user, and then run with sudo, because `sudo go test` would
lose Go's PATH and leave root's files in GOCACHE. Anywhere else they are
refused; on Linux the module is still vetted with the tag, which compiles
them, and its unprivileged tests run everywhere (docs/plan/M4b-plan.md
4.7: the development machine never runs the privileged tests).

    python ci/gochecks.py
    python ci/gochecks.py helper-privileged   # the helper's privileged tests alone
"""
import os
import platform
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from lib import CIError, require  # noqa: E402

ROOT = Path(__file__).resolve().parent.parent

# Modules that must exist. Others found in the tree are checked as well.
REQUIRED = ("apps/desktop", "apps/desktop/port", "apps/helper", "packages/clientcore", "packages/design-tokens", "packages/diagnostics", "packages/mihomo", "packages/sysproxy")

# Modules whose tests open a window.
NEEDS_DISPLAY = ("apps/desktop",)

# The module whose tagged tests change the system proxy, the tag, and what
# those tests need in their environment.
SYSPROXY = "packages/sysproxy"
SYSPROXY_TAGS = ["-tags", "sysproxy"]
SYSPROXY_ENV = {"AINM_SYSPROXY_TEST": "1"}

# The module whose tagged tests take root (Linux only), the tag, this
# script's argument that runs them, the tests of the compiled binary to run
# and the variables they are given under sudo, which resets the environment.
HELPER = "apps/helper"
HELPER_TAGS = ["-tags", "helper"]
HELPER_PRIVILEGED = "helper-privileged"
HELPER_RUN = "^TestPrivileged"
HELPER_ENV = ("GITHUB_ACTIONS", "RUNNER_ENVIRONMENT", "AINM_MIHOMO_CACHE")

SKIP_DIRS = {".git", "node_modules", "build", ".devkit", ".output", ".artifact"}


def modules(root=ROOT):
    """The repository's Go modules, as sorted paths relative to its root."""
    found = []
    for dirpath, dirnames, filenames in os.walk(root):
        dirnames[:] = [d for d in dirnames if d not in SKIP_DIRS]
        if "go.mod" in filenames:
            found.append(Path(dirpath).relative_to(root).as_posix())
    return sorted(found)


def on_hosted_runner(environ=None):
    """Whether this is a disposable GitHub-hosted runner."""
    environ = os.environ if environ is None else environ
    return environ.get("GITHUB_ACTIONS") == "true" and environ.get("RUNNER_ENVIRONMENT") == "github-hosted"


def commands(module, system=None, have_xvfb=None, hosted=None, have_dbus=None):
    """The checks of one module, as argv lists."""
    system = system or platform.system()
    have_xvfb = shutil.which("xvfb-run") is not None if have_xvfb is None else have_xvfb
    hosted = on_hosted_runner() if hosted is None else hosted
    have_dbus = shutil.which("dbus-run-session") is not None if have_dbus is None else have_dbus
    if module == SYSPROXY:
        return sysproxy_commands(system, hosted, have_dbus)
    if module == HELPER:
        return helper_commands(system, hosted)
    test =["go", "-C", module, "test", "-count=1", "-v", "./..."]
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


def helper_commands(system, hosted):
    """The helper's checks: the privileged tests on a hosted Linux runner only.

    The first is its plain `go vet` and the unprivileged tests run
    everywhere; on the other platforms that compiles the little there is.
    On Linux the module is also vetted with the tag, which compiles the
    privileged tests without running them."""
    vet = ["go", "-C", HELPER, "vet", "./..."]
    test = ["go", "-C", HELPER, "test", "-count=1", "-v", "./..."]
    if system != "Linux":
        return [vet, test]
    tagged = ["go", "-C", HELPER, "vet", *HELPER_TAGS, "./..."]
    if not hosted:
        if os.environ.get("GITHUB_ACTIONS") == "true":
            raise CIError(f"{HELPER}: its privileged tests take root and run only on a GitHub-hosted runner")
        return [vet, tagged, test]
    return [vet, tagged, test, [sys.executable, "ci/gochecks.py", HELPER_PRIVILEGED]]


def helper_privileged_steps(binary, system=None, environ=None):
    """The helper's privileged tests as two argv lists: compile the test
    binary as this user, then run it with sudo. Refused anywhere but on a
    GitHub-hosted Linux runner, whatever the caller says about the host."""
    system = system or platform.system()
    environ = os.environ if environ is None else environ
    require(
        system == "Linux" and on_hosted_runner(environ),
        f"{HELPER}: the privileged tests take root, change the network and install a service; they run only on a GitHub-hosted Linux runner (GITHUB_ACTIONS=true and RUNNER_ENVIRONMENT=github-hosted)",
    )
    binary = Path(binary)
    require(binary.is_absolute(), f"{binary}: the test binary's path must be absolute")
    # The tests check these themselves; sudo would drop them.
    keep = [f"{name}={environ[name]}" for name in HELPER_ENV if environ.get(name)]
    return [
        ["go", "-C", HELPER, "test", *HELPER_TAGS, "-c", "-o", str(binary), "."],
        ["sudo", "env", *keep, str(binary), "-test.run", HELPER_RUN, "-test.count=1", "-test.timeout=10m", "-test.v"],
    ]


def helper_privileged(run=subprocess.run, system=None, environ=None):
    """Compiles and runs the helper's privileged tests; see helper_privileged_steps."""
    with tempfile.TemporaryDirectory(prefix="ainm-helper-test-") as tmp:
        binary = Path(tmp) / "ainm-helper.test"
        compile_, privileged = helper_privileged_steps(binary, system, environ)
        # In between, unprivileged: a pattern that matches nothing would pass without testing anything.
        for argv in (compile_, [str(binary), "-test.list", HELPER_RUN], privileged):
            print("+", " ".join(argv), flush=True)
            listing = argv[1:2] == ["-test.list"]
            result = run(argv, cwd=ROOT, **({"capture_output": True, "text": True} if listing else {}))
            require(result.returncode == 0, f"{' '.join(argv)}: exit code {result.returncode}")
            if listing:
                names = [line for line in (result.stdout or "").split() if line.startswith("Test")]
                require(names, f"{HELPER}: the test binary has no test matching {HELPER_RUN}")
                print(f"privileged tests: {', '.join(names)}", flush=True)


def environment(argv):
    """What a check needs in its environment beyond the runner's own."""
    tagged = "test" in argv and any(argv[i : i + 2] == SYSPROXY_TAGS for i in range(len(argv)))
    return dict(SYSPROXY_ENV) if tagged else {}


def main(argv=None):
    argv = sys.argv[1:] if argv is None else argv
    if argv == [HELPER_PRIVILEGED]:
        return helper_privileged()
    require(not argv, f"usage: gochecks.py [{HELPER_PRIVILEGED}]")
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
