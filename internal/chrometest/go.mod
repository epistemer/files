module github.com/epistemer/files/internal/chrometest

go 1.26.0

replace github.com/epistemer/files => ../..

require (
	github.com/chromedp/cdproto v0.160.12
	github.com/chromedp/chromedp v0.24.1
	github.com/epistemer/files v0.0.0-00010101000000-000000000000
)

require (
	github.com/epistemer/cfgx v0.5.0 // indirect
	github.com/epistemer/errors v0.2.0 // indirect
	github.com/epistemer/i18n v0.2.0 // indirect
	github.com/gabriel-vasile/mimetype v1.4.16 // indirect
	github.com/go-json-experiment/json v0.0.0-20260213210345-44df1a37e875 // indirect
	go.etcd.io/bbolt v1.5.0 // indirect
	golang.org/x/sys v0.49.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	google.golang.org/protobuf v1.36.12 // indirect
)
