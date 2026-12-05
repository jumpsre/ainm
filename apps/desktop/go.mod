module github.com/jumpsre/ainm/apps/desktop

go 1.27.4

tool github.com/egoist/mygo/cmd/mygo

require (
	github.com/egoist/mygo v0.10.0
	github.com/jumpsre/ainm/apps/desktop/port v0.0.0
	github.com/jumpsre/ainm/packages/clientcore v0.0.0
	github.com/jumpsre/ainm/packages/design-tokens v0.0.0
	github.com/jumpsre/ainm/packages/mihomo v0.0.0
	golang.org/x/image v0.46.0
)

require (
	github.com/ProtonMail/go-crypto v1.4.1 // indirect
	github.com/cloudflare/circl v1.6.2 // indirect
	github.com/dustin/go-humanize v1.0.1 // indirect
	github.com/ebitengine/purego v0.11.1 // indirect
	github.com/go-text/typesetting v0.3.5 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/jumpsre/ainm/packages/diagnostics v0.0.0 // indirect
	github.com/jumpsre/ainm/packages/sysproxy v0.0.0 // indirect
	github.com/klauspost/compress v1.18.6 // indirect
	github.com/mattn/go-isatty v0.0.20 // indirect
	github.com/ncruces/go-strftime v0.1.9 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	github.com/ulikunitz/xz v0.5.15 // indirect
	go.digitalxero.dev/rpm v0.3.4 // indirect
	golang.org/x/crypto v0.57.0 // indirect
	golang.org/x/exp v0.0.0-20250620022241-b7579e27df2b // indirect
	golang.org/x/net v0.59.0 // indirect
	golang.org/x/sys v0.48.0 // indirect
	golang.org/x/text v0.43.0 // indirect
	modernc.org/libc v1.66.3 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.11.0 // indirect
	modernc.org/sqlite v1.38.2 // indirect
)

replace github.com/jumpsre/ainm/packages/design-tokens => ../../packages/design-tokens

replace github.com/jumpsre/ainm/apps/desktop/port => ./port

replace github.com/jumpsre/ainm/packages/clientcore => ../../packages/clientcore

replace github.com/jumpsre/ainm/packages/diagnostics => ../../packages/diagnostics

replace github.com/jumpsre/ainm/packages/mihomo => ../../packages/mihomo

replace github.com/jumpsre/ainm/packages/sysproxy => ../../packages/sysproxy

replace github.com/jumpsre/ainm/tests/e2e/client => ../../tests/e2e/client
