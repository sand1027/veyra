// Command veyra-cli is the operator/developer CLI for Veyra. Milestone 1
// implements only `version`; administrative commands (backup, promote,
// index rebuild, migrate) are added alongside the milestones that
// introduce the functionality they operate on
// (docs/IMPLEMENTATION_ROADMAP.md).
package main

import (
	"fmt"
	"os"

	"veyra/internal/buildinfo"
)

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(1)
	}

	switch os.Args[1] {
	case "version":
		fmt.Printf("veyra-cli %s (commit %s, %s)\n", buildinfo.Version, buildinfo.Commit, buildinfo.GoVersion())
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "veyra-cli: unknown command %q\n\n", os.Args[1])
		printUsage()
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`veyra-cli - Veyra operator/developer CLI

Usage:
  veyra-cli <command>

Commands:
  version   Print version information.
  help      Show this message.

More commands (backup, restore, promote, index rebuild, migrate) are
added as the corresponding server functionality is implemented.`)
}
