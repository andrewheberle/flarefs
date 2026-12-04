// Command s4 is spike S4's throwaway tool (#75): it measures chunk transport
// against a FlareFS Worker, and the deduplication of saved file versions at
// several FastCDC averages.
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "transport":
		err = transport(os.Args[2:])
	case "dedup":
		err = dedup(os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "s4:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  s4 transport -url <server> -volume <id> -token-file <file> [flags]
  s4 dedup [-averages 256K,512K,1M,2M] <version> <version>...

Run "s4 <command> -h" for a command's flags.`)
	os.Exit(2)
}
