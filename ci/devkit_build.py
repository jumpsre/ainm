"""The build step of one DevKit CI target: build, package, install and
smoke-test the desktop client with ci/desktop.py, then hand its packages
and manifest to DevKit in the directory DevKit gave. On Linux amd64 the
interface tests' screenshots go along, in screenshots/ (M3d plan,
decision 6): every page in both themes and both languages, for comparing
with the design drafts by eye.

    python ci/devkit_build.py .devkit-ci-output
"""
import os
import shutil
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import desktop  # noqa: E402
from lib import CIError, ensure_go, require  # noqa: E402

SCREENSHOT_TARGET = "linux-amd64"
SCREENSHOT_TEST = ["go", "-C", "apps/desktop", "test", "./internal/ui", "-run", "^TestScreenshots$", "-count=1", "-v"]


def screenshots(out, run=subprocess.run):
    """Runs the interface's screenshot test (MyGo's in-memory tester, no
    window) with its pictures written to out/screenshots."""
    d = Path(out) / "screenshots"
    d.mkdir()
    env = dict(os.environ, AINM_SCREENSHOT_DIR=str(d.resolve()))
    print("+", " ".join(SCREENSHOT_TEST), f"(AINM_SCREENSHOT_DIR={d})", flush=True)
    result = run(SCREENSHOT_TEST, cwd=desktop.ROOT, env=env)
    require(result.returncode == 0, f"the screenshot test failed: exit code {result.returncode}")
    pictures = [p for p in d.iterdir() if p.is_file()]
    require(pictures and all(p.suffix == ".png" for p in pictures), f"{d}: the screenshot test wrote {len(pictures)} files, not PNG pictures")
    return len(pictures)


def main(argv):
    require(len(argv) == 2, "usage: devkit_build.py <output directory>")
    out = Path(argv[1])
    require(out.is_dir() and not any(out.iterdir()), f"{out}: DevKit's output directory must exist and be empty")
    ensure_go()
    desktop.main([desktop.native_target()])
    produced = sorted(p for p in desktop.ARTIFACT_DIR.iterdir() if p.is_file())
    require(any(p.name == "manifest.json" for p in produced), "the desktop build wrote no manifest")
    for path in produced:
        shutil.copy2(path, out / path.name)
    print(f"handed {len(produced)} files to DevKit: {', '.join(p.name for p in produced)}")
    if desktop.native_target() == SCREENSHOT_TARGET:
        print(f"handed {screenshots(out)} screenshots to DevKit in screenshots/")


if __name__ == "__main__":
    try:
        main(sys.argv)
    except (CIError, subprocess.TimeoutExpired, OSError) as e:
        print(f"devkit_build: {e}", file=sys.stderr)
        sys.exit(1)
