// Package integration tests the client against the real server (design
// review §6). Its tests need the integration build tag and the server's npm
// packages installed, with FUSE on Linux or WinFsp on Windows:
//
//	(cd ../server && npm ci)
//	go test -tags integration ./internal/integration/
//
// They start wrangler dev with a token and state of their own, and build
// and run flarefs mount. On Linux they mount through a fault-injecting
// proxy that adds 60 ms of round-trip latency, as measured from Perth. On
// Windows they mount the Volume twice on free drive letters and compare
// Share modes, renames and deletes across the two Sessions with NTFS.
// Without the tag, go test ./... stays off the network.
package integration
