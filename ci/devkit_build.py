"""The build step of one DevKit CI target: build, package, install and
smoke-test the desktop client with ci/desktop.py, then hand its packages
and manifest to DevKit in the directory DevKit gave.

    python ci/devkit_build.py .devkit-ci-output
"""
import shutil
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import desktop  # noqa: E402
from lib import CIError, ensure_go, require  # noqa: E402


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


if __name__ == "__main__":
    try:
        main(sys.argv)
    except (CIError, subprocess.TimeoutExpired, OSError) as e:
        print(f"devkit_build: {e}", file=sys.stderr)
        sys.exit(1)
