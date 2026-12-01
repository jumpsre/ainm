package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

const smokeFlag = "--devkit-smoke-test"

// isSmokeTest reports whether the process was started for the DevKit
// startup self-check. Only that flag enables it.
func isSmokeTest(args []string) bool {
	for _, a := range args[1:] {
		if a == smokeFlag {
			return true
		}
	}
	return false
}

// smokeTarget reads where the readiness marker goes and the token it must
// carry. Both come from the runner, a fresh pair for every run.
func smokeTarget(getenv func(string) string) (token, path string, err error) {
	token, path = getenv("DEVKIT_SMOKE_TOKEN"), getenv("DEVKIT_SMOKE_READY")
	if token == "" || path == "" {
		return "", "", errors.New("smoke test: DEVKIT_SMOKE_TOKEN and DEVKIT_SMOKE_READY must be set")
	}
	return token, path, nil
}

// selfCheck is the business check of the feasibility build: the design
// tokens are present and the platform's counter reader behaves, which
// means it either returns counters or says the platform is unsupported.
func selfCheck(read func() (counters, error)) error {
	if lightPalette().Background == darkPalette().Background {
		return errors.New("self-check: light and dark palettes are identical")
	}
	if _, err := read(); err != nil && !errors.Is(err, errCountersUnsupported) {
		return fmt.Errorf("self-check: interface counters: %w", err)
	}
	return nil
}

// writeSmokeReady writes the readiness marker. Call it only after the main
// window has drawn its first frame and selfCheck has passed.
func writeSmokeReady(token, path string) error {
	b, err := json.Marshal(map[string]string{"token": token, "status": "ready"})
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

// finishSmoke runs after the first frame: self-check, the tray check, then
// the marker. It returns the process exit code. tray creates and removes a
// system tray icon; the outcome is reported and never fails the check,
// because the window and the business check are what the marker vouches for.
func finishSmoke(getenv func(string) string, read func() (counters, error), tray func() error) int {
	token, path, err := smokeTarget(getenv)
	if err == nil {
		err = selfCheck(read)
	}
	if err == nil {
		switch terr := tray(); {
		case terr == nil:
			fmt.Fprintln(os.Stderr, "smoke test: system tray created")
		case errors.Is(terr, errors.ErrUnsupported):
			fmt.Fprintln(os.Stderr, "smoke test: no system tray on this machine:", terr)
		default:
			// What a tray needs differs between desktops and is not this
			// program's to fix, so it is reported and does not fail the check.
			fmt.Fprintln(os.Stderr, "smoke test: system tray could not be created:", terr)
		}
	}
	if err == nil {
		err = writeSmokeReady(token, path)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
