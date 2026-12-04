// Package integration tests the client against the real server, behind a
// fault-injecting proxy (design review §6). Its tests need the integration
// build tag, Linux with FUSE, and the server's npm packages installed:
//
//	(cd ../server && npm ci)
//	go test -tags integration ./internal/integration/
//
// They start wrangler dev with a token and state of their own, build and
// run flarefs mount, and add 60 ms of round-trip latency, as measured from
// Perth. Without the tag, go test ./... stays off the network.
package integration
