//go:build !desktop && !e2e

package shell

import "github.com/jumpsre/ainm/apps/desktop/port"

// overrides are none in a release build (overrides_on.go has the test
// builds' variables).
var overrides releaseOverrides

type releaseOverrides struct{}

func (releaseOverrides) kernel() string               { return "" }
func (releaseOverrides) dataDir() string              { return "" }
func (releaseOverrides) secretService() string        { return "" }
func (releaseOverrides) exportPath() string           { return "" }
func (releaseOverrides) instanceName(n string) string { return n }

func (releaseOverrides) server(s port.ServerDefaults) port.ServerDefaults { return s }
