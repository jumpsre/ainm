"""Tests of the CI scripts. Run from the repository root:

    python3 -m unittest discover -s ci -p "test_*.py" -v
"""
import gzip
import io
import json
import os
import re
import struct
import subprocess
import sys
import tarfile
import tempfile
import unittest
from pathlib import Path

import yaml

sys.path.insert(0, str(Path(__file__).resolve().parent))
import desktop  # noqa: E402
import gochecks  # noqa: E402
import lib  # noqa: E402
from lib import CIError  # noqa: E402

ROOT = Path(__file__).resolve().parent.parent
WORKFLOW = ROOT / ".github" / "workflows" / "ci.yml"


class TempDir(unittest.TestCase):
    def setUp(self):
        self._tmp = tempfile.TemporaryDirectory()
        self.tmp = Path(self._tmp.name)

    def tearDown(self):
        self._tmp.cleanup()

    def write(self, name, data):
        path = self.tmp / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
        return path


def ar(members):
    """Builds an ar archive from (name, data) pairs."""
    out = b"!<arch>\n"
    for name, data in members:
        out += f"{name + '/':<16}{0:<12}{0:<6}{0:<6}{'100644':<8}{len(data):<10}`\n".encode("ascii")
        out += data + (b"\n" if len(data) % 2 else b"")
    return out


def tar_gz(members):
    """Builds a .tar.gz from tarfile.TarInfo-or-(name, data) entries."""
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w:gz") as tf:
        for m in members:
            if isinstance(m, tarfile.TarInfo):
                tf.addfile(m)
            else:
                info = tarfile.TarInfo(m[0])
                info.size = len(m[1])
                tf.addfile(info, io.BytesIO(m[1]))
    return buf.getvalue()


def pe(machine, sections=3, magic=b"\x0b\x02"):
    """Builds the headers of a PE file."""
    dos = b"MZ" + b"\0" * 58 + struct.pack("<I", 64)
    coff = b"PE\0\0" + struct.pack("<HHIIIHH", machine, sections, 0, 0, 0, 240, 0x22)
    return dos + coff + magic + b"\0" * (238 + 40 * sections)


def dmg(payload=b"x" * 4096):
    """Builds a file with a UDIF trailer describing payload as its data fork."""
    trailer = bytearray(512)
    trailer[:4] = b"koly"
    struct.pack_into(">I", trailer, 4, 4)
    struct.pack_into(">I", trailer, 8, 512)
    struct.pack_into(">QQ", trailer, 24, 0, len(payload))
    return payload + bytes(trailer)


class DebFormat(TempDir):
    good = [("debian-binary", b"2.0\n"), ("control.tar.xz", b"control"), ("data.tar.zst", b"payload!")]

    def test_valid(self):
        self.assertEqual(lib.check_package(self.write("a.deb", ar(self.good))), ".deb")

    def test_odd_sized_member_is_padded(self):
        members = [("debian-binary", b"2.0\n"), ("control.tar.gz", b"odd"), ("data.tar.gz", b"x")]
        self.assertEqual(lib.check_package(self.write("a.deb", ar(members))), ".deb")

    def test_invalid(self):
        cases = {
            "not ar": b"hello world, this is not an archive",
            "empty": b"",
            "no data archive": ar(self.good[:2]),
            "wrong order": ar([self.good[1], self.good[0], self.good[2]]),
            "wrong version": ar([("debian-binary", b"3.0\n")] + self.good[1:]),
            "truncated": ar(self.good)[:-5],
        }
        for name, data in cases.items():
            with self.subTest(name), self.assertRaises(CIError):
                lib.check_package(self.write("a.deb", data))


