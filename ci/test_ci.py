"""Tests of the CI scripts. Run from the repository root:

    python3 -m unittest discover -s ci -p "test_*.py" -v
"""
import contextlib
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
import time
import unittest
import unittest.mock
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

    def test_reset_dir(self):
        fresh = self.tmp / "out"
        desktop.reset_dir(fresh)
        self.assertTrue(fresh.is_dir())
        # What an earlier run left is gone, so the script can run again.
        (fresh / "linux-amd64").mkdir()
        (fresh / "linux-amd64" / "stale.deb").write_bytes(b"old")
        desktop.reset_dir(fresh)
        self.assertEqual(list(fresh.iterdir()), [])
        with self.assertRaises(CIError):
            desktop.reset_dir(self.write("file", b"x"))
        target = self.tmp / "elsewhere"
        target.mkdir()
        (target / "keep").write_bytes(b"x")
        (self.tmp / "link").symlink_to(target)
        with self.assertRaises(CIError):
            desktop.reset_dir(self.tmp / "link")
        self.assertTrue((target / "keep").exists())

    def test_output_directories_are_the_scripts_own(self):
        self.assertEqual(desktop.OUT_DIR, ROOT / "ci" / ".output")
        self.assertEqual(desktop.ARTIFACT_DIR, ROOT / "ci" / ".artifact")

    def test_resource_directory_of_an_installed_program(self):
        exe = Path("/x/AI Network Manager.app/Contents/MacOS/AI Network Manager")
        self.assertEqual(desktop.resources_of(exe, "darwin"), Path("/x/AI Network Manager.app/Contents/Resources"))
        self.assertEqual(desktop.resources_of(Path("/opt/a/a"), "linux"), Path("/opt/a"))
        self.assertEqual(desktop.resources_of(Path("C:/a/A.exe"), "windows"), Path("C:/a"))

    def test_an_installer_cannot_be_looked_into_without_installing_it(self):
        config = {"name": "AI Network Manager"}
        for kind, target in ((".exe", "windows-amd64"), (".dmg", "macos-arm64")):
            with self.subTest(kind), self.assertRaisesRegex(CIError, "--build-only"):
                desktop.package_files(Path("x" + kind), kind, target, config, build_only=True)
            self.assertIsNone(desktop.package_files(Path("x" + kind), kind, target, config, build_only=False))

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


class ReleaseDependencies(unittest.TestCase):
    """What the client's modules link into a release build (`go list -deps`,
    tests left out): no test-only package, and the port interface stands on
    the standard library alone."""

    ROOT = Path(__file__).resolve().parent.parent

    def deps(self, module, goos=None):
        env = dict(os.environ, GOOS=goos, CGO_ENABLED="0") if goos else None
        out = subprocess.run(["go", "-C", module, "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}} {{.ImportPath}}", "./..."], cwd=self.ROOT, env=env, capture_output=True, text=True, check=True).stdout
        return [line.split() for line in out.splitlines() if line.strip()]

    def test_no_test_packages_in_release_builds(self):
        # The system proxy has one implementation per platform: each is checked.
        cases = [(m, None) for m in ("packages/clientcore", "packages/diagnostics", "packages/mihomo")]
        cases += [("packages/sysproxy", goos) for goos in ("linux", "darwin", "windows")]
        for module, goos in cases:
            with self.subTest(module=module, goos=goos):
                listed = self.deps(module, goos)
                self.assertTrue(listed, module)
                paths = [parts[-1] for parts in listed]
                self.assertFalse([p for p in paths if p.startswith("github.com/jumpsre/ainm/tests/")], module)
                self.assertNotIn("testing", paths, module)
                self.assertFalse([p for p in paths if "mock" in p.lower()], module)

    def test_the_client_core_links_the_system_proxy(self):
        paths = [parts[-1] for parts in self.deps("packages/clientcore")]
        self.assertIn("github.com/jumpsre/ainm/packages/sysproxy", paths)

    def test_port_uses_the_standard_library_only(self):
        outside = [parts[0] for parts in self.deps("apps/desktop/port") if len(parts) == 2 and parts[0] != "github.com/jumpsre/ainm/apps/desktop/port"]
        self.assertEqual(outside, [])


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

    def test_system_proxy_tests_change_the_system_only_on_a_hosted_runner(self):
        with unittest.mock.patch.dict(os.environ):
            os.environ.pop("GITHUB_ACTIONS", None)
            os.environ.pop("RUNNER_ENVIRONMENT", None)
            self.assertFalse(gochecks.on_hosted_runner())
            tagged_vet = ["go", "-C", "packages/sysproxy", "vet", "-tags", "sysproxy", "./..."]
            tagged = ["go", "-C", "packages/sysproxy", "test", "-tags", "sysproxy", "-count=1", "-v", "./..."]
            # On a hosted runner: the tagged tests, on Linux in a session bus of their own.
            for system in ("Linux", "Darwin", "Windows"):
                with self.subTest(system):
                    vet, test = gochecks.commands("packages/sysproxy", system=system, have_xvfb=False, hosted=True, have_dbus=True)
                    self.assertEqual(vet, tagged_vet)
                    self.assertEqual(test, ["dbus-run-session", "--", *tagged] if system == "Linux" else tagged)
                    self.assertEqual(gochecks.environment(test), {"AINM_SYSPROXY_TEST": "1"})
                    self.assertEqual(gochecks.environment(vet), {})
            with self.assertRaisesRegex(CIError, "dbus-run-session"):
                gochecks.commands("packages/sysproxy", system="Linux", hosted=True, have_dbus=False)
            # Anywhere else (this machine): vetted with the tag, which only compiles; the
            # tests that change nothing run, without the tag and without the variable.
            for system in ("Linux", "Darwin", "Windows"):
                vet, test = gochecks.commands("packages/sysproxy", system=system, hosted=False, have_dbus=True)
                self.assertEqual(vet, tagged_vet)
                self.assertEqual(test, ["go", "-C", "packages/sysproxy", "test", "-count=1", "-v", "./..."])
                self.assertNotIn("sysproxy", test[3:])
                self.assertEqual(gochecks.environment(test), {})
            self.assertEqual(gochecks.commands("packages/sysproxy", system="Linux")[1], test)
            # Other modules never get the variable.
            for module in ("packages/clientcore", "apps/desktop"):
                for argv in gochecks.commands(module, system="Linux", have_xvfb=True, hosted=True, have_dbus=True):
                    self.assertEqual(gochecks.environment(argv), {}, module)
            # A runner that is not GitHub-hosted is refused rather than quietly left untested.
            os.environ.update(GITHUB_ACTIONS="true", RUNNER_ENVIRONMENT="self-hosted")
            self.assertFalse(gochecks.on_hosted_runner())
            with self.assertRaisesRegex(CIError, "GitHub-hosted runner"):
                gochecks.commands("packages/sysproxy", system="Linux")
            os.environ["RUNNER_ENVIRONMENT"] = "github-hosted"
            self.assertTrue(gochecks.on_hosted_runner())
            self.assertEqual(gochecks.commands("packages/sysproxy", system="Darwin")[1], tagged)

    HOSTED = {"GITHUB_ACTIONS": "true", "RUNNER_ENVIRONMENT": "github-hosted", "PATH": "/usr/bin", "HOME": "/home/runner"}
    PRIVILEGED = [sys.executable, "ci/gochecks.py", "helper-privileged"]

    def test_helper_privileged_tests_are_a_step_only_on_a_hosted_linux_runner(self):
        vet = ["go", "-C", "apps/helper", "vet", "./..."]
        tagged = ["go", "-C", "apps/helper", "vet", "-tags", "helper", "./..."]
        test = ["go", "-C", "apps/helper", "test", "-count=1", "-v", "./..."]
        with unittest.mock.patch.dict(os.environ):
            os.environ.pop("GITHUB_ACTIONS", None)
            os.environ.pop("RUNNER_ENVIRONMENT", None)
            # On a hosted Linux runner: everything, the privileged tests last.
            self.assertEqual(gochecks.commands("apps/helper", system="Linux", hosted=True), [vet, tagged, test, self.PRIVILEGED])
            # Anywhere else on Linux (this machine): vetted with the tag, which only
            # compiles the privileged tests; the unprivileged tests run.
            self.assertEqual(gochecks.commands("apps/helper", system="Linux", hosted=False), [vet, tagged, test])
            self.assertEqual(gochecks.commands("apps/helper", system="Linux"), [vet, tagged, test])
            # The other platforms compile what little of the helper there is, hosted or not.
            for system in ("Darwin", "Windows"):
                for hosted in (True, False):
                    self.assertEqual(gochecks.commands("apps/helper", system=system, hosted=hosted), [vet, test], (system, hosted))
            for argv in (vet, tagged, test, self.PRIVILEGED):
                self.assertEqual(gochecks.environment(argv), {})
                self.assertNotIn("sudo", argv)
            # A runner that is not GitHub-hosted is refused rather than quietly left untested.
            os.environ.update(GITHUB_ACTIONS="true", RUNNER_ENVIRONMENT="self-hosted")
            with self.assertRaisesRegex(CIError, "GitHub-hosted runner"):
                gochecks.commands("apps/helper", system="Linux")
            os.environ["RUNNER_ENVIRONMENT"] = "github-hosted"
            self.assertEqual(gochecks.commands("apps/helper", system="Linux")[-1], self.PRIVILEGED)

    def test_helper_privileged_tests_are_compiled_first_and_run_with_sudo(self):
        binary = self.tmp / "ainm-helper.test"
        build, run = gochecks.helper_privileged_steps(binary, system="Linux", environ=self.HOSTED)
        # As the runner's user, with Go's own environment.
        self.assertEqual(build, ["go", "-C", "apps/helper", "test", "-tags", "helper", "-c", "-o", str(binary), "."])
        # Then the binary itself under sudo, never `sudo go test`; the two
        # variables the tests check are handed over, as sudo drops them.
        self.assertEqual(run, ["sudo", "env", "GITHUB_ACTIONS=true", "RUNNER_ENVIRONMENT=github-hosted", str(binary), "-test.run", "^TestPrivileged", "-test.count=1", "-test.timeout=10m", "-test.v"])
        self.assertNotIn("go", run)
        _, run = gochecks.helper_privileged_steps(binary, system="Linux", environ=dict(self.HOSTED, AINM_MIHOMO_CACHE="/cache"))
        self.assertEqual(run[2:6], ["GITHUB_ACTIONS=true", "RUNNER_ENVIRONMENT=github-hosted", "AINM_MIHOMO_CACHE=/cache", str(binary)])
        with self.assertRaisesRegex(CIError, "absolute"):
            gochecks.helper_privileged_steps(Path("ainm-helper.test"), system="Linux", environ=self.HOSTED)

    def test_helper_privileged_tests_are_refused_anywhere_else(self):
        refused = {
            "a development machine": ("Linux", {"PATH": "/usr/bin"}),
            "a self-hosted runner": ("Linux", dict(self.HOSTED, RUNNER_ENVIRONMENT="self-hosted")),
            "no RUNNER_ENVIRONMENT": ("Linux", {"GITHUB_ACTIONS": "true"}),
            "no GITHUB_ACTIONS": ("Linux", {"RUNNER_ENVIRONMENT": "github-hosted"}),
            "a hosted macOS runner": ("Darwin", self.HOSTED),
            "a hosted Windows runner": ("Windows", self.HOSTED),
        }
        ran = []

        def run(argv, **kwargs):
            ran.append(argv)
            return subprocess.CompletedProcess(argv, 0, "TestPrivilegedX\n", "")

        for name, (system, environ) in refused.items():
            with self.subTest(name):
                with self.assertRaisesRegex(CIError, "only on a GitHub-hosted Linux runner"):
                    gochecks.helper_privileged_steps(self.tmp / "t", system=system, environ=environ)
                with self.assertRaisesRegex(CIError, "only on a GitHub-hosted Linux runner"):
                    gochecks.helper_privileged(run=run, system=system, environ=environ)
        # Nothing was compiled, let alone run.
        self.assertEqual(ran, [])
        # This machine, through the script's own argument: refused the same way.
        with unittest.mock.patch.dict(os.environ):
            os.environ.pop("GITHUB_ACTIONS", None)
            os.environ.pop("RUNNER_ENVIRONMENT", None)
            with self.assertRaisesRegex(CIError, "only on a GitHub-hosted Linux runner"):
                gochecks.main(["helper-privileged"])
        with self.assertRaisesRegex(CIError, "usage"):
            gochecks.main(["something-else"])

    def test_helper_privileged_run(self):
        listed = "TestPrivilegedNetworkNamespace\nTestPrivilegedSystemdInstallation\n"

        def runner(calls, fail=None, listing=listed):
            def run(argv, cwd, **kwargs):
                calls.append(argv)
                self.assertEqual(cwd, ROOT)
                if argv[1:2] == ["-test.list"]:
                    # Listing runs nothing and is not privileged.
                    self.assertEqual(kwargs, {"capture_output": True, "text": True})
                    return subprocess.CompletedProcess(argv, 0, listing, "")
                self.assertEqual(kwargs, {})
                return subprocess.CompletedProcess(argv, 1 if argv[0] == fail else 0)
            return run

        calls = []
        with contextlib.redirect_stdout(io.StringIO()) as printed:
            gochecks.helper_privileged(run=runner(calls), system="Linux", environ=self.HOSTED)
        binary = Path(calls[0][calls[0].index("-o") + 1])
        self.assertEqual(calls, [*gochecks.helper_privileged_steps(binary, system="Linux", environ=self.HOSTED)[:1], [str(binary), "-test.list", "^TestPrivileged"],
                                 gochecks.helper_privileged_steps(binary, system="Linux", environ=self.HOSTED)[1]])
        self.assertEqual([c[0] for c in calls], ["go", str(binary), "sudo"])
        self.assertIn("TestPrivilegedNetworkNamespace, TestPrivilegedSystemdInstallation", printed.getvalue())
        # The binary is built outside the working tree and does not stay.
        self.assertNotIn(ROOT, binary.parents)
        self.assertFalse(binary.parent.exists())
        # A compile that fails, or a binary with no such test, never reaches sudo.
        for name, options, message in (("compile", {"fail": "go"}, "exit code 1"), ("no tests", {"listing": "ok\n"}, "no test matching")):
            calls = []
            with self.subTest(name), self.assertRaisesRegex(CIError, message), contextlib.redirect_stdout(io.StringIO()):
                gochecks.helper_privileged(run=runner(calls, **options), system="Linux", environ=self.HOSTED)
            self.assertFalse([c for c in calls if c[0] == "sudo"], name)
        calls = []
        with self.assertRaisesRegex(CIError, "exit code 1"), contextlib.redirect_stdout(io.StringIO()):
            gochecks.helper_privileged(run=runner(calls, fail="sudo"), system="Linux", environ=self.HOSTED)

    def test_the_helper_has_the_privileged_tests(self):
        source = (ROOT / "apps" / "helper" / "privileged_linux_test.go").read_text(encoding="utf-8")
        self.assertTrue(source.startswith("//go:build helper\n"))
        names = re.findall(r"^func (Test\w+)\(t \*testing\.T\)", source, re.M)
        self.assertGreaterEqual(len(names), 2)
        for name in names:
            self.assertRegex(name, gochecks.HELPER_RUN)
        # The tests refuse by the same two variables this script hands them.
        for variable in ("GITHUB_ACTIONS", "RUNNER_ENVIRONMENT"):
            self.assertIn(f'os.Getenv("{variable}")', source)
            self.assertIn(variable, gochecks.HELPER_ENV)

    def test_runner_setup_installs_what_the_gnome_tests_use(self):
        import devkit_setup

        for package in ("dbus", "dconf-cli", "dconf-gsettings-backend", "libglib2.0-bin", "gsettings-desktop-schemas"):
            self.assertIn(package, devkit_setup.SYSPROXY_PACKAGES)
        calls = []
        with unittest.mock.patch.object(devkit_setup.platform, "system", return_value="Linux"), unittest.mock.patch.object(devkit_setup, "run", calls.append), contextlib.redirect_stdout(io.StringIO()):
            devkit_setup.main()
        # What the helper's privileged tests call on the Linux runners.
        for package in ("iproute2", "curl", "openssl"):
            self.assertIn(package, devkit_setup.HELPER_PACKAGES)
        self.assertEqual(calls[-1], ["sudo", "apt-get", "install", "-y", *devkit_setup.LINUX_PACKAGES, *devkit_setup.SYSPROXY_PACKAGES, *devkit_setup.HELPER_PACKAGES])
        for system in ("Darwin", "Windows"):
            calls.clear()
            with unittest.mock.patch.object(devkit_setup.platform, "system", return_value=system), unittest.mock.patch.object(devkit_setup, "run", calls.append), \
                    unittest.mock.patch.object(devkit_setup, "find_makensis", return_value=Path("makensis")), contextlib.redirect_stdout(io.StringIO()):
                devkit_setup.main()
            self.assertFalse([c for c in calls if c[0] == "sudo"], system)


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




