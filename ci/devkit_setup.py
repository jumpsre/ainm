"""Prepares a GitHub-hosted runner for the DevKit CI run: the libraries the
desktop client needs to open a window on Linux, and what the system proxy's
GNOME tests need there (a session bus, dconf, gsettings and the GNOME proxy
schema; docs/plan/M3c-plan.md section 8 allows sudo apt-get on these
disposable runners only), the commands the helper's privileged tests call
there, and NSIS on Windows.

    python ci/devkit_setup.py
"""
import platform
import shutil
import subprocess
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
from lib import CIError, require  # noqa: E402

LINUX_PACKAGES = ["xvfb", "xauth", "libgtk-3-0t64", "libayatana-appindicator3-1"]
# dbus: dbus-run-session and dbus-send; dconf-gsettings-backend makes gsettings
# write to dconf (without it GLib keeps settings in memory).
SYSPROXY_PACKAGES = ["dbus", "dconf-cli", "dconf-gsettings-backend", "libglib2.0-bin", "gsettings-desktop-schemas"]
# What the helper's privileged tests call (apps/helper/testdata/privileged.py):
# ip, curl and openssl; setpriv is in util-linux, which every image has.
HELPER_PACKAGES = ["iproute2", "curl", "openssl"]
NSIS_DIRS = [Path(r"C:\Program Files (x86)\NSIS"), Path(r"C:\Program Files\NSIS")]


def run(argv):
    print("+", " ".join(argv), flush=True)
    require(subprocess.run(argv).returncode == 0, f"{argv[0]}: failed")


def find_makensis():
    """The NSIS compiler, on PATH or in its usual install directory."""
    found = shutil.which("makensis")
    if found:
        return Path(found)
    for d in NSIS_DIRS:
        if (d / "makensis.exe").is_file():
            return d / "makensis.exe"
    return None


def main():
    system = platform.system()
    if system == "Linux":
        run(["sudo", "apt-get", "update"])
        run(["sudo", "apt-get", "install", "-y", *LINUX_PACKAGES, *SYSPROXY_PACKAGES, *HELPER_PACKAGES])
    elif system == "Windows":
        if find_makensis() is None:
            run(["choco", "install", "nsis", "-y", "--no-progress"])
        require(find_makensis() is not None, "NSIS is not installed and could not be installed")
    print(f"runner ready: {system} {platform.machine()}")


if __name__ == "__main__":
    try:
        main()
    except CIError as e:
        print(f"devkit_setup: {e}", file=sys.stderr)
        sys.exit(1)
