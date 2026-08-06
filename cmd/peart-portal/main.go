// Command peart-portal runs the PEART client facing surface: the read only API under
// /portal/api/v1 and, embedded in the same binary, the client interface that consumes it.
package main

import (
	"fmt"
	"os"
)

// version identifies the build. It is overwritten at build time via -ldflags; see the Makefile.
var version = "dev"

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: peart-portal <command>")
		os.Exit(2)
	}

	switch os.Args[1] {
	case "version":
		fmt.Println("peart-portal " + version)
	case "serve":
		os.Exit(cmdServe(os.Args[2:]))
	default:
		fmt.Fprintf(os.Stderr, "peart-portal: unknown command %q\n", os.Args[1])
		os.Exit(2)
	}
}