class DevKitAdapters(unittest.TestCase):
    def setUp(self):
        # The same result on a developer's machine and on a runner: the one
        # test about runners sets the variable itself.
        environment = unittest.mock.patch.dict(os.environ)
        environment.start()
        self.addCleanup(environment.stop)
        os.environ.pop("GITHUB_ACTIONS", None)

    def test_modules_per_target(self):
        import devkit_checks

        client = ["apps/desktop", "apps/desktop/port", "apps/helper", "packages/clientcore", "packages/design-tokens", "packages/diagnostics", "packages/mihomo", "packages/sysproxy"]
        found = [*client, "services/api", "tests/backend", "tests/e2e/client"]
        self.assertEqual(list(gochecks.REQUIRED), client)
        self.assertEqual(list(devkit_checks.PORTABLE), client)
        self.assertEqual(devkit_checks.modules_for("linux-amd64", found), found)
        self.assertEqual(devkit_checks.modules_for("linux-arm64", found), [*client, "services/api"])
        self.assertEqual(devkit_checks.vet_only_for("linux-arm64", found), [])
        self.assertEqual(devkit_checks.vet_only_for("linux-amd64", found), [])
        # The API's tests start PostgreSQL in Docker; macOS and Windows runners have none.
        for target in ("macos-amd64", "macos-arm64", "windows-amd64", "windows-arm64"):
            self.assertEqual(devkit_checks.modules_for(target, found), client)
            self.assertEqual(devkit_checks.vet_only_for(target, found), ["services/api"])

    CONSOLE = [
        ["npm", "--prefix", "apps/admin-web", "ci"],
        ["npm", "--prefix", "apps/admin-web", "run", "typecheck"],
        ["npm", "--prefix", "apps/admin-web", "run", "lint"],
        ["npm", "--prefix", "apps/admin-web", "run", "test"],
        ["npm", "--prefix", "apps/admin-web", "run", "build"],
    ]

    def test_linux_amd64_runs_go_then_the_console_then_the_end_to_end_acceptance(self):
        import devkit_checks

        found = ["apps/desktop", "packages/mihomo", "services/api", "tests/backend"]
        # The same on any machine: what the host has is passed in, not looked up.
        for have_xvfb in (True, False):
            commands = devkit_checks.commands_for("linux-amd64", found, python="python3", system="Linux", have_xvfb=have_xvfb)
            go = [argv for module in found for argv in gochecks.commands(module, system="Linux", have_xvfb=have_xvfb)]
            self.assertEqual(len(go), 2 * len(found))
            # Go first, in full; then the console's five checks in their order; the acceptance run last.
            self.assertEqual(commands, go + self.CONSOLE + [["python3", "tests/e2e/run.py"]])
            # On a runner the window test of the desktop client runs under xvfb.
            desktop_test = [c for c in commands if "apps/desktop" in c and "test" in c][0]
            self.assertEqual(desktop_test[:2] == ["xvfb-run", "-a"], have_xvfb)
        self.assertEqual(devkit_checks.commands_for("linux-amd64", found, system="Linux", have_xvfb=True)[-1][0], sys.executable)

    def test_other_targets_run_neither_the_console_nor_the_acceptance(self):
        import devkit_checks

        found = ["apps/desktop", "packages/design-tokens", "packages/mihomo", "services/api", "tests/backend"]
        portable = [m for m in found if m in devkit_checks.PORTABLE]
        others = {"linux-arm64": "Linux", "macos-amd64": "Darwin", "macos-arm64": "Darwin", "windows-amd64": "Windows", "windows-arm64": "Windows"}
        self.assertEqual(sorted([*others, "linux-amd64"]), sorted(lib.TARGETS))
        for target, system in others.items():
            commands = devkit_checks.commands_for(target, found, system=system, have_xvfb=system == "Linux")
            api = [argv for argv in commands if "services/api" in argv]
            if system == "Linux":
                self.assertEqual(len(commands), 2 * (len(portable) + 1), target)
                self.assertEqual([argv[3] for argv in api], ["vet", "test"], target)
            else:
                # Vetted and tested: the desktop client and what it is built from. Only vetted: the API, last.
                self.assertEqual(len(commands), 2 * len(portable) + 1, target)
                self.assertEqual(api, [["go", "-C", "services/api", "vet", "./..."]], target)
                self.assertEqual(commands[-1], api[0], target)
            for argv in commands:
                self.assertNotIn("npm", argv, target)
                self.assertFalse(any("tests/e2e" in a or "admin-web" in a for a in argv), (target, argv))
                # The backend's tests need Docker and the full stack; the client modules (packages/mihomo among them) run everywhere.
                self.assertFalse(any("tests/backend" in a for a in argv), (target, argv))

    def test_every_target_runs_the_system_proxy_tests_with_their_tag(self):
        import devkit_checks

        found = [*gochecks.REQUIRED, "services/api", "tests/backend", "tests/e2e/client"]
        systems = {"linux": "Linux", "macos": "Darwin", "windows": "Windows"}
        tagged = ["go", "-C", "packages/sysproxy", "test", "-tags", "sysproxy", "-count=1", "-v", "./..."]
        for target in lib.TARGETS:
            system = systems[target.split("-")[0]]
            with self.subTest(target):
                commands = devkit_checks.commands_for(target, found, python="python3", system=system, have_xvfb=True, hosted=True, have_dbus=True)
                ours = [argv for argv in commands if "packages/sysproxy" in argv]
                self.assertEqual(ours[0], ["go", "-C", "packages/sysproxy", "vet", "-tags", "sysproxy", "./..."])
                self.assertEqual(ours[1], ["dbus-run-session", "--", *tagged] if system == "Linux" else tagged)
                self.assertEqual(len(ours), 2)
                # Only that step gets the variable the tagged tests require.
                self.assertEqual([argv for argv in commands if gochecks.environment(argv)], [ours[1]])

    def test_only_the_hosted_linux_targets_run_the_helpers_privileged_tests(self):
        import devkit_checks

        found = [*gochecks.REQUIRED, "services/api", "tests/backend", "tests/e2e/client"]
        systems = {"linux": "Linux", "macos": "Darwin", "windows": "Windows"}
        privileged = [sys.executable, "ci/gochecks.py", "helper-privileged"]
        for target in lib.TARGETS:
            system = systems[target.split("-")[0]]
            for hosted in (True, False):
                with self.subTest(target, hosted=hosted):
                    commands = devkit_checks.commands_for(target, found, python="python3", system=system, have_xvfb=True, hosted=hosted, have_dbus=True)
                    ours = [argv for argv in commands if "apps/helper" in argv]
                    self.assertEqual(ours[0], ["go", "-C", "apps/helper", "vet", "./..."])
                    self.assertEqual(ours[-1], ["go", "-C", "apps/helper", "test", "-count=1", "-v", "./..."])
                    # On Linux the tag is vetted too, which compiles the privileged tests; elsewhere there is nothing of them.
                    self.assertEqual(ours[1:-1], [["go", "-C", "apps/helper", "vet", "-tags", "helper", "./..."]] if system == "Linux" else [])
                    self.assertEqual(commands.count(privileged), 1 if hosted and system == "Linux" else 0)
                    if privileged in commands:
                        self.assertEqual(commands[commands.index(privileged) - 1], ours[-1])
                    self.assertFalse([argv for argv in commands if "sudo" in argv])

    def test_a_step_gets_the_environment_its_tests_need(self):
        import devkit_checks

        script = "import os, sys; sys.exit(0 if os.environ.get('AINM_SYSPROXY_TEST', 'unset') == sys.argv[1] else 9)"
        with unittest.mock.patch.dict(os.environ):
            os.environ.pop("AINM_SYSPROXY_TEST", None)
            # The argv looks like a check to gochecks.environment; the script ignores the rest.
            self.assertEqual(devkit_checks.run_step([sys.executable, "-c", script, "1", "test", "-tags", "sysproxy"], timeout=60), 0)
            self.assertEqual(devkit_checks.run_step([sys.executable, "-c", script, "unset", "test", "-tags", "stack"], timeout=60), 0)
            self.assertNotIn("AINM_SYSPROXY_TEST", os.environ)

    def test_the_first_failing_step_ends_the_run(self):
        import devkit_checks

        commands = devkit_checks.commands_for("linux-amd64", ["services/api"], python="python3", system="Linux", have_xvfb=False)
        self.assertEqual(len(commands), 2 + 5 + 1)
        quiet = lambda *_: None  # noqa: E731
        for failing in range(len(commands)):
            ran = []

            def step(argv, timeout, failing=failing, ran=ran):
                ran.append(argv)
                self.assertGreater(timeout, 0)
                return 1 if len(ran) - 1 == failing else 0

            with self.assertRaisesRegex(CIError, "exit code 1"):
                devkit_checks.run_all(commands, step=step, out=quiet)
            # Everything before it ran, it ran, and nothing after it did.
            self.assertEqual(ran, commands[: failing + 1])
        ran = []
        lines = []
        devkit_checks.run_all(commands, step=lambda argv, timeout: ran.append(argv) or 0, out=lines.append)
        self.assertEqual(ran, commands)
        self.assertIn("time per step", lines[-1])

    def test_progress_lines_are_written_at_once(self):
        import devkit_checks

        # Through a pipe, as on a runner: the line must be there before the step's own output.
        script = (
            "import sys; sys.path.insert(0, 'ci'); import devkit_checks\n"
            "devkit_checks.run_all([[sys.executable, '-c', 'print(\"from the step\", flush=True)']])\n"
        )
        done = subprocess.run([sys.executable, "-c", script], cwd=ROOT, capture_output=True, text=True, timeout=120)
        self.assertEqual(done.returncode, 0, done.stderr)
        lines = done.stdout.splitlines()
        self.assertTrue(lines[0].startswith("+ "), lines)
        self.assertEqual(lines[1], "from the step")
        self.assertIn("time per step", lines[2])

    def test_the_time_budget_stops_the_run_and_says_where_the_time_went(self):
        import devkit_checks

        commands = [["a"], ["b"], ["c"]]
        quiet = lambda *_: None  # noqa: E731

        # A step that had to be stopped (None) fails the run and names the times.
        now = [0.0]

        def slow(argv, timeout):
            self.assertAlmostEqual(timeout, 100 - now[0])
            if argv == ["b"]:
                now[0] += timeout
                return None
            now[0] += 30
            return 0

        with self.assertRaisesRegex(CIError, r"b: stopped, the time budget of 100s ran out \(a: 30s; b: 70s\)"):
            devkit_checks.run_all(commands, step=slow, budget=100, clock=lambda: now[0], out=quiet)

        # A step is not even started once the budget is gone.
        now = [0.0]
        ran = []

        def exact(argv, timeout):
            ran.append(argv)
            now[0] += 60
            return 0

        with self.assertRaisesRegex(CIError, "used up before `c`"):
            devkit_checks.run_all(commands, step=exact, budget=120, clock=lambda: now[0], out=quiet)
        self.assertEqual(ran, [["a"], ["b"]])
        # The budget leaves room inside the 1800 seconds DevKit's runner allows, grace included.
        self.assertLess(devkit_checks.BUDGET_SECONDS + devkit_checks.GRACE_SECONDS + 10, 1800)
        runner = (ROOT / ".devkit" / "ci_runner.py").read_text(encoding="utf-8")
        self.assertIn("timeout=1800", runner)

    @unittest.skipUnless(os.name == "posix", "process groups are a POSIX feature")
    def test_a_step_that_overruns_is_stopped_with_its_children(self):
        import devkit_checks

        with tempfile.TemporaryDirectory() as tmp:
            marker = Path(tmp) / "child.pid"
            script = (
                "import subprocess, sys, time\n"
                f"child = subprocess.Popen([sys.executable, '-c', 'import time; time.sleep(300)'])\n"
                f"open({str(marker)!r}, 'w').write(str(child.pid))\n"
                "time.sleep(300)\n"
            )
            began = time.monotonic()
            self.assertIsNone(devkit_checks.run_step([sys.executable, "-c", script], timeout=3))
            self.assertLess(time.monotonic() - began, 30)
            child = int(marker.read_text())
            for _ in range(50):
                if not Path(f"/proc/{child}").exists() or "Z" in Path(f"/proc/{child}/stat").read_text().split(")")[-1].split()[:1]:
                    break
                time.sleep(0.1)
            else:
                self.fail("the step's child process is still running")
        self.assertEqual(devkit_checks.run_step([sys.executable, "-c", "raise SystemExit(7)"], timeout=30), 7)

    def test_main_wires_the_target_to_its_checks(self):
        import devkit_checks

        calls = []
        saved = (devkit_checks.ensure_go, devkit_checks.ensure_node, devkit_checks.desktop.native_target, devkit_checks.gochecks.modules)
        found = [*devkit_checks.gochecks.REQUIRED, "services/api", "tests/backend"]
        try:
            devkit_checks.ensure_go = lambda: calls.append("go")
            devkit_checks.ensure_node = lambda: calls.append("node")
            devkit_checks.gochecks.modules = lambda: found
            for target, wants_node in (("linux-amd64", True), ("linux-arm64", False), ("macos-arm64", False), ("windows-amd64", False)):
                calls.clear()
                ran = []
                devkit_checks.desktop.native_target = lambda target=target: target
                with contextlib.redirect_stdout(io.StringIO()) as printed:
                    devkit_checks.main(run=ran.append)
                self.assertIn(f"{target}: checked", printed.getvalue())
                self.assertEqual("only vetted, for want of Docker: services/api" in printed.getvalue(), target.split("-")[0] in ("macos", "windows"), target)
                self.assertEqual(calls, ["go", "node"] if wants_node else ["go"], target)
                self.assertEqual(ran, [devkit_checks.commands_for(target, found)], target)
                self.assertEqual(any("tests/e2e/run.py" in argv for argv in ran[0]), wants_node)
            devkit_checks.gochecks.modules = lambda: ["services/api"]
            with self.assertRaisesRegex(CIError, "missing"):
                devkit_checks.main(run=ran.append)
        finally:
            devkit_checks.ensure_go, devkit_checks.ensure_node, devkit_checks.desktop.native_target, devkit_checks.gochecks.modules = saved

    def test_what_the_full_target_runs_exists(self):
        import devkit_checks

        scripts = json.loads((ROOT / devkit_checks.CONSOLE / "package.json").read_text(encoding="utf-8"))["scripts"]
        for arguments in devkit_checks.CONSOLE_CHECKS:
            if arguments[0] == "run":
                self.assertIn(arguments[1], scripts)
        self.assertTrue((ROOT / devkit_checks.CONSOLE / "package-lock.json").is_file())
        self.assertTrue((ROOT / devkit_checks.END_TO_END).is_file())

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


