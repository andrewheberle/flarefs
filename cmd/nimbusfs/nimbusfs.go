package main

import (
	"fmt"
	"os"

	"github.com/andrewheberle/flarefs/pkg/cmd"
)

func main() {
	if err := cmd.Execute(os.Args[1:]); err != nil {
		fmt.Printf("Error during execution: %s\n", err)
		os.Exit(1)
	}
}
