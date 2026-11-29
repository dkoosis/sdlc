// Command sdlc is the engine: it reads the current epic and names
// the next step toward closing it (SPEC.md).
package main

import "os"

// version is stamped by the Makefile (-X main.version).
var version = "dev"

func main() {
	selfHandOff(os.Args[1:])
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