class NodeToolchain(unittest.TestCase):
    RANGES = ["^20.19.0 || >=22.12.0", "^22.12.0 || ^24.0.0 || >=26.0.0", "^22.22.2 || ^24.15.0 || >=26.0.0", ">=22.19.0", ">= 14"]
    CACHE = {
        "/cache/node": ["18.20.8", "20.19.5", "22.14.0", "22.22.3", "23.11.0", "24.14.1", "notes.txt"],
        "/cache/node/18.20.8": ["x64"],
        "/cache/node/20.19.5": ["x64"],
        "/cache/node/22.14.0": ["x64"],
        "/cache/node/22.22.3": ["x64", "x64.complete"],
        "/cache/node/23.11.0": ["x64"],
        "/cache/node/24.14.1": ["x64"],
    }

    def find(self, on_path, cache=None, env=None):
        cache = self.CACHE if cache is None else cache

        def listdir(d):
            if d.replace(os.sep, "/") not in cache:
                raise FileNotFoundError(d)
            return cache[d.replace(os.sep, "/")]

        return lib.node_bin_dir(
            {"RUNNER_TOOL_CACHE": "/cache"} if env is None else env,
            which=lambda _: "/usr/bin/node" if on_path else None,
            version_of=lambda _: on_path,
            listdir=listdir,
            isfile=lambda f: f.replace(os.sep, "/").endswith("/x64/bin/node"),
            ranges=self.RANGES,
        )

    def test_versions(self):
        self.assertEqual(lib.parse_node_version("v22.14.0\n"), (22, 14, 0))
        self.assertEqual(lib.parse_node_version("20.19.5"), (20, 19, 5))
        for bad in ("", "v22", "22.x", "node 22.1.0"):
            self.assertIsNone(lib.parse_node_version(bad))
        self.assertIsNone(lib.node_version(str(ROOT / "no-such-node")))

    def test_ranges_as_npm_reads_them(self):
        cases = {
            "^20.19.0 || >=22.12.0": {(20, 19, 0): True, (20, 18, 9): False, (21, 5, 0): False, (22, 11, 9): False, (22, 12, 0): True, (25, 0, 0): True},
            "^22.12.0 || ^24.0.0 || >=26.0.0": {(22, 12, 0): True, (23, 9, 0): False, (24, 0, 0): True, (25, 1, 0): False, (26, 0, 0): True, (20, 19, 0): False},
            "^22.22.2 || ^24.15.0 || >=26.0.0": {(22, 22, 1): False, (22, 22, 2): True, (24, 14, 9): False, (24, 15, 0): True},
            ">= 14": {(13, 9, 9): False, (14, 0, 0): True},
            ">=v12.22.7": {(12, 22, 6): False, (12, 22, 7): True},
            "18 || 20 || >=22": {(18, 3, 0): True, (19, 0, 0): False, (20, 0, 1): True, (21, 0, 0): False, (22, 0, 0): True},
            "^10 || ^12 || ^13.7 || ^14 || >=15.0.1": {(11, 0, 0): False, (13, 6, 9): False, (13, 7, 0): True, (15, 0, 0): False, (15, 0, 1): True},
            ">=18.12 <20": {(18, 11, 0): False, (18, 12, 0): True, (20, 0, 0): False},
            "~18.17.0": {(18, 17, 5): True, (18, 18, 0): False},
            "^0.4.2": {(0, 4, 9): True, (0, 5, 0): False},
            "*": {(1, 0, 0): True},
        }
        for expression, expected in cases.items():
            for version, want in expected.items():
                self.assertEqual(lib.satisfies(version, expression), want, (expression, version))
        self.assertTrue(lib.satisfies((14, 0, 1), ">14.0.0"))
        self.assertFalse(lib.satisfies((14, 0, 1), "<=14.0.0"))
        for unreadable in ("lts/*", ">=18 and <20", "latest", ">14", "<=14", ">14.2", "18.x", "14 - 16"):
            with self.assertRaisesRegex(CIError, "cannot read the Node.js range"):
                lib.satisfies((22, 0, 0), unreadable)

    def test_the_lock_files_are_read_and_understood(self):
        ranges = lib.node_ranges()
        self.assertGreater(len(ranges), 20)
        # Every range in the real lock files can be read.
        for expression in ranges:
            self.assertIn(lib.satisfies((24, 15, 0), expression), (True, False), expression)
        # The console's test tools do not run on Node.js 20, whatever its build tool accepts.
        self.assertFalse(lib.node_accepted((20, 19, 5), ranges))
        self.assertFalse(lib.node_accepted(None, ranges))
        accepted = [v for v in [(22, 22, 3), (24, 15, 0), (24, 21, 0), (26, 0, 0)] if lib.node_accepted(v, ranges)]
        self.assertTrue(accepted, "the lock files leave no Node.js at all")

    def test_the_one_on_path_when_every_tool_accepts_it(self):
        for version in ((22, 22, 2), (22, 23, 0), (24, 15, 0), (26, 1, 0)):
            self.assertIsNone(self.find(version))

    def test_the_newest_accepted_of_the_cache_otherwise(self):
        # 24.14.1 and 23.11.0 are newer, and are not accepted by every tool.
        want = os.path.join("/cache", "node", "22.22.3", "x64", "bin")
        for on_path in ((18, 20, 8), (20, 19, 5), (22, 14, 0), (23, 11, 0), (24, 14, 1), None):
            self.assertEqual(self.find(on_path), want, on_path)

    def test_none_accepted(self):
        old = {"/cache/node": ["20.19.5", "22.14.0"], "/cache/node/20.19.5": ["x64"], "/cache/node/22.14.0": ["x64"]}
        for cache, env in ((old, None), ({}, None), (self.CACHE, {})):
            with self.assertRaisesRegex(CIError, "no Node.js that every tool of the lock files accepts"):
                self.find((20, 19, 5), cache=cache, env=env)
        with self.assertRaisesRegex(CIError, r"on PATH: \(20, 19, 5\); in the tool cache: 20.19.5, 22.14.0"):
            self.find((20, 19, 5), cache=old)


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


