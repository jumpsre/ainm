module github.com/jumpsre/ainm/tests/backend

go 1.26.0

require (
	github.com/google/uuid v1.6.0
	github.com/jackc/pgx/v5 v5.13.0
	github.com/jumpsre/ainm/packages/mihomo v0.0.0
	github.com/jumpsre/ainm/services/api v0.0.0
)

replace github.com/jumpsre/ainm/services/api => ../../services/api

replace github.com/jumpsre/ainm/packages/mihomo => ../../packages/mihomo