class TarGzFormat(TempDir):
    def test_valid(self):
        data = tar_gz([("app/bin", b"binary"), ("./app/readme", b"text")])
        self.assertEqual(lib.check_package(self.write("a.tar.gz", data)), ".tar.gz")

    def test_unsafe_members(self):
        link = tarfile.TarInfo("app/link")
        link.type = tarfile.SYMTYPE
        link.linkname = "/etc/passwd"
        cases = {
            "parent": [("../evil", b"x")],
            "nested parent": [("app/../../evil", b"x")],
            "absolute": [("/etc/evil", b"x")],
            "backslash": [("app\\evil", b"x")],
            "drive": [("C:evil", b"x")],
            "symlink": [("app/ok", b"x"), link],
            "duplicate": [("app/a", b"1"), ("app/a", b"2")],
            "no files": [],
        }
        for name, members in cases.items():
            with self.subTest(name), self.assertRaises(CIError):
                lib.check_package(self.write("a.tar.gz", tar_gz(members)))

    def test_truncated_and_not_gzip(self):
        data = tar_gz([("app/bin", os.urandom(200_000))])
        for name, bad in {"truncated": data[: len(data) // 2], "not gzip": b"plain text"}.items():
            with self.subTest(name), self.assertRaises(CIError):
                lib.check_package(self.write("a.tar.gz", bad))

    def test_safe_member_name(self):
        for name in ("a", "a/b", "./a/b", "a/b/"):
            self.assertTrue(lib.safe_member_name(name), name)
        for name in ("", "/a", "..", "a/../b", "a//b", "a\\b", "c:a", "./"):
            self.assertFalse(lib.safe_member_name(name), name)


class PEFormat(TempDir):
    def test_architectures(self):
        for machine, arch in ((0x8664, "amd64"), (0xAA64, "arm64"), (0x14C, "386")):
            path = self.write("setup.exe", pe(machine))
            self.assertEqual(lib.pe_machine(path), arch)
            self.assertEqual(lib.check_package(path), ".exe")
            self.assertEqual(lib.executable_arch(path), ("pe", arch))

    def test_invalid(self):
        good = pe(0x8664)
        cases = {
            "no MZ": b"ZM" + good[2:],
            "no PE signature": good[:64] + b"XX\0\0" + good[68:],
            "unknown machine": pe(0x1234),
            "no sections": pe(0x8664, sections=0),
            "bad optional magic": pe(0x8664, magic=b"\0\0"),
            "truncated": good[:100],
            "offset past the end": good[:60] + struct.pack("<I", 10_000) + good[64:],
        }
        for name, data in cases.items():
            with self.subTest(name), self.assertRaises(CIError):
                lib.check_package(self.write("setup.exe", data))


class DMGFormat(TempDir):
    def test_valid(self):
        self.assertEqual(lib.check_package(self.write("a.dmg", dmg())), ".dmg")

    def test_invalid(self):
        good = dmg()
        bad_fork = bytearray(good)
        struct.pack_into(">QQ", bad_fork, len(good) - 512 + 24, 0, 10**9)
        cases = {
            "no trailer": b"x" * 5000,
            "too short": b"koly",
            "wrong trailer size": good[: len(good) - 512 + 8] + struct.pack(">I", 100) + good[len(good) - 512 + 12 :],
            "data fork past the end": bytes(bad_fork),
        }
        for name, data in cases.items():
            with self.subTest(name), self.assertRaises(CIError):
                lib.check_package(self.write("a.dmg", data))


class UnknownPackage(TempDir):
    def test_other_extensions_are_rejected(self):
        with self.assertRaises(CIError):
            lib.check_package(self.write("a.zip", b"PK\x03\x04"))


class RealExecutables(TempDir):
    """Architecture detection against binaries the Go toolchain really builds."""

    def test_six_targets(self):
        (self.tmp / "src").mkdir()
        self.write("src/go.mod", b"module probe\n\ngo 1.21\n")
        self.write("src/main.go", b"package main\n\nfunc main() {}\n")
        formats = {"linux": "elf", "windows": "pe", "darwin": "macho"}
        for target, (goos, goarch, _, _) in lib.TARGETS.items():
            with self.subTest(target):
                out = self.tmp / f"probe-{target}"
                env = dict(os.environ, GOOS=goos, GOARCH=goarch, CGO_ENABLED="0", GOWORK="off", GOFLAGS="-buildvcs=false")
                subprocess.run(["go", "build", "-o", str(out), "."], cwd=self.tmp / "src", env=env, check=True)
                self.assertEqual(lib.executable_arch(out), (formats[goos], goarch))

    def test_not_an_executable(self):
        for name, data in {"text": b"#!/bin/sh\necho hi\n", "universal mach-o": b"\xca\xfe\xba\xbe" + b"\0" * 60, "32-bit elf": b"\x7fELF\x01\x01" + b"\0" * 58}.items():
            with self.subTest(name), self.assertRaises(CIError):
                lib.executable_arch(self.write("x", data))
        link = self.tmp / "link"
        link.symlink_to(self.write("real", pe(0x8664)))
        with self.assertRaises(CIError):
            lib.executable_arch(link)


class FindPackages(TempDir):
    def test_linux_needs_both_formats(self):
        self.write("linux-amd64/app_1.0_amd64.deb", b"x")
        with self.assertRaisesRegex(CIError, r"no \.tar\.gz package"):
            lib.find_packages(self.tmp, "linux-amd64")
        self.write("linux-amd64/app-1.0-linux-amd64.tar.gz", b"x")
        found = lib.find_packages(self.tmp, "linux-amd64")
        self.assertEqual([p.name for p in found], ["app_1.0_amd64.deb", "app-1.0-linux-amd64.tar.gz"])

    def test_duplicates_are_an_error(self):
        self.write("a/one.dmg", b"x")
        self.write("b/two.dmg", b"x")
        with self.assertRaisesRegex(CIError, "more than one"):
            lib.find_packages(self.tmp, "macos-arm64")

    def test_windows_takes_the_installer_not_the_program(self):
        self.write("windows-amd64/AI Network Manager.exe", b"x")
        with self.assertRaisesRegex(CIError, r"no \.exe package"):
            lib.find_packages(self.tmp, "windows-amd64")
        self.write("windows-amd64/ai-network-manager-setup-0.1.0-amd64.exe", b"x")
        found = lib.find_packages(self.tmp, "windows-amd64")
        self.assertEqual([p.name for p in found], ["ai-network-manager-setup-0.1.0-amd64.exe"])

    def test_other_platforms_packages_do_not_count(self):
        self.write("x/app.deb", b"x")
        self.write("x/app.tar.gz", b"x")
        with self.assertRaises(CIError):
            lib.find_packages(self.tmp, "macos-amd64")
        with self.assertRaises(CIError):
            lib.find_packages(self.tmp / "missing", "linux-amd64")


class Desktop(TempDir):
    def test_slug(self):
        self.assertEqual(desktop.slug_of({"name": "AI Network Manager"}), "ai-network-manager")
        self.assertEqual(desktop.slug_of({"name": "  Foo__Bar 2 "}), "foo-bar-2")
        self.assertEqual(desktop.slug_of({"name": "X", "slug": "custom"}), "custom")

    def test_slug_matches_the_app(self):
        config = desktop.app_config()
        self.assertEqual(desktop.slug_of(config), "ai-network-manager")

    def test_require_empty(self):
        fresh = self.tmp / "out"
        desktop.require_empty(fresh)
        self.assertTrue(fresh.is_dir())
        desktop.require_empty(fresh)
        (fresh / "stale.deb").write_bytes(b"old")
        with self.assertRaisesRegex(CIError, "not empty"):
            desktop.require_empty(fresh)
        with self.assertRaises(CIError):
            desktop.require_empty(self.write("file", b"x"))

    def test_marker(self):
        token = "abc123"
        good = self.write("ready.json", json.dumps({"token": token, "status": "ready"}).encode())
        desktop.verify_marker(good, token)
        cases = {
            "another token": json.dumps({"token": "other", "status": "ready"}).encode(),
            "extra field": json.dumps({"token": token, "status": "ready", "x": 1}).encode(),
            "not ready": json.dumps({"token": token, "status": "starting"}).encode(),
            "bare token": token.encode(),
            "not json": b"{",
            "oversized": json.dumps({"token": token, "status": "ready", "pad": "x" * 5000}).encode(),
        }
        for name, data in cases.items():
            with self.subTest(name), self.assertRaises(CIError):
                desktop.verify_marker(self.write(f"{name}.json", data), token)
        with self.assertRaises(CIError):
            desktop.verify_marker(self.tmp / "missing.json", token)

    def test_installation_refused_off_a_hosted_runner(self):
        old = {k: os.environ.pop(k, None) for k in ("GITHUB_ACTIONS", "RUNNER_ENVIRONMENT")}
        try:
            self.assertFalse(desktop.on_hosted_runner())
            with self.assertRaisesRegex(CIError, "GitHub-hosted runner"):
                desktop.main([desktop.native_target()])
            os.environ.update(GITHUB_ACTIONS="true", RUNNER_ENVIRONMENT="self-hosted")
            self.assertFalse(desktop.on_hosted_runner())
        finally:
            for k, v in old.items():
                os.environ.pop(k, None)
                if v is not None:
                    os.environ[k] = v

    def test_foreign_target_refused(self):
        foreign = next(t for t in lib.TARGETS if t != desktop.native_target())
        with self.assertRaisesRegex(CIError, "native runner"):
            desktop.main([foreign, "--build-only"])


class GoChecks(TempDir):
    def test_modules_found(self):
        for d in ("a", "b/c", "node_modules/x", ".git/y", "ci/.output/z"):
            self.write(f"{d}/go.mod", b"module m\n")
        self.assertEqual(gochecks.modules(self.tmp), ["a", "b/c"])

    def test_repository_modules(self):
        found = gochecks.modules()
        for required in gochecks.REQUIRED:
            self.assertIn(required, found)

    def test_commands(self):
        vet, test = gochecks.commands("packages/mihomo", system="Linux", have_xvfb=True)
        self.assertEqual(vet, ["go", "-C", "packages/mihomo", "vet", "./..."])
        self.assertEqual(test, ["go", "-C", "packages/mihomo", "test", "-count=1", "-v", "./..."])
        _, test = gochecks.commands("apps/desktop", system="Linux", have_xvfb=True)
        self.assertEqual(test[:2], ["xvfb-run", "-a"])
        _, test = gochecks.commands("apps/desktop", system="Darwin", have_xvfb=False)
        self.assertEqual(test[0], "go")


class Workflow(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.text = WORKFLOW.read_text(encoding="utf-8")
        cls.doc = yaml.safe_load(cls.text)
        # YAML 1.1 reads the key `on` as the boolean true.
        cls.on = cls.doc.get("on", cls.doc.get(True))

    def test_triggers(self):
        # Manual only: the DevKit workflow is what runs on a push.
        self.assertEqual(set(self.on), {"workflow_dispatch"})
        self.assertNotIn("pull_request_target", self.text)

    def test_permissions_and_secrets(self):
        self.assertEqual(self.doc["permissions"], {"contents": "read"})
        for job in self.doc["jobs"].values():
            self.assertNotIn("permissions", job)
        self.assertNotRegex(self.text, r"secrets\.")
        self.assertNotIn("GITHUB_TOKEN", self.text)

    def test_six_desktop_targets_on_their_runners(self):
        jobs = self.doc["jobs"]
        for target, (_, _, runner, _) in lib.TARGETS.items():
            with self.subTest(target):
                job = jobs[f"desktop-{target}"]
                self.assertEqual(job["runs-on"], runner)
                runs = [s.get("run", "") for s in job["steps"]]
                self.assertIn(f"python ci/desktop.py {target}", runs)
                self.assertFalse(any("--build-only" in r for r in runs), "CI must install and smoke-test")
                self.assertNotIn("continue-on-error", json.dumps(job))
                self.assertNotIn("if", job)
                uploads = [s for s in job["steps"] if "upload-artifact" in s.get("uses", "")]
                self.assertEqual(len(uploads), 1)
                self.assertEqual(uploads[0]["with"]["if-no-files-found"], "error")
        self.assertEqual(len([j for j in jobs if j.startswith("desktop-")]), 6)

    def test_go_checks_job(self):
        job = self.doc["jobs"]["go-checks"]
        self.assertEqual(job["runs-on"], "ubuntu-24.04")
        self.assertIn("python ci/gochecks.py", [s.get("run", "") for s in job["steps"]])

    def test_actions_are_pinned_to_commits(self):
        uses = [s["uses"] for job in self.doc["jobs"].values() for s in job["steps"] if "uses" in s]
        self.assertTrue(uses)
        for u in uses:
            with self.subTest(u):
                self.assertRegex(u, r"^actions/[a-z-]+@[0-9a-f]{40}$")

    def test_checkout_keeps_no_credentials(self):
        for name, job in self.doc["jobs"].items():
            checkouts = [s for s in job["steps"] if s.get("uses", "").startswith("actions/checkout@")]
            self.assertEqual(len(checkouts), 1, name)
            self.assertIs(checkouts[0]["with"]["persist-credentials"], False, name)

    def test_no_step_can_fail_quietly(self):
        self.assertNotIn("continue-on-error", self.text)
        self.assertIsNone(re.search(r"\|\|\s*true", self.text))


if __name__ == "__main__":
    unittest.main()


class DevKitAdapters(unittest.TestCase):
    def test_modules_per_target(self):
        import devkit_checks

        found = ["apps/desktop", "packages/design-tokens", "packages/mihomo", "services/api", "tests/backend"]
        self.assertEqual(devkit_checks.modules_for("linux-amd64", found), found)
        for target in ("macos-arm64", "windows-amd64", "linux-arm64"):
            self.assertEqual(devkit_checks.modules_for(target, found), ["apps/desktop", "packages/design-tokens", "services/api"])

    def test_devkit_config(self):
        config = json.loads((ROOT / ".devkit" / "ci.json").read_text(encoding="utf-8"))
        self.assertEqual(config["profile"], "custom")
        self.assertIs(config["required"], True)
        self.assertEqual(sorted(config["targets"]), sorted(lib.TARGETS))
        self.assertEqual(config["checks"], [["python", "ci/devkit_checks.py"]])
        self.assertEqual(config["build"], [["python", "ci/devkit_build.py", ".devkit-ci-output"]])

    def test_build_adapter_needs_an_empty_directory(self):
        import devkit_build

        with tempfile.TemporaryDirectory() as tmp:
            (Path(tmp) / "stale").write_text("x")
            with self.assertRaisesRegex(CIError, "empty"):
                devkit_build.main(["devkit_build.py", tmp])
        with self.assertRaises(CIError):
            devkit_build.main(["devkit_build.py"])

    def test_xvfb_is_required_on_ci(self):
        old = os.environ.get("GITHUB_ACTIONS")
        os.environ["GITHUB_ACTIONS"] = "true"
        try:
            with self.assertRaisesRegex(CIError, "xvfb-run"):
                gochecks.commands("apps/desktop", system="Linux", have_xvfb=False)
            gochecks.commands("packages/mihomo", system="Linux", have_xvfb=False)
        finally:
            os.environ.pop("GITHUB_ACTIONS", None)
            if old is not None:
                os.environ["GITHUB_ACTIONS"] = old


class GoToolchain(unittest.TestCase):
    def test_on_path(self):
        self.assertIsNone(lib.go_bin_dir({}, which=lambda _: "/usr/bin/go"))

    def test_from_the_tool_cache(self):
        env = {"GOROOT_1_22_X64": "/opt/go/1.22", "GOROOT_1_24_X64": "/opt/go/1.24", "GOROOT_1_9_X64": "/opt/go/1.9", "PATH": "/bin"}
        self.assertEqual(lib.go_bin_dir(env, which=lambda _: None), os.path.join("/opt/go/1.24", "bin"))
        self.assertEqual(lib.go_bin_dir({"GOROOT_1_23_ARM64": "/x"}, which=lambda _: None), os.path.join("/x", "bin"))

    def test_none(self):
        with self.assertRaisesRegex(CIError, "no Go toolchain"):
            lib.go_bin_dir({"PATH": "/bin", "GOROOT": "/somewhere"}, which=lambda _: None)