def gz(data):
    return gzip.compress(data)


def zipped(members):
    import zipfile

    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w") as z:
        for name, data in members:
            z.writestr(name, data)
    return buf.getvalue()


def digest(data):
    import hashlib

    return hashlib.sha256(data).hexdigest()


class KernelPins(unittest.TestCase):
    """The hashes are read from the Go sources that pin them."""

    def test_the_pins_are_read_and_match_the_plan(self):
        import release

        self.assertEqual(release.kernel_version(), "v1.19.34")
        targets = {f"{goos}/{goarch}" for goos, goarch, _, _ in lib.TARGETS.values()}
        self.assertEqual(set(release.archive_digests()), targets)
        hashes = release.executable_hashes()
        self.assertEqual(set(hashes), targets)
        plan = (ROOT / "docs" / "plan" / "M3d-plan.md").read_text(encoding="utf-8")
        table = dict(re.findall(r"^\| (\w+/\w+) \| `mihomo[^|]*\| `([0-9a-f]{64})` \|$", plan, re.M))
        self.assertEqual(hashes, table)

    def test_a_map_with_an_unreadable_entry_is_refused(self):
        import release

        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "x.go"
            path.write_text('package x\n\nvar digests = map[string]string{\n\t"linux/amd64": "' + "a" * 64 + '",\n\t"linux/arm64": "short",\n}\n')
            with self.assertRaisesRegex(CIError, "not a target and a SHA-256"):
                release.archive_digests(path)
            path.write_text("package x\n")
            with self.assertRaisesRegex(CIError, "no map digests"):
                release.archive_digests(path)


