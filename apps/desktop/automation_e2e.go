//go:build e2e

package main

// The end-to-end test drives the real program through MyGo's automation
// plugin (docs/plan/M3d-plan.md decision 4). Only builds with -tags e2e
// contain it; it listens only when MYGO_AUTOMATION names a socket.
import _ "github.com/egoist/mygo/plugins/automation"
