module github.com/andrewheberle/flarefs/client

go 1.26.0

toolchain go1.27.4

tool google.golang.org/protobuf/cmd/protoc-gen-go

require (
	github.com/PlakarKorp/go-cdc-chunkers/v2 v2.0.0
	github.com/andrewheberle/iecbyte v1.1.0
	github.com/andrewheberle/simplecommand v0.8.0
	github.com/bep/simplecobra v0.8.0
	github.com/coder/websocket v1.8.15
	github.com/hanwen/go-fuse/v2 v2.12.1
	github.com/spf13/cobra v1.10.2
	github.com/winfsp/go-winfsp v1.0.6
	golang.org/x/sys v0.50.0
	golang.org/x/text v0.44.0
	google.golang.org/protobuf v1.36.12
)

require (
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/klauspost/cpuid/v2 v2.0.12 // indirect
	github.com/pkg/errors v0.9.1 // indirect
	github.com/spf13/pflag v1.0.10 // indirect
	github.com/zeebo/blake3 v0.2.4 // indirect
)

replace github.com/winfsp/go-winfsp => github.com/andrewheberle/go-winfsp v1.0.7-0.20261204085833-c9e52470867e