class Kernel(TempDir):
    """Download, the two levels of hashes and the place of the kernel, with
    archives built here (the real download is in the build-only check)."""

    EXE = b"\x7fELF fake kernel"
    WIN = b"MZ fake kernel"

    def archives(self, version="v9.9.9"):
        """An archive per target in a cache, and the pins for them."""
        cache = self.tmp / "cache"
        cache.mkdir(exist_ok=True)
        digests, hashes = {}, {}
        for goos, goarch, _, _ in lib.TARGETS.values():
            import release

            exe = self.WIN if goos == "windows" else self.EXE
            data = zipped([(f"mihomo-{goos}-{goarch}.exe", exe)]) if goos == "windows" else gz(exe)
            (cache / release.archive_name(goos, goarch, version)).write_bytes(data)
            digests[f"{goos}/{goarch}"] = digest(data)
            hashes[f"{goos}/{goarch}"] = digest(exe)
        return cache, digests, hashes

    def test_placed_where_mygo_packages_it_for_each_target(self):
        import release

        cache, digests, hashes = self.archives()
        app = self.tmp / "app"
        for goos, goarch, _, _ in lib.TARGETS.values():
            with self.subTest(f"{goos}/{goarch}"):
                path = release.place_kernel(goos, goarch, app_dir=app, hashes=hashes, version="v9.9.9", digests=digests, cache=cache)
                name = "mihomo.exe" if goos == "windows" else "mihomo"
                self.assertEqual(path, app / "resources" / f"{goos}-{goarch}" / "bin" / name)
                self.assertEqual(path.read_bytes(), self.WIN if goos == "windows" else self.EXE)
                if os.name != "nt":
                    self.assertTrue(os.access(path, os.X_OK))
                self.assertEqual(release.kernel_in_resources(Path("R"), goos), Path("R") / "bin" / name)

    def test_what_an_earlier_run_left_is_replaced(self):
        import release

        cache, digests, hashes = self.archives()
        app = self.tmp / "app"
        stale = app / "resources" / "linux-amd64" / "bin" / "old-kernel"
        stale.parent.mkdir(parents=True)
        stale.write_bytes(b"old")
        release.place_kernel("linux", "amd64", app_dir=app, hashes=hashes, version="v9.9.9", digests=digests, cache=cache)
        self.assertEqual(sorted(p.name for p in stale.parent.iterdir()), ["mihomo"])

    def test_an_archive_with_another_hash_fails_and_is_not_kept(self):
        import release

        cache, digests, hashes = self.archives()
        name = release.archive_name("linux", "amd64", "v9.9.9")
        (cache / name).write_bytes(gz(b"tampered"))
        app = self.tmp / "app"
        with self.assertRaisesRegex(CIError, "pinned archive hash"):
            release.place_kernel("linux", "amd64", app_dir=app, hashes=hashes, version="v9.9.9", digests=digests, cache=cache)
        self.assertFalse((cache / name).exists())
        self.assertFalse((app / "resources").exists())

    def test_an_executable_with_another_hash_fails(self):
        import release

        cache, digests, hashes = self.archives()
        hashes["linux/amd64"] = "0" * 64
        app = self.tmp / "app"
        with self.assertRaisesRegex(CIError, "Mihomo executable for linux/amd64: SHA-256 .* want the pinned 0{64}"):
            release.place_kernel("linux", "amd64", app_dir=app, hashes=hashes, version="v9.9.9", digests=digests, cache=cache)
        self.assertFalse((app / "resources").exists())

    def test_a_windows_archive_must_hold_exactly_its_executable(self):
        import release

        for members in ([("mihomo.exe", self.WIN)], [("mihomo-windows-amd64.exe", self.WIN), ("extra.exe", self.WIN)]):
            with self.subTest(members=[m[0] for m in members]):
                path = self.write("w.zip", zipped(members))
                with self.assertRaisesRegex(CIError, "want \\['mihomo-windows-amd64.exe'\\]"):
                    release.unpack_executable(path, "windows", "amd64")

    def test_downloaded_when_the_cache_lacks_it(self):
        import release

        cache, digests, hashes = self.archives()
        name = release.archive_name("darwin", "arm64", "v9.9.9")
        data = (cache / name).read_bytes()
        (cache / name).unlink()
        urls = []

        def opener(url, timeout):
            urls.append(url)
            return io.BytesIO(data)

        path = release.fetch_archive("darwin", "arm64", version="v9.9.9", digests=digests, cache=cache, opener=opener)
        self.assertEqual(urls, ["https://github.com/MetaCubeX/mihomo/releases/download/v9.9.9/mihomo-darwin-arm64-v9.9.9.gz"])
        self.assertEqual(path.read_bytes(), data)
        # Cached now: no second download.
        release.fetch_archive("darwin", "arm64", version="v9.9.9", digests=digests, cache=cache, opener=None)
        self.assertEqual(len(urls), 1)
        self.assertEqual([p.name for p in cache.iterdir() if p.name.startswith(".download-")], [])

    def test_unknown_target(self):
        import release

        with self.assertRaisesRegex(CIError, "no pinned Mihomo archive"):
            release.fetch_archive("plan9", "amd64", version="v1", digests={}, cache=self.tmp)


class PackageContents(TempDir):
    """The kernel, the license texts and the release program inside a package."""

    def setUp(self):
        super().setUp()
        import release

        self.release = release
        self.kernel = b"kernel bytes"
        self.hashes = {"linux/amd64": digest(self.kernel)}
        self.licenses = {"GPL-3.0.txt": digest(b"gpl"), "THIRD_PARTY.txt": digest(b"third")}
        # The Linux packages ship the helper the program was built to find.
        self.helper = {"file": "ainm-helper", "sha256": digest(b"helper bytes"), "version": "9.8.7"}
        self.program = b"release program\x00" + "\x00".join(self.helper.values()).encode()

    def files(self, **change):
        files = {"bin/mihomo": self.kernel, "ainm-helper": b"helper bytes", "licenses/GPL-3.0.txt": b"gpl", "licenses/THIRD_PARTY.txt": b"third", "icon.png": b"png"}
        files.update(change)
        return {k: (lambda v=v: v) for k, v in files.items() if v is not None}

    def check(self, files, program=None):
        program = self.program if program is None else program
        return self.release.check_contents(files, "linux", "amd64", lambda: program, hashes=self.hashes, licenses=self.licenses, helper=self.helper)

    def test_a_good_package(self):
        self.assertEqual(self.check(self.files()), {
            "kernel": "bin/mihomo", "kernel_sha256": digest(self.kernel), "licenses": ["GPL-3.0.txt", "THIRD_PARTY.txt"],
            "helper": "ainm-helper", "helper_sha256": digest(b"helper bytes"),
        })

    def test_what_fails(self):
        cases = {
            "no kernel": (self.files(**{"bin/mihomo": None}), b"p", "no bin/mihomo"),
            "another kernel": (self.files(**{"bin/mihomo": b"other"}), b"p", "SHA-256"),
            "a license missing": (self.files(**{"licenses/GPL-3.0.txt": None}), b"p", "no licenses/GPL-3.0.txt"),
            "a license changed": (self.files(**{"licenses/THIRD_PARTY.txt": b"edited"}), b"p", "differs"),
            "no helper": (self.files(**{"ainm-helper": None}), None, "no ainm-helper next to the program"),
            "another helper": (self.files(**{"ainm-helper": b"replaced"}), None, "the program was built with " + self.helper["sha256"]),
            "a program built without the helper": (self.files(), b"release program", "does not contain the helper's file"),
            "a program built with another hash": (self.files(), self.program.replace(self.helper["sha256"].encode(), b"0" * 64), "does not contain the helper's sha256"),
        }
        for variable in self.release.OVERRIDE_VARIABLES:
            cases[variable] = (self.files(), b"...\x00" + variable.encode() + b"\x00...", variable)
        for name, (files, program, message) in cases.items():
            with self.subTest(name), self.assertRaisesRegex(CIError, message):
                self.check(files, program)

    def test_the_files_of_the_linux_packages(self):
        archive = self.write("a.tar.gz", tar_gz([("a", b"program"), ("bin/mihomo", self.kernel), ("licenses/GPL-3.0.txt", b"gpl")]))
        files = self.release.tar_gz_files(archive)
        self.assertEqual(sorted(files), ["a", "bin/mihomo", "licenses/GPL-3.0.txt"])
        self.assertEqual(files["bin/mihomo"](), self.kernel)
        inner = io.BytesIO(tar_gz([("./opt/a/a", b"program"), ("./opt/a/bin/mihomo", self.kernel), ("./usr/share/applications/a.desktop", b"x")]))
        self.assertEqual(sorted(self.release.tar_files(inner, "opt/a/")), ["a", "bin/mihomo"])

    def test_the_files_of_an_installation(self):
        (self.tmp / "bin").mkdir()
        self.write("bin/mihomo", self.kernel)
        self.write("licenses/GPL-3.0.txt", b"gpl")
        files = self.release.tree_files(self.tmp)
        self.assertEqual(sorted(files), ["bin/mihomo", "licenses/GPL-3.0.txt"])
        self.assertEqual(files["licenses/GPL-3.0.txt"](), b"gpl")

    def test_the_licenses_to_ship_are_the_apps(self):
        found = self.release.license_files()
        self.assertEqual(sorted(found), ["GPL-3.0.txt", "THIRD_PARTY.txt", "lucide-ISC.txt", "mihomo-v1.19.34.txt"])
        with tempfile.TemporaryDirectory() as tmp:
            (Path(tmp) / "THIRD_PARTY.txt").write_text("x")
            with self.assertRaisesRegex(CIError, "GPL-3.0.txt are required"):
                self.release.license_files(tmp)


