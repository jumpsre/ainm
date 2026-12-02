module github.com/jumpsre/ainm/tests/backend

go 1.26.0

require (
	github.com/jumpsre/ainm/packages/mihomo v0.0.0
	github.com/jumpsre/ainm/services/api v0.0.0
)

replace github.com/jumpsre/ainm/services/api => ../../services/api

replace github.com/jumpsre/ainm/packages/mihomo => ../../packages/mihomo
