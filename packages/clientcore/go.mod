module github.com/jumpsre/ainm/packages/clientcore

go 1.26.0

require (
	github.com/google/uuid v1.6.0
	github.com/jumpsre/ainm/apps/desktop/port v0.0.0
	github.com/jumpsre/ainm/packages/diagnostics v0.0.0
	github.com/jumpsre/ainm/packages/mihomo v0.0.0
	github.com/jumpsre/ainm/packages/sysproxy v0.0.0
	github.com/jumpsre/ainm/tests/e2e/client v0.0.0
	golang.org/x/net v0.59.0
	golang.org/x/sys v0.48.0
	modernc.org/sqlite v1.38.2
)

require (
	github.com/dustin/go-humanize v1.0.1 // indirect
	github.com/mattn/go-isatty v0.0.20 // indirect
	github.com/ncruces/go-strftime v0.1.9 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	golang.org/x/exp v0.0.0-20250620022241-b7579e27df2b // indirect
	modernc.org/libc v1.66.3 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.11.0 // indirect
)

replace github.com/jumpsre/ainm/apps/desktop/port => ../../apps/desktop/port

replace github.com/jumpsre/ainm/packages/mihomo => ../mihomo

replace github.com/jumpsre/ainm/tests/e2e/client => ../../tests/e2e/client

replace github.com/jumpsre/ainm/packages/diagnostics => ../diagnostics

replace github.com/jumpsre/ainm/packages/sysproxy => ../sysproxy
