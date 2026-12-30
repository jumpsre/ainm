//go:build stack

package client

import (
	"os"
	"os/exec"
	"testing"
)

// Exercise the two 403 orderings without reusing provisioned accounts.
func TestSessionStability(t *testing.T) {
	binary, err := os.Executable()
	check(t, err)
	const cases = "^Test(ForbiddenWhileOpeningStream|FetchSessionEndsAtAck)$"
	cmd := exec.CommandContext(t.Context(), binary, "-test.v", "-test.failfast", "-test.count=10", "-test.run="+cases)
	t.Log(cmd.String())
	out, err := cmd.CombinedOutput()
	t.Logf("\n%s", out)
	check(t, err)
}
