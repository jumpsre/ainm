module github.com/jumpsre/ainm/packages/diagnostics

go 1.26.0

require (
	github.com/jumpsre/ainm/apps/desktop/port v0.0.0
	github.com/jumpsre/ainm/packages/mihomo v0.0.0
	github.com/jumpsre/ainm/tests/e2e/client v0.0.0
	golang.org/x/net v0.59.0
)

require golang.org/x/sys v0.48.0 // indirect

replace github.com/jumpsre/ainm/apps/desktop/port => ../../apps/desktop/port
replace github.com/jumpsre/ainm/packages/mihomo => ../mihomo
replace github.com/jumpsre/ainm/tests/e2e/client => ../../tests/e2e/client
