module github.com/andrewheberle/flarefs/spikes/s9-scanner-hints

go 1.26.0

toolchain go1.27.5

require (
	github.com/hanwen/go-fuse/v2 v2.12.1
	github.com/winfsp/go-winfsp v1.0.6
)

require (
	github.com/pkg/errors v0.9.1 // indirect
	golang.org/x/sys v0.51.0
)

replace github.com/winfsp/go-winfsp => github.com/andrewheberle/go-winfsp v1.0.7-0.20261205033457-e9167b42cced
