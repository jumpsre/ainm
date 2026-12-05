"""Runs `go vet` and verbose `go test` for every Go module of
the repository. A module that is expected but missing is an error.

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
REQUIRED = ("apps/desktop", "apps/desktop/port", "packages/clientcore", "packages/design-tokens", "packages/diagnostics", "packages/mihomo")

# Modules whose tests open a window.
NEEDS_DISPLAY = ("apps/desktop",)

SKIP_DIRS = {".git", "node_modules", "build", ".devkit", ".output", ".artifact"}


def modules(root=ROOT):
    """The repository's Go modules, as sorted paths relative to its root."""
    found = []
    for dirpath, dirnames, filenames in os.walk(root):
        dirnames[:] = [d for d in dirnames if d not in SKIP_DIRS]
        if "go.mod" in filenames:
            found.append(Path(dirpath).relative_to(root).as_posix())
    return sorted(found)


def commands(module, system=None, have_xvfb=None):
    """The checks of one module, as argv lists."""
    system = system or platform.system()
    have_xvfb = shutil.which("xvfb-run") is not None if have_xvfb is None else have_xvfb
    test = ["go", "-C", module, "test", "-count=1", "-v", "./..."]
    if module in NEEDS_DISPLAY and system == "Linux" and not have_xvfb and os.environ.get("GITHUB_ACTIONS") == "true":
        raise CIError("xvfb-run is missing on the runner; the real-window test would be skipped")
    if module in NEEDS_DISPLAY and system == "Linux" and have_xvfb:
        # Without a display the real-window test would be skipped.
        test = ["xvfb-run", "-a", *test]
    return [["go", "-C", module, "vet", "./..."], test]


def main():
    found = modules()
    missing = [m for m in REQUIRED if m not in found]
    require(not missing, f"expected Go modules are missing: {missing}")
    env = dict(os.environ, GOWORK="off") if not (ROOT / "go.work").exists() else dict(os.environ)
    for module in found:
        for argv in commands(module):
            print("+", " ".join(argv), flush=True)
            result = subprocess.run(argv, cwd=ROOT, env=env)
            require(result.returncode == 0, f"{' '.join(argv)}: exit code {result.returncode}")
    print(f"checked {len(found)} modules: {', '.join(found)}")


if __name__ == "__main__":
    try:
        main()
    except CIError as e:
        print(f"gochecks: {e}", file=sys.stderr)
        sys.exit(1)