def elf(machine):
    """Builds the header of a 64-bit little-endian ELF file."""
    return b"\x7fELF\x02\x01\x01" + b"\0" * 11 + struct.pack("<H", machine) + b"\0" * 44


def tree(directory):
    """Every path under a directory with its size, to see that nothing changed."""
    directory = Path(directory)
    return sorted((p.relative_to(directory).as_posix(), p.stat().st_size if p.is_file() else -1) for p in directory.rglob("*"))


class Helper(TempDir):
    """The helper of the Linux packages (docs/plan/M4b-plan.md 4.7): built
    with the kernel embedded in a temporary copy of apps/helper, shipped
    next to the program, which is told its file name, hash and version."""

    SHELL = "github.com/jumpsre/ainm/apps/desktop/internal/shell."

    def setUp(self):
        super().setUp()
        import release

        self.release = release
        self.helper = {"file": "ainm-helper", "sha256": digest(b"helper bytes"), "version": "9.8.7"}

    def test_only_the_linux_packages_ship_it(self):
        for target, (goos, goarch, _, _) in lib.TARGETS.items():
            self.assertEqual(self.release.ships_helper(goos), target.startswith("linux-"), target)
        # Next to the program: MyGo merges the target's directory into the program's.
        self.assertEqual(self.release.helper_path("linux", "arm64", Path("A")), Path("A") / "resources" / "linux-arm64" / "ainm-helper")
        self.assertEqual(self.release.helper_path("linux", "amd64").parent, self.release.kernel_dir("linux", "amd64").parent)

    def test_the_names_are_the_sources(self):
        embed = (self.release.HELPER_DIR / "kernel_embed_linux.go").read_text(encoding="utf-8")
        self.assertTrue(embed.startswith(f"//go:build {self.release.HELPER_KERNEL_TAG}\n"))
        self.assertIn(f"//go:embed {self.release.HELPER_KERNEL_FILE}\n", embed)
        self.assertEqual(self.release.HELPER_OWN_VERSION_VAR, "main.version")
        self.assertRegex((self.release.HELPER_DIR / "doc.go").read_text(encoding="utf-8"), r"(?m)^var version = ")
        shell = (self.release.APP_DIR / "internal" / "shell" / "helper.go").read_text(encoding="utf-8")
        self.assertIn("var helperFile, helperHash, helperVersion string", shell)
        self.assertEqual(self.release.HELPER_VARS, {"file": self.SHELL + "helperFile", "sha256": self.SHELL + "helperHash", "version": self.SHELL + "helperVersion"})
        self.assertEqual(self.release.HELPER_NAME, "ainm-helper")
        # The kernel is not a file of the working tree, and Git would not take the placed helper.
        self.assertFalse((self.release.HELPER_DIR / self.release.HELPER_KERNEL_FILE).exists())
        self.assertIn("/resources/*-*/", (self.release.APP_DIR / ".gitignore").read_text(encoding="utf-8").splitlines())

    def test_ldflags(self):
        want = f"-X {self.SHELL}helperFile=ainm-helper -X {self.SHELL}helperHash={self.helper['sha256']} -X {self.SHELL}helperVersion=9.8.7"
        self.assertEqual(self.release.ldflags_with_helper(None, self.helper), want)
        self.assertEqual(self.release.ldflags_with_helper(" -X a.b=c ", self.helper), "-X a.b=c " + want)
        bad = {
            "a path": {"file": "bin/ainm-helper"}, "no file": {"file": ""}, "a spaced file": {"file": "ainm helper"},
            "an uppercase hash": {"sha256": "AB" * 32}, "a short hash": {"sha256": "a" * 63}, "no hash": {"sha256": None},
            "no version": {"version": ""}, "a spaced version": {"version": "1 -X a.b=c"},
        }
        for name, change in bad.items():
            with self.subTest(name), self.assertRaises(CIError):
                self.release.ldflags_with_helper("", dict(self.helper, **change))

    def test_build_environment(self):
        with unittest.mock.patch.dict(os.environ, {"MYGO_LDFLAGS": "-X x.y=z"}):
            env = desktop.build_env("linux", helper=self.helper)
            self.assertEqual(env["MYGO_LDFLAGS"], self.release.ldflags_with_helper("-X x.y=z", self.helper))
            self.assertEqual(env["GOWORK"], "off")
            # Without a helper, as on the other platforms, nothing about one is written.
            self.assertEqual(desktop.build_env("linux")["MYGO_LDFLAGS"], "-X x.y=z")
            self.assertEqual(desktop.build_env("darwin", "b" * 64)["MYGO_LDFLAGS"].count("helper"), 0)

    def program(self, **change):
        return lambda: b"program\x00" + "\x00".join(dict(self.helper, **change).values()).encode()

    def test_in_a_linux_package_it_is_the_one_written_into_the_program(self):
        files = {"ainm-helper": lambda: b"helper bytes", "app": lambda: b"program"}
        self.assertEqual(self.release.check_helper(files, "linux", self.program(), self.helper), self.helper["sha256"])
        cases = {
            "not in the package": ({"app": files["app"]}, self.program(), self.helper, "no ainm-helper next to the program"),
            "in a subdirectory": ({"bin/ainm-helper": files["ainm-helper"]}, self.program(), self.helper, "no ainm-helper next to the program"),
            "another file": ({"ainm-helper": lambda: b"replaced"}, self.program(), self.helper, "the program was built with"),
            "another hash in the program": (files, self.program(sha256="0" * 64), self.helper, "helper's sha256"),
            "another version in the program": (files, self.program(version="1.2.3"), self.helper, "helper's version"),
            "another name in the program": (files, self.program(file="helper"), self.helper, "helper's file"),
            "built without a helper": (files, self.program(), None, "no helper was built"),
        }
        for name, (given, program, helper, message) in cases.items():
            with self.subTest(name), self.assertRaisesRegex(CIError, message):
                self.release.check_helper(given, "linux", program, helper)

    def test_the_other_platforms_packages_carry_none(self):
        for goos in ("darwin", "windows"):
            with self.subTest(goos):
                self.assertIsNone(self.release.check_helper({"app": lambda: b"program"}, goos, self.program(), None))
                with self.assertRaisesRegex(CIError, "only the Linux packages ship"):
                    self.release.check_helper({"ainm-helper": lambda: b"helper bytes"}, goos, self.program(), None)
                with self.assertRaisesRegex(CIError, "ship none"):
                    self.release.check_helper({}, goos, self.program(), self.helper)
                with self.assertRaisesRegex(CIError, "no helper is built"):
                    self.release.build_helper(goos, "amd64", self.write("kernel", b"k"), "9.8.7", self.tmp / "out")
        # The whole check of an installation says the same.
        kernel = b"kernel"
        files = {"bin/mihomo": lambda: kernel, "ainm-helper": lambda: b"helper bytes"}
        with self.assertRaisesRegex(CIError, "only the Linux packages ship"):
            self.release.check_contents(files, "darwin", "arm64", self.program(), hashes={"darwin/arm64": digest(kernel)}, licenses={})

    def go(self, calls, embed=True, imports="fmt\nexample.com/y\n"):
        """Stands in for the go command: records each call and, for the
        build, writes an output that embeds what the copy holds as the kernel."""
        def run(argv, cwd, env, capture_output, text):
            calls.append((argv, Path(cwd), env))
            self.assertTrue(capture_output and text)
            out = ""
            if argv[:4] == ["go", "mod", "edit", "-json"]:
                out = json.dumps({"Module": {"Path": "example.com/helper"}, "Replace": [{"Old": {"Path": "example.com/y"}, "New": {"Path": "../y"}}]})
            elif argv[1] == "list":
                out = imports
            elif argv[1] == "build":
                image = (Path(cwd) / "mihomo").read_bytes()
                Path(argv[argv.index("-o") + 1]).write_bytes(elf(62) + (image if embed else b"") + b"the rest")
            return subprocess.CompletedProcess(argv, 0, out, "")
        return run

    def module(self):
        self.write("helper/go.mod", b"module example.com/helper\n")
        self.write("helper/main.go", b"package main\n")
        self.write("helper/testdata/x.py", b"x")
        (self.tmp / "out").mkdir(exist_ok=True)
        return self.tmp / "helper", self.write("kernel", b"the kernel image"), self.tmp / "out" / "ainm-helper"

    def test_built_with_the_kernel_tag_in_a_temporary_copy(self):
        source, kernel, out = self.module()
        before = tree(source)
        calls = []
        with contextlib.redirect_stdout(io.StringIO()):
            got = self.release.build_helper("linux", "arm64", kernel, "9.8.7", out, helper_dir=source, run=self.go(calls))
        self.assertEqual(got, digest(out.read_bytes()))
        self.assertIn(b"the kernel image", out.read_bytes())
        if os.name == "posix":
            self.assertTrue(os.access(out, os.X_OK))
        # Everything ran in one directory that is not the module, is outside
        # the repository and is gone; the module has no new file.
        copies = {cwd for _, cwd, _ in calls}
        self.assertEqual(len(copies), 1)
        copy = copies.pop()
        self.assertNotEqual(copy.resolve(), source.resolve())
        self.assertNotIn(ROOT, [copy, *copy.parents])
        self.assertNotIn(source, [copy, *copy.parents])
        self.assertFalse(copy.exists())
        self.assertFalse(copy.parent.exists())
        self.assertEqual(tree(source), before)
        # From the helper's module alone, for the target.
        for _, _, env in calls:
            self.assertEqual((env["GOWORK"], env["GOOS"], env["GOARCH"]), ("off", "linux", "arm64"))
        # The copy's relative replacements name the directories the module's do.
        edits = [argv for argv, _, _ in calls if argv[:3] == ["go", "mod", "edit"] and argv[3] != "-json"]
        self.assertEqual(edits, [["go", "mod", "edit", f"-replace=example.com/y={(source / '../y').resolve()}"]])
        builds = [argv for argv, _, _ in calls if argv[1] == "build"]
        self.assertEqual(len(builds), 1)
        build = builds[0]
        self.assertEqual(build[build.index("-tags") + 1], "ainm_kernel")
        self.assertIn("-X main.version=9.8.7", build[build.index("-ldflags") + 1])
        self.assertEqual(build[build.index("-o") + 1], str(out))
        self.assertEqual(build[-1], ".")
        # The dependency query sees the same build: with the tag, before building.
        lists = [argv for argv, _, _ in calls if argv[1] == "list"]
        self.assertEqual(lists[0][lists[0].index("-tags") + 1], "ainm_kernel")
        self.assertLess([argv[1] for argv, _, _ in calls].index("list"), [argv[1] for argv, _, _ in calls].index("build"))

    def test_what_fails_the_build(self):
        source, kernel, out = self.module()
        cases = {
            "the kernel is not embedded": ({"run": self.go([], embed=False)}, {}, "does not embed the kernel"),
            "a test package is linked": ({"run": self.go([], imports="fmt\ntesting\n")}, {}, "the helper links"),
            "a bad version": ({"run": self.go([])}, {"version": "1 -X a.b=c"}, "not a version"),
            "a relative output": ({"run": self.go([])}, {"out": Path("ainm-helper")}, "absolute"),
            "an empty kernel": ({"run": self.go([])}, {"kernel": self.write("empty", b"")}, "empty kernel"),
        }
        for name, (options, change, message) in cases.items():
            given = dict({"kernel": kernel, "version": "9.8.7", "out": out}, **change)
            with self.subTest(name), self.assertRaisesRegex(CIError, message), contextlib.redirect_stdout(io.StringIO()):
                self.release.build_helper("linux", "amd64", given["kernel"], given["version"], given["out"], helper_dir=source, **options)
        # A kernel left in the working tree is refused: it would be committed, or a stale one embedded.
        self.write("helper/mihomo", b"stale")
        calls = []
        with self.assertRaisesRegex(CIError, "not in the working tree"):
            self.release.build_helper("linux", "amd64", kernel, "9.8.7", out, helper_dir=source, run=self.go(calls))
        self.assertEqual(calls, [])

    @unittest.skipUnless(os.name == "posix", "the helper is built on the Linux runners")
    def test_relative_replacements_are_rewritten_by_the_go_command(self):
        origin = self.tmp / "repo" / "apps" / "helper"
        copy = self.tmp / "copy"
        copy.mkdir()
        (copy / "go.mod").write_text(
            "module example.com/helper\n\ngo 1.21\n\nrequire (\n\texample.com/a v0.0.0\n\texample.com/b v1.0.0\n)\n\n"
            "replace example.com/a => ../../packages/a\n\nreplace example.com/b => example.com/c v1.2.3\n", encoding="utf-8")
        self.release.absolute_replaces(copy, origin)
        text = (copy / "go.mod").read_text(encoding="utf-8")
        self.assertIn(f"replace example.com/a => {(self.tmp / 'repo' / 'packages' / 'a').resolve()}\n", text)
        self.assertIn("replace example.com/b => example.com/c v1.2.3\n", text)
        self.assertNotIn("../", text)

    def test_placed_next_to_the_kernels_directory(self):
        app = self.tmp / "app"
        kernel = self.write("app/resources/linux-amd64/bin/mihomo", b"kernel")
        built = []

        def build(goos, goarch, kernel, version, out, machine=62):
            built.append((goos, goarch, kernel, version))
            out.write_bytes(elf(machine))
            return "a" * 64

        with contextlib.redirect_stdout(io.StringIO()) as printed:
            got = self.release.place_helper("linux", "amd64", kernel, "9.8.7", app_dir=app, build=build)
        self.assertEqual(got, {"file": "ainm-helper", "sha256": "a" * 64, "version": "9.8.7"})
        self.assertEqual(built, [("linux", "amd64", kernel, "9.8.7")])
        self.assertTrue((app / "resources" / "linux-amd64" / "ainm-helper").is_file())
        self.assertIn("a" * 64, printed.getvalue())
        # A helper for another architecture is not packaged.
        with self.assertRaisesRegex(CIError, "want elf/amd64"), contextlib.redirect_stdout(io.StringIO()):
            self.release.place_helper("linux", "amd64", kernel, "9.8.7", app_dir=app, build=lambda *a: build(*a, machine=183))
        # The kernel's placing empties the target's directory, so it comes first.
        with self.assertRaisesRegex(CIError, "the kernel is placed first"):
            self.release.place_helper("linux", "arm64", kernel, "9.8.7", app_dir=app, build=build)

    def test_the_real_helper_embeds_the_kernel_and_leaves_the_tree_alone(self):
        goarch = desktop.native_target().split("-")[1]
        kernel = self.write("kernel", b"\x7fELF stands in for the kernel " + os.urandom(32).hex().encode())
        (self.tmp / "out").mkdir()
        out = self.tmp / "out" / "ainm-helper"
        before = tree(self.release.HELPER_DIR)
        with contextlib.redirect_stdout(io.StringIO()):
            got = self.release.build_helper("linux", goarch, kernel, "9.8.7-test", out)
        self.assertEqual(got, lib.sha256(out))
        self.assertEqual(lib.executable_arch(out), ("elf", goarch))
        data = out.read_bytes()
        self.assertIn(kernel.read_bytes(), data)
        self.assertIn(b"9.8.7-test", data)
        self.assertEqual(tree(self.release.HELPER_DIR), before)
        # What the program is told is what the file is.
        self.assertEqual(self.release.ldflags_with_helper(None, {"file": "ainm-helper", "sha256": got, "version": "9.8.7-test"}).count(got), 1)


