//go:build stack

package clientcore

import (
	"os"
	"os/exec"
	"testing"
)

// The stack host receives compiled binaries only. Repeat the offline
// scenarios in one process so leaked listeners and stale workers carry
// across iterations. The tests consuming accounts must run just once.
func TestOfflineStability(t *testing.T) {
	binary, err := os.Executable()
	must(t, err)
	const cases = "^Test(ConnectCancellationAndHealthMonitor|LaunchAfterValidationPortsTaken|WindowsListenerPortsDuringStaging|OfflineUnreadableProbeAndExpiry|BlockedStreamAfterForbidden)$"
	cmd := exec.CommandContext(t.Context(), binary, "-test.v", "-test.failfast", "-test.count=3", "-test.run="+cases)
	t.Log(cmd.String())
	out, err := cmd.CombinedOutput()
	t.Logf("\n%s", out)
	must(t, err)
}
