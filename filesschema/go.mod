module github.com/epistemer/files/filesschema

go 1.26.0

tool github.com/epistemer/cfgx/cmd/cfgx

replace github.com/epistemer/files => ../

require (
	github.com/epistemer/cfgx v0.5.0
	github.com/epistemer/files v0.0.0-00010101000000-000000000000
	github.com/spf13/cobra v1.10.2
	go.etcd.io/bbolt v1.5.0
)

require (
	github.com/epistemer/errors v0.2.0 // indirect
	github.com/epistemer/i18n v0.2.0 // indirect
	github.com/gabriel-vasile/mimetype v1.4.16 // indirect
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/spf13/pflag v1.0.10 // indirect
	go.yaml.in/yaml/v4 v4.0.0 // indirect
	golang.org/x/mod v0.43.0 // indirect
	golang.org/x/sync v0.25.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.45.0 // indirect
	golang.org/x/tools v0.53.0 // indirect
	google.golang.org/protobuf v1.36.12 // indirect
)
