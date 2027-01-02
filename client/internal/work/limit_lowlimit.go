//go:build lowlimit

package work

// A client built with the lowlimit tag, as the integration tests build one,
// takes files of at most 16 chunks: 1 MiB always fits, and over 16 MiB never
// does.
func init() { maxChunks = 16 }