class ReleaseBuild(unittest.TestCase):
    """The release program's dependency rules, on given input and on the real build."""

    def setUp(self):
        import release

        self.release = release

    def test_forbidden_packages(self):
        given = ["fmt", "testing", "testing/fstest", "github.com/jumpsre/ainm/tests/e2e/client", "github.com/jumpsre/ainm/packages/clientcore",
                 "github.com/egoist/mygo/plugins/automation", "github.com/egoist/mygo/plugins/automationx", "github.com/egoist/mygo"]
        self.assertEqual(self.release.forbidden_packages(given), ["github.com/egoist/mygo/plugins/automation", "github.com/jumpsre/ainm/tests/e2e/client", "testing"])

    def test_test_build_files(self):
        files = {
            "on.go": "//go:build desktop || e2e\n\npackage shell\n",
            "auto.go": "// comment\n//go:build e2e\n\npackage main\n",
            "off.go": "//go:build !desktop && !e2e\n\npackage shell\n",
            "plain.go": "package shell\n",
            "other.go": "//go:build linux && desktopx\n\npackage shell\n",
            "late.go": "package shell\n\n//go:build desktop\n",
        }
        self.assertEqual(self.release.test_build_files(files), ["auto.go", "on.go"])

    def test_licenses_per_module_and_version(self):
        entries = self.release.third_party_entries("intro\n\n==== a.com/x v1.0.0 ====\ntext\n==== b.com/y v2.0.0 ====\n")
        self.assertEqual(entries, {"a.com/x": "v1.0.0", "b.com/y": "v2.0.0"})
        modules = {("a.com/x", "v1.0.0"), ("b.com/y", "v2.1.0"), ("c.com/z", "v0.1.0"), ("github.com/jumpsre/ainm/packages/clientcore", "v0.0.0")}
        self.assertEqual(self.release.missing_licenses(modules, entries), ["b.com/y v2.1.0", "c.com/z v0.1.0"])

    def test_the_real_release_build_of_every_target(self):
        for goos, goarch, _, _ in lib.TARGETS.values():
            with self.subTest(f"{goos}/{goarch}"):
                imports, files = self.release.check_release_files(goos, goarch)
                self.assertIn("github.com/jumpsre/ainm/packages/clientcore", imports)
                self.assertIn("main.go", files)

    def test_the_real_license_list_of_this_machines_target(self):
        # Each CI runner checks its own target the same way (desktop.py);
        # the license list's own test covers the other targets.
        modules = self.release.check_release_licenses(*desktop.native_target().replace("macos", "darwin").split("-"))
        self.assertIn("github.com/egoist/mygo", {m for m, _ in modules})
        self.assertFalse([m for m, _ in modules if m.startswith("github.com/jumpsre/")])

    def test_a_test_build_would_be_refused(self):
        # With the e2e tag the automation plugin and the override file are in:
        # the same queries see both.
        imports = self.release.go_list(["-tags", "e2e", "-deps", "-f", "{{.ImportPath}}", "."], "linux", "amd64").split()
        self.assertIn(self.release.AUTOMATION, self.release.forbidden_packages(imports))
        files = self.release.go_list(["-tags", "e2e", "-f", "{{.Dir}} {{join .GoFiles \" \"}}", "./internal/shell"], "linux", "amd64")
        self.assertIn("overrides_on.go", files)
        self.assertNotIn("overrides_off.go", files)


