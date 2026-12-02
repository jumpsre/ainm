# CI scripts

| File | What it does |
|---|---|
| `lib.py` | Targets, package format checks (DMG, PE, DEB, TAR.GZ), executable architecture detection, hashing |
| `gochecks.py` | `go vet` and verbose `go test` for every Go module in the repository |
| `desktop.py` | For one target: build, package, check formats, install for real, run the installed program's startup self-check, check its architecture, write a manifest |
| `devkit_setup.py` | DevKit CI, setup: the system packages a runner needs |
| `devkit_checks.py` | DevKit CI, checks of one target (see below) |
| `devkit_build.py` | DevKit CI, build: runs `desktop.py` for the runner's own target |
| `test_ci.py` | Tests of the above and of `.github/workflows/ci.yml` |

```sh
python3 -m unittest discover -s ci -p "test_*.py" -v   # the tests (need PyYAML)
python3 ci/desktop.py linux-amd64 --build-only          # build and check formats locally
```

`desktop.py` without `--build-only` installs packages and therefore runs
only on a GitHub-hosted runner, which is thrown away afterwards. It refuses
anywhere else.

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
