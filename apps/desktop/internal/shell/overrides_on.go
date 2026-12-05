//go:build desktop || e2e

package shell

import (
	"crypto/sha256"
	"fmt"
	"os"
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

// instanceName keeps each run's single-instance lock apart: the program's
// name with a hash of its data directory.
func (o testOverrides) instanceName(name string) string {
	if d := o.dataDir(); d != "" {
		return fmt.Sprintf("%s-%x", name, sha256.Sum256([]byte(d)))[:len(name)+13]
	}
	return name
}
