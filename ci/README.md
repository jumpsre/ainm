# CI scripts

| File | What it does |
|---|---|
| `lib.py` | Targets, package format checks (DMG, PE, DEB, TAR.GZ), executable architecture detection, hashing |
| `gochecks.py` | `go vet` and verbose `go test` for every Go module in the repository; on a GitHub-hosted Linux runner also the helper's privileged tests, under sudo |
| `release.py` | What the packages carry besides the program and what must stay out: the pinned Mihomo kernel (downloaded, two levels of hashes), on Linux the helper built around it, the license texts, the release build's dependency rules |
| `desktop.py` | For one target: check the release build, put the kernel in place, build, package, check formats and contents, install for real, check the installation, run the installed program's startup self-check, check its architecture, write a manifest |
| `devkit_setup.py` | DevKit CI, setup: the system packages a runner needs |
| `devkit_checks.py` | DevKit CI, checks of one target (see below) |
| `devkit_build.py` | DevKit CI, build: runs `desktop.py` for the runner's own target; on Linux amd64 adds the interface screenshots |
| `test_ci.py` | Tests of the above and of `.github/workflows/ci.yml` |

```sh
python3 -m unittest discover -s ci -p "test_*.py" -v   # the tests (need PyYAML)
python3 ci/desktop.py linux-amd64 --build-only          # build and check packages locally
```

`desktop.py` without `--build-only` installs packages and therefore runs
only on a GitHub-hosted runner, which is thrown away afterwards. It refuses
anywhere else. It empties its own output directories (`ci/.output`,
`ci/.artifact`) before it starts, so it can run again in the same checkout.

## What goes into a package (docs/plan/M3d-plan.md 2.1 and 4.1)

**The Mihomo kernel.** Before building, `release.py` takes the official
release archive of the version `packages/mihomo/release.go` pins, from the
cache `packages/mihomo` also uses (`~/.cache/ainm-test/mihomo/<version>/`,
or `AINM_MIHOMO_CACHE`) or else from GitHub. It checks the archive against
the hash `release.go` pins, unpacks the executable, and checks that against
the hash the program itself pins (`kernelHashes` in
`apps/desktop/internal/shell/options.go`, the same table as the plan's
4.1). Either mismatch fails the target, and a damaged archive is deleted
from the cache. The executable goes to
`apps/desktop/resources/<goos>-<goarch>/bin/`, which is replaced on every
run; MyGo ships that directory only with its own target, merged into the
resource directory. The hashes are read from the Go sources, so the
program and its packaging cannot disagree.

**On macOS, the signed kernel.** Signing rewrites an executable, and MyGo
signs every unsigned one in an app bundle, so the official amd64 kernel
(unsigned upstream) would no longer match its hash. After the two checks
above, `desktop.py` therefore signs the placed kernel itself (`codesign
--force --sign -`, then `codesign --verify --strict`; either failing fails
the target), hashes the signed file and builds the program with
`MYGO_LDFLAGS="-X …/internal/shell.signedKernelHash=<hash>"` (added after
any MYGO_LDFLAGS already set). MyGo keeps a validly signed file as it is in
an ad hoc build, so the package ships exactly that file, and the package,
installation and self-check below are held to that hash. The manifest
records both, as `kernel.official_sha256` and `kernel.shipped_sha256`.
Linux and Windows are unchanged (docs/plan/M3d1-plan.md 2.1). A release
signed with a Developer ID is not covered yet: MyGo's production build
re-signs all code after compiling.

**On Linux, the helper** (docs/plan/M4b-plan.md 4.7). Only the `.deb` and
the `.tar.gz` carry `ainm-helper`; the other platforms' packages must not.
After the kernel is in place, `release.py` copies `apps/helper` to a
temporary directory, puts the kernel there as `mihomo`, the file the
helper embeds under the build tag `ainm_kernel`, makes the copy's relative
`replace` paths absolute and builds it there from the helper's module
alone (`GOWORK=off`, `-tags ainm_kernel`, `-X main.version=<the app's
version>`). The working tree gets no file: a `mihomo` already lying in
`apps/helper` is refused. The build fails if the helper links a test
package or does not contain the kernel's bytes (a helper built without
the tag compiles too, and answers `StartCore` with `not_available`). The
helper goes to `apps/desktop/resources/<goos>-<goarch>/ainm-helper`, which
Git ignores and MyGo merges into the program's directory: `/opt/<slug>/`
in the `.deb`, the root of the `.tar.gz`. The program is then built with
`MYGO_LDFLAGS="-X …/internal/shell.helperFile=ainm-helper -X
….helperHash=<SHA-256> -X ….helperVersion=<version>"`, and the manifest
records the three as `helper` (`null` on the other platforms).

