module github.com/friddle-self-recursive-agent/core_system_workservice

go 1.26.0

require (
	github.com/coder/websocket v1.8.15
	golang.org/x/net v0.48.0
	gopkg.in/yaml.v3 v3.0.1
	modernc.org/sqlite v1.63.0
)

require (
	filippo.io/edwards25519 v1.2.0 // indirect
	github.com/dustin/go-humanize v1.1.0 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/mattn/go-isatty v0.0.24 // indirect
	github.com/ncruces/go-strftime v1.1.0 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	golang.org/x/sys v0.49.0 // indirect
	golang.org/x/text v0.32.0 // indirect
	modernc.org/libc v1.80.1 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.12.1 // indirect
)

require (
	github.com/friddle-self-recursive-agent/connectops-gh v0.0.0
	github.com/go-sql-driver/mysql v1.11.0
	github.com/klauspost/compress v1.19.2
	github.com/pmezard/go-difflib v1.0.0
	github.com/yuin/goldmark v1.8.7
)

replace github.com/friddle-self-recursive-agent/connectops-gh => ../connectops-gh
