# Desktop client: what is verified, and where

This file records the verification status of the M0 feasibility build, so
that a reader of the code and of a plain `go test` log (which prints only
`ok` for a passing package) can see what stands behind it.

## Verified by `go test ./...` on the development machine (Linux amd64)

| What | Test |
|---|---|
| Connect button walks the demonstration through its states; caption and status follow | `TestConnectButton`, `TestCancelConnecting`, `TestDemoMachine` |
| State changes are reported once, from the button and from the clock (the tray's path) | `TestStateChangeReported` |
| The demonstration is labelled as one, in both languages | `TestDemoIsLabelled` |
| Language switch and following the system locale | `TestLanguageSwitch`, `TestLanguageFollowsLocale`, `TestMessagesComplete` |
| Theme switch, and following the system appearance both ways | `TestThemeSwitch` |
| Rates come from counter samples; unsupported and error states show no numbers | `TestRateCard`, `TestThroughput`, `TestFormat` |
| The chart draws the measured history | `TestChartDraws` |
| `/proc/net/dev` parsing, and the machine's real counters | `TestParseProcNetDev`, `TestReadCountersReal` |
| Startup self-check logic: marker content, and every failure path writes nothing | `TestIsSmokeTest`, `TestFinishSmoke`, `TestFinishSmokeFailures` |
| **The real program opens its real window, draws the first frame, tries to create a tray icon and reports the outcome, writes the marker with the runner's token, saves no settings** | `TestSmokeRealWindow` |

`TestSmokeRealWindow` builds the program and runs it. It is skipped, with a
message, only when the program reports `cannot open display`. Whether it
ran is visible in a `go test -v` log as PASS or SKIP; the project's checks
run with `-v`. On the development machine it runs: a window can be opened
there (drawn on the CPU), and a run on 2026-12-01 printed

```
mygo: native UI draws without the GPU: OpenGL draws on the CPU (llvmpipe (LLVM 20.1.2, 256 bits))
smoke test: system tray created
--- PASS: TestSmokeRealWindow (1.45s)
```

Run `go test -count=1 -v -run TestSmokeRealWindow .` to see it.

## The readiness marker

The marker is the JSON object `{"token": "<DEVKIT_SMOKE_TOKEN>", "status": "ready"}`
written to the file named by `DEVKIT_SMOKE_READY`. This is the format the
DevKit 2.2.2 startup self-check contract specifies (its
`examples/mygo-smoke-contract.md` and README section 13).

## Deferred by decision, not verified here

The product manager decided (question Q5, recorded in
`docs/OPEN-QUESTIONS.md`) that what needs a platform this project has no
machine for is delivered as "implemented, not verified on a real platform"
and tracked. For this task that is:

- Behaviour on macOS and Windows: the window, the tray, following the
  system theme and locale. The six-target build, install and startup
  self-check run on GitHub's native runners (task M0-CI).
- Tray menu interaction, hide-to-tray on close, quit from the tray, the
  single-instance lock and window position memory: wired to MyGo's APIs
  and **not exercised at all**, neither by a test nor by hand. Only the
  creation of a tray icon is exercised, by the startup self-check.
- Interface counters off Linux: `netstat_other.go` reports "not supported"
  rather than showing numbers nobody has checked. Real counters for macOS
  and Windows are work for the client milestone (M3).

These items are registered in the M0 capability matrix (task M0-RP,
`docs/m0/`), which is where they are followed up.
