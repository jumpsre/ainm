"""The checks of one DevKit CI target.

On Linux amd64 every Go module is vetted and tested, including the backend
tests that need Docker. The other targets run the modules that must work
natively there: the desktop client and what it is built from.

    python ci/devkit_checks.py
"""
import os
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import desktop  # noqa: E402
import gochecks  # noqa: E402
from lib import CIError, ensure_go, require  # noqa: E402

ROOT = Path(__file__).resolve().parent.parent

# Modules checked on every target. The rest need Linux, Docker or both.
PORTABLE = ("apps/desktop", "packages/design-tokens", "services/api")


def modules_for(target, found):
    """The modules a target checks: all of them on Linux amd64."""
    if target == "linux-amd64":
        return list(found)
    return [m for m in found if m in PORTABLE]


def main():
    ensure_go()
    target = desktop.native_target()
    found = gochecks.modules()
    missing = [m for m in gochecks.REQUIRED if m not in found]
    require(not missing, f"expected Go modules are missing: {missing}")
    chosen = modules_for(target, found)
    require(chosen, f"{target}: no modules to check")
    for module in chosen:
        for argv in gochecks.commands(module):
            print("+", " ".join(argv), flush=True)
            result = subprocess.run(argv, cwd=ROOT, env=dict(os.environ))
            require(result.returncode == 0, f"{' '.join(argv)}: exit code {result.returncode}")
    print(f"{target}: checked {len(chosen)} modules: {', '.join(chosen)}")


if __name__ == "__main__":
    try:
        main()
    except CIError as e:
        print(f"devkit_checks: {e}", file=sys.stderr)
        sys.exit(1)
