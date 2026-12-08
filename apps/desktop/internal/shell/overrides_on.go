//go:build desktop || e2e

package shell

import (
	"crypto/sha256"
	"fmt"
	"os"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// overrides are the variables of test builds (docs/plan/M3d-plan.md
// section 4.2). Release builds compile overrides_off.go instead, which has
// none of them.
var overrides testOverrides

type testOverrides struct{}

func (testOverrides) kernel() string        { return os.Getenv("AINM_KERNEL") }
func (testOverrides) dataDir() string       { return os.Getenv("AINM_DATA_DIR") }
func (testOverrides) secretService() string { return os.Getenv("AINM_SECRET_SERVICE") }
func (testOverrides) exportPath() string    { return os.Getenv("AINM_EXPORT_PATH") }

// server is the test builds' built-in server instead of the real one: a
// reserved name that answers nothing, and a placeholder key whose private
// half was discarded when it was made (VERIFICATION.md).
func (testOverrides) server(port.ServerDefaults) port.ServerDefaults { return placeholderServer }

var placeholderServer = port.ServerDefaults{
	BaseURL: "https://ainm.invalid",
	Keys: []port.ServerKey{{
		KID:         "placeholder-2026-12",
		PublicKey:   "uhM12U_KYapwhI0f7Uxuaa-eEdvbx-J80eUMUMa0Q0k",
		Fingerprint: "5e816aad76dd5fd2e9c85f0f3f873494159f1c91969813a440d373c316567034",
	}},
}

// instanceName keeps each run's single-instance lock apart: the program's
// name with a hash of its data directory.
func (o testOverrides) instanceName(name string) string {
	if d := o.dataDir(); d != "" {
		return fmt.Sprintf("%s-%x", name, sha256.Sum256([]byte(d)))[:len(name)+13]
	}
	return name
}
