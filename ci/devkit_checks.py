"""The checks of one DevKit CI target.

On Linux amd64 everything is checked: every Go module is vetted and tested,
including the backend tests that need Docker; then the admin console is
type-checked, linted, tested and built; then the end-to-end acceptance runs
against a real API, a real database and a real browser. The other targets
run the Go modules that must work natively there: the desktop client and
what it is built from.

The steps run in that order and the first one that fails ends the run.

DevKit's runner gives this whole script 30 minutes and, when they run out,
kills only the script itself. So the script keeps its own, slightly shorter
budget: a step that would overrun it is asked to stop and the run fails
with the time each step took. The end-to-end run reacts to that request by
removing its container and processes; the Go tests simply end, leaving
their containers to the runner, which is thrown away.

    python ci/devkit_checks.py
"""
import os
import signal
import subprocess
import sys
import time
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import desktop  # noqa: E402
import gochecks  # noqa: E402
from lib import CIError, ensure_go, ensure_node, require  # noqa: E402

ROOT = Path(__file__).resolve().parent.parent

# The one target that has Docker and a browser, and so runs everything.
FULL_TARGET = "linux-amd64"

# Modules checked on every target. The rest need Linux, Docker or both.
PORTABLE = ("apps/desktop", "packages/design-tokens", "services/api")

CONSOLE = "apps/admin-web"
CONSOLE_CHECKS = (["ci"], ["run", "typecheck"], ["run", "lint"], ["run", "test"], ["run", "build"])
END_TO_END = "tests/e2e/run.py"

# DevKit's runner stops a check command after 1800 seconds.
BUDGET_SECONDS = 1680
# How long a step that was asked to stop gets to clean up.
GRACE_SECONDS = 60


def modules_for(target, found):
    """The modules a target checks: all of them on Linux amd64."""
    if target == FULL_TARGET:
        return list(found)
    return [m for m in found if m in PORTABLE]


def console_commands():
    """The checks of the admin console, as argv lists."""
    return [["npm", "--prefix", CONSOLE, *arguments] for arguments in CONSOLE_CHECKS]


def commands_for(target, found, python=None, system=None, have_xvfb=None):
    """Every check of a target, in the order it runs, as argv lists."""
    commands = [argv for module in modules_for(target, found) for argv in gochecks.commands(module, system=system, have_xvfb=have_xvfb)]
    if target == FULL_TARGET:
        commands += console_commands()
        commands.append([python or sys.executable, END_TO_END])
    return commands


def run_step(argv, timeout):
    """Runs one step in its own process group. Returns its exit code, or
    None when it had to be stopped because the time ran out."""
    options = {"start_new_session": True} if os.name == "posix" else {}
    process = subprocess.Popen(argv, cwd=ROOT, env=dict(os.environ), **options)
    try:
        return process.wait(timeout=timeout)
    except subprocess.TimeoutExpired:
        pass
    # Ask first, so the step can remove what it started; then insist.
    for sig, wait in ((signal.SIGTERM, GRACE_SECONDS), (getattr(signal, "SIGKILL", signal.SIGTERM), 10)):
        try:
            if os.name == "posix":
                os.killpg(process.pid, sig)
            else:
                process.kill()
            process.wait(timeout=wait)
            break
        except ProcessLookupError:
            break
        except subprocess.TimeoutExpired:
            continue
    return None


def say(line):
    """Prints at once: the steps write to the same log, and a line held back
    would appear after their output, or not at all if the run is killed."""
    print(line, flush=True)


def run_all(commands, step=run_step, budget=BUDGET_SECONDS, clock=time.monotonic, out=say):
    """Runs the commands in order within the time budget. The first that
    fails, or that the budget stops, ends the run."""
    started = clock()
    took = []

    def summary():
        return "; ".join(f"{' '.join(argv[:5])}: {seconds:.0f}s" for argv, seconds in took)

    for argv in commands:
        remaining = budget - (clock() - started)
        require(remaining > 0, f"the time budget of {budget}s is used up before `{' '.join(argv)}` ({summary()})")
        out("+ " + " ".join(argv))
        began = clock()
        code = step(argv, remaining)
        took.append((argv, clock() - began))
        require(code is not None, f"{' '.join(argv)}: stopped, the time budget of {budget}s ran out ({summary()})")
        require(code == 0, f"{' '.join(argv)}: exit code {code}")
    out(f"time per step: {summary()}; total {clock() - started:.0f}s of {budget}s")


def main(run=run_all):
    ensure_go()
    target = desktop.native_target()
    found = gochecks.modules()
    missing = [m for m in gochecks.REQUIRED if m not in found]
    require(not missing, f"expected Go modules are missing: {missing}")
    chosen = modules_for(target, found)
    require(chosen, f"{target}: no modules to check")
    if target == FULL_TARGET:
        require((ROOT / CONSOLE / "package-lock.json").is_file(), f"{CONSOLE} has no lock file")
        require((ROOT / END_TO_END).is_file(), f"{END_TO_END} is missing")
        ensure_node()
    run(commands_for(target, found))
    extra = " and the admin console, then ran the end-to-end acceptance" if target == FULL_TARGET else ""
    print(f"{target}: checked {len(chosen)} modules: {', '.join(chosen)}{extra}", flush=True)


if __name__ == "__main__":
    try:
        main()
    except CIError as e:
        print(f"devkit_checks: {e}", file=sys.stderr)
        sys.exit(1)
