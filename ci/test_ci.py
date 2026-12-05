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

    def test_runner_setup_installs_what_the_gnome_tests_use(self):
        import devkit_setup

        for package in ("dbus", "dconf-cli", "dconf-gsettings-backend", "libglib2.0-bin", "gsettings-desktop-schemas"):
            self.assertIn(package, devkit_setup.SYSPROXY_PACKAGES)
        calls = []
        with unittest.mock.patch.object(devkit_setup.platform, "system", return_value="Linux"), unittest.mock.patch.object(devkit_setup, "run", calls.append), contextlib.redirect_stdout(io.StringIO()):
            devkit_setup.main()
        self.assertEqual(calls[-1], ["sudo", "apt-get", "install", "-y", *devkit_setup.LINUX_PACKAGES, *devkit_setup.SYSPROXY_PACKAGES])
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

        client = ["apps/desktop", "apps/desktop/port", "packages/clientcore", "packages/design-tokens", "packages/diagnostics", "packages/mihomo", "packages/sysproxy"]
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


if __name__ == "__main__":
    unittest.main()
