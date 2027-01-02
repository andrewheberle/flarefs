// Package integration tests the client against the real server (design
// review §6). Its tests need the integration build tag and the server's npm
// packages installed, with FUSE on Linux or WinFsp on Windows:
//
//	(cd ../server && npm ci)
//	go test -tags integration ./internal/integration/
//
// They start wrangler dev with a token and state of their own, and build
// and run flarefs mount, through a fault-injecting proxy that shapes
// traffic as measured from Perth: the Session's latency, the cost of each
// chunk request, and the bandwidth each way, by the profile
// FLAREFS_PROXY_PROFILE names (fixed, common or limited; common if unset),
// with jitter from a seed FLAREFS_PROXY_SEED can set.
// FLAREFS_SERVER_DIR and FLAREFS_SERVER_RELEASE have them start another
// release's server.
// On Windows they mount on
// free drive letters, and also mount the Volume twice, without the proxy,
// to compare Share modes, renames and deletes across the two Sessions
// with NTFS.
// With the bench tag as well, TestScenarios runs the scenario suite
// (internal/scenario) against mounts through the proxy, and checks each
// action's server calls against its budget.
// Without the tags, go test ./... stays off the network.
package integration
