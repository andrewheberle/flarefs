//go:build !windows

// Command s3-client mounts the spike server's Volume. It only runs on
// Windows; build it with GOOS=windows.
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "s3-client only runs on Windows (build with GOOS=windows GOARCH=amd64 CGO_ENABLED=0)")
	os.Exit(1)
}
