// Command minigit is a from-scratch implementation of a subset of Git.
package main

import (
	"os"

	"minigit/internal/cli"
)

func main() {
	os.Exit(cli.Main(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