class Screenshots(TempDir):
    def test_written_into_the_output(self):
        import devkit_build

        def run(argv, cwd, env):
            self.assertEqual(argv, devkit_build.SCREENSHOT_TEST)
            self.assertEqual(cwd, ROOT)
            d = Path(env["AINM_SCREENSHOT_DIR"])
            self.assertEqual(d, (self.tmp / "screenshots").resolve())
            for name in ("console-dark-zh.png", "login-light-en.png"):
                (d / name).write_bytes(b"\x89PNG")
            return subprocess.CompletedProcess(argv, 0)

        self.assertEqual(devkit_build.screenshots(self.tmp, run=run), 2)
        self.assertEqual(devkit_build.SCREENSHOT_TEST[:5], ["go", "-C", "apps/desktop", "test", "./internal/ui"])
        self.assertIn("^TestScreenshots$", devkit_build.SCREENSHOT_TEST)
        self.assertEqual(devkit_build.SCREENSHOT_TARGET, "linux-amd64")

    def test_what_fails(self):
        import devkit_build

        def failing(argv, cwd, env):
            return subprocess.CompletedProcess(argv, 1)

        def nothing(argv, cwd, env):
            return subprocess.CompletedProcess(argv, 0)

        def not_png(argv, cwd, env):
            (Path(env["AINM_SCREENSHOT_DIR"]) / "x.txt").write_text("x")
            return subprocess.CompletedProcess(argv, 0)

        for name, run in {"failing": failing, "nothing": nothing, "not png": not_png}.items():
            with self.subTest(name), tempfile.TemporaryDirectory() as out, self.assertRaises(CIError):
                devkit_build.screenshots(out, run=run)

    def test_the_screenshot_test_exists(self):
        source = (ROOT / "apps" / "desktop" / "internal" / "ui" / "screens_test.go").read_text(encoding="utf-8")
        self.assertIn("func TestScreenshots(t *testing.T)", source)
        self.assertIn('os.Getenv("AINM_SCREENSHOT_DIR")', source)

    def test_only_linux_amd64_hands_screenshots_over(self):
        import devkit_build

        saved = devkit_build.desktop.main, devkit_build.desktop.native_target, devkit_build.ensure_go, devkit_build.screenshots
        try:
            devkit_build.ensure_go = lambda: None
            calls = []
            devkit_build.screenshots = lambda out: calls.append(out) or 1
            for target in lib.TARGETS:
                with self.subTest(target), tempfile.TemporaryDirectory() as out, tempfile.TemporaryDirectory() as artifact:
                    devkit_build.desktop.native_target = lambda t=target: t
                    old = devkit_build.desktop.ARTIFACT_DIR
                    devkit_build.desktop.ARTIFACT_DIR = Path(artifact)
                    devkit_build.desktop.main = lambda argv: (Path(artifact) / "manifest.json").write_text("{}")
                    try:
                        with contextlib.redirect_stdout(io.StringIO()):
                            devkit_build.main(["devkit_build.py", out])
                    finally:
                        devkit_build.desktop.ARTIFACT_DIR = old
                    self.assertTrue((Path(out) / "manifest.json").is_file())
            self.assertEqual(len(calls), 1)
        finally:
            devkit_build.desktop.main, devkit_build.desktop.native_target, devkit_build.ensure_go, devkit_build.screenshots = saved


class MacOSKernel(TempDir):
    """On macOS the kernel is signed before the build and the signed file's
    hash is written into the program (docs/plan/M3d1-plan.md 2.1)."""

    def setUp(self):
        super().setUp()
        import release

        self.release = release

    def fake_codesign(self, fail=None, calls=None):
        def run(argv, capture_output, text):
            if calls is not None:
                calls.append(argv)
            if argv[1] == "--force":
                Path(argv[-1]).write_bytes(Path(argv[-1]).read_bytes() + b"signature")
            code = 1 if fail and argv[1] == fail else 0
            return subprocess.CompletedProcess(argv, code, "", "refused" if code else "")
        return run

    def test_sign_kernel(self):
        kernel = self.write("mihomo", b"official kernel")
        calls = []
        with contextlib.redirect_stdout(io.StringIO()):
            got = self.release.sign_kernel(kernel, run=self.fake_codesign(calls=calls))
        self.assertEqual(calls, [["codesign", "--force", "--sign", "-", str(kernel)], ["codesign", "--verify", "--strict", str(kernel)]])
        self.assertEqual(got, digest(b"official kernelsignature"))
        for step in ("--force", "--verify"):
            with self.subTest(failing=step), self.assertRaisesRegex(CIError, "codesign " + step), contextlib.redirect_stdout(io.StringIO()):
                self.release.sign_kernel(self.write("k", b"x"), run=self.fake_codesign(fail=step))

    def test_ldflags(self):
        h = "a" * 64
        var = "github.com/jumpsre/ainm/apps/desktop/internal/shell.signedKernelHash"
        self.assertEqual(self.release.SIGNED_HASH_VAR, var)
        self.assertEqual(self.release.ldflags_with_signed_hash(None, h), f"-X {var}={h}")
        self.assertEqual(self.release.ldflags_with_signed_hash(" -X a.b=c ", h), f"-X a.b=c -X {var}={h}")
        for bad in ("", "A" * 64, "a" * 63, None):
            with self.subTest(bad=bad), self.assertRaises(CIError):
                self.release.ldflags_with_signed_hash("", bad)

    def test_build_environment(self):
        h = "b" * 64
        with unittest.mock.patch.dict(os.environ, {"MYGO_LDFLAGS": "-X x.y=z"}):
            env = desktop.build_env("darwin", h)
            self.assertEqual(env["MYGO_LDFLAGS"], f"-X x.y=z -X {self.release.SIGNED_HASH_VAR}={h}")
            self.assertEqual(desktop.build_env("linux")["MYGO_LDFLAGS"], "-X x.y=z")
        with unittest.mock.patch.dict(os.environ):
            os.environ.pop("MYGO_LDFLAGS", None)
            self.assertNotIn("MYGO_LDFLAGS", desktop.build_env("linux"))
            self.assertEqual(desktop.build_env("linux")["GOWORK"], "off")

    def test_build_signs_only_on_macos_and_builds_with_the_signed_hash(self):
        official = self.release.executable_hashes()
        for target, (goos, goarch, _, _) in lib.TARGETS.items():
            if goos == "windows":
                continue  # NSIS is looked up for Windows; the rule is the same as Linux
            with self.subTest(target):
                kernel = self.write(f"{target}/mihomo", b"kernel of " + target.encode())
                signs, envs, helpers = [], [], []
                helper = {"file": "ainm-helper", "sha256": "d" * 64, "version": desktop.app_config()["version"]}
                patches = [
                    unittest.mock.patch.object(desktop, "reset_dir", lambda p: None),
                    unittest.mock.patch.object(desktop.release, "check_release_build", lambda *a: None),
                    unittest.mock.patch.object(desktop.release, "place_kernel", lambda *a: kernel),
                    unittest.mock.patch.object(desktop, "run", lambda argv, cwd, env: envs.append(env)),
                    unittest.mock.patch.object(desktop, "find_packages", lambda out, t: ["pkg"]),
                ]
                with contextlib.ExitStack() as stack:
                    for patch in patches:
                        stack.enter_context(patch)
                    packages, k, shipped = desktop.build(target, sign=lambda path: signs.append(path) or "c" * 64, place_helper=lambda *a: helpers.append(a) or helper)
                self.assertEqual(packages, ["pkg"])
                self.assertEqual(k["official_sha256"], official[f"{goos}/{goarch}"])
                ldflags = envs[0].get("MYGO_LDFLAGS", "")
                # Only the Linux packages get a helper: built around the placed kernel, at the
                # app's version, and written into the program. The others are built without one.
                if goos == "linux":
                    self.assertEqual(helpers, [(goos, goarch, kernel, helper["version"])])
                    self.assertEqual(shipped, helper)
                    for key, variable in self.release.HELPER_VARS.items():
                        self.assertIn(f"-X {variable}={helper[key]}", ldflags)
                else:
                    self.assertEqual(helpers, [])
                    self.assertIsNone(shipped)
                    self.assertNotIn("helper", ldflags)
                if goos == "darwin":
                    self.assertEqual(signs, [kernel])
                    self.assertEqual(k["shipped_sha256"], "c" * 64)
                    self.assertTrue(k["signed_for_macos"])
                    self.assertIn(f"{self.release.SIGNED_HASH_VAR}={'c' * 64}", ldflags)
                else:
                    self.assertEqual(signs, [])
                    self.assertEqual(k["shipped_sha256"], official[f"{goos}/{goarch}"])
                    self.assertFalse(k["signed_for_macos"])
                    self.assertNotIn(self.release.SIGNED_HASH_VAR, ldflags)

    def test_the_installation_is_checked_against_the_shipped_kernel(self):
        signed = b"signed kernel"
        app = self.tmp / "AI Network Manager.app" / "Contents"
        (app / "MacOS").mkdir(parents=True)
        exe = app / "MacOS" / "AI Network Manager"
        exe.write_bytes(b"program")
        resources = app / "Resources"
        (resources / "bin").mkdir(parents=True)
        (resources / "bin" / "mihomo").write_bytes(signed)
        (resources / "licenses").mkdir()
        for name in self.release.license_files():
            (resources / "licenses" / name).write_bytes((self.release.LICENSES_DIR / name).read_bytes())
        got = desktop.check_installed(exe, "macos-arm64", digest(signed))
        self.assertEqual(got["kernel_sha256"], digest(signed))
        # The official hash no longer matches the signed file: refused.
        with self.assertRaisesRegex(CIError, "SHA-256"):
            desktop.check_installed(exe, "macos-arm64", self.release.executable_hashes()["darwin/arm64"])


if __name__ == "__main__":
    unittest.main()