**The license texts** of `apps/desktop/resources/licenses` (GPL-3.0 of
Mihomo and its version's source, Lucide, every Go module), which MyGo
ships in the resource directory.

**What is checked inside.** For the `.deb` and the `.tar.gz` the package
itself is read; for every package, on the runner, the installation too
(the resource directory is next to the program, or `Contents/Resources`
in a macOS bundle):
- `bin/mihomo` (`bin/mihomo.exe`) has the pinned hash (on macOS, the
  signed kernel's);
- on Linux, `ainm-helper` is next to the program with the hash the program
  was built with, and the program contains that file name, hash and
  version; on macOS and Windows there is no `ainm-helper`;
- every license file is there, identical to the repository's;
- the program contains none of the test builds' variables
  (`AINM_DATA_DIR`, `AINM_SECRET_SERVICE`, `AINM_KERNEL`,
  `AINM_EXPORT_PATH`).

A disk image or an installer can only be looked into by installing it,
so `--build-only` refuses those targets rather than skip the check.

**The release build's dependencies**, checked before building, for the
target, from the desktop module alone (`GOWORK=off`, as the program is
built: the workspace would bring the API's versions of shared modules):
- by package (`go list -deps`): no `testing`, nothing under this
  repository's `tests/`, no MyGo automation plugin;
- by file (`GoFiles` without build tags): no file that only the `desktop`
  or `e2e` test builds compile, and `overrides_off.go` is the one used;
- by module: every third-party module, at the version built, has its entry
  in `resources/licenses/THIRD_PARTY.txt`.

## Screenshots

On Linux amd64, `devkit_build.py` also runs the interface's screenshot
test (`go test ./internal/ui -run '^TestScreenshots$'`, MyGo's in-memory
tester, no window) with `AINM_SCREENSHOT_DIR` set to `screenshots/` in
DevKit's output directory, so every page in both themes and both
languages goes up with the CI artifacts, for comparing with the design
drafts. It fails if the test fails or writes no PNG pictures.

## What DevKit CI checks

`devkit_checks.py` runs on each of the six targets. On five of them it vets
and tests the Go modules that must work natively there: the desktop client
and the design tokens. The API's tests start PostgreSQL in Docker, so the
API is also tested on Linux arm64, and only vetted (compiled, with its
tests) on macOS and Windows, whose runners cannot run Linux containers. On **Linux amd64**
it runs everything, in this order, stopping at the first failure:

1. `go vet` and `go test` of every Go module, including the backend tests
   that start PostgreSQL, 3x-ui and the deployment stack in Docker;
2. the admin console: `npm ci`, type-check, lint, tests, production build;
3. the end-to-end acceptance, `tests/e2e/run.py` (see its README).

**The helper's privileged tests** (`apps/helper`, build tag `helper`) take
root, create network namespaces and install a systemd service. They are a
step of the two Linux targets only, and only on a GitHub-hosted runner:
`python ci/gochecks.py helper-privileged` compiles the test binary as the
runner's user (`go test -tags helper -c`), lists its `TestPrivileged…`
tests (none would be a failure, not a pass) and then runs the binary with
`sudo env GITHUB_ACTIONS=… RUNNER_ENVIRONMENT=… <binary> -test.run
^TestPrivileged`; `sudo go test` would lose Go's PATH and leave root's
files in GOCACHE. Unless `GITHUB_ACTIONS=true` and
`RUNNER_ENVIRONMENT=github-hosted` on Linux, that command refuses before
compiling anything, and `gochecks.py` does not list it: the development
machine only vets the module with the tag, which compiles those tests,
and runs the unprivileged ones. macOS and Windows compile the little of
the helper that exists there.

That needs Docker, network access, and a Node.js that every tool in the two
lock files accepts; the script picks one from the runner's tool cache when
the default one is not accepted, and fails with the versions it found when
there is none.

DevKit's runner allows a check command 30 minutes. The script keeps a
budget of 28 minutes of its own: a step that would overrun it is asked to
stop and the run fails with the time each step took. The end-to-end run
then removes its containers itself; the Go tests leave theirs to the
runner, which is thrown away. On the development machine the whole of it took 7 minutes on
2026-12-02 (Go 5.3, console 0.4, end-to-end 1.4); a runner is slower.

## What has and has not been run

- M4b-PK (2026-12-14): the helper's privileged tests have **not been run**
  anywhere when this was written; they run for the first time on the two
  Linux runners of the feature's CI run. Nor has any package with the
  helper been installed yet: that too is the CI run's.

- 2026-12-07, development machine (Linux amd64): `desktop.py linux-amd64
  --build-only` twice in a row in the same checkout; both times the
  release build checks passed and the `.deb` and the `.tar.gz` held
  `bin/mihomo` with SHA-256 `0a68807c…d7ae11` and the four license files.
  The kernels of linux/amd64, windows/arm64 and darwin/arm64 were also
  downloaded from GitHub into an empty cache and passed both hashes.
  Installation, the installed contents and screenshots in CI are shown by
  the first CI run of M3d.

- The tests run on the development machine.
- `desktop.py linux-amd64 --build-only` was run on the development machine
  (Linux amd64) on 2026-12-01: MyGo built a `.deb` and a `.tar.gz`, and both
  passed the format checks.
- The installation and startup self-check steps, and everything about the
  other five targets, have **not been run** when this was written. They run
  only on GitHub's runners, after the branch is pushed. Their results are
  recorded in the M0 capability matrix once a run exists.

- The console checks and the end-to-end acceptance were run on the
  development machine (Linux amd64) on 2026-12-02 and passed.
- GitHub run 46906516444 (2026-12-02, commit 9c69b06): the Linux amd64 job,
  with the console checks and the end-to-end acceptance, succeeded in under
  14 minutes, and Linux arm64 succeeded. The four macOS and Windows jobs
  failed at the API's tests, which need Docker there; this script then
  still listed the API among the modules tested everywhere. That is what
  the split into tested and only-vetted modules above corrects. The run
  with the correction is recorded in the M1 delivery.

Packages are unsigned. Signing and notarization belong to a separate,
protected release environment.
