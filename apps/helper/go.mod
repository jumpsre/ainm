module github.com/jumpsre/ainm/apps/helper

go 1.26.0

require (
	github.com/jumpsre/ainm/packages/mihomo v0.0.0
	golang.org/x/sys v0.48.0
)

require (
	github.com/jumpsre/ainm/apps/desktop/port v0.0.0 // indirect
	golang.org/x/net v0.59.0 // indirect
)

replace github.com/jumpsre/ainm/packages/mihomo => ../../packages/mihomo

replace github.com/jumpsre/ainm/apps/desktop/port => ../desktop/port

replace github.com/jumpsre/ainm/tests/e2e/client => ../../tests/e2e/client
