# CI scripts

| File | What it does |
|---|---|
| `lib.py` | Targets, package format checks (DMG, PE, DEB, TAR.GZ), executable architecture detection, hashing |
| `gochecks.py` | `go vet` and verbose `go test` for every Go module in the repository |
| `desktop.py` | For one target: build, package, check formats, install for real, run the installed program's startup self-check, check its architecture, write a manifest |
| `test_ci.py` | Tests of the above and of `.github/workflows/ci.yml` |

```sh
python3 -m unittest discover -s ci -p "test_*.py" -v   # the tests (need PyYAML)
python3 ci/desktop.py linux-amd64 --build-only          # build and check formats locally
```

`desktop.py` without `--build-only` installs packages and therefore runs
only on a GitHub-hosted runner, which is thrown away afterwards. It refuses
anywhere else.

## What has and has not been run

- The tests run on the development machine.
- `desktop.py linux-amd64 --build-only` was run on the development machine
  (Linux amd64) on 2026-12-01: MyGo built a `.deb` and a `.tar.gz`, and both
  passed the format checks.
- The installation and startup self-check steps, and everything about the
  other five targets, have **not been run** when this was written. They run
  only on GitHub's runners, after the branch is pushed. Their results are
  recorded in the M0 capability matrix once a run exists.

Packages are unsigned. Signing and notarization belong to a separate,
protected release environment.
