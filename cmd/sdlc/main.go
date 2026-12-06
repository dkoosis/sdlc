// Command sdlc is the engine: it reads the current epic and names
// the next step toward closing it (SPEC.md).
package main

import (
	"os"
	"path/filepath"
	"slices"
	"time"
)

// version is stamped by the Makefile (-X main.version).
var version = "dev"

func main() {
	if slices.Contains(os.Args[1:], "--hook") { // before the hand-off, which runs another folder's copy
		keepPluginFolder(filepath.Dir(filepath.Dir(selfPath())), os.Getenv("HOME"), time.Now()) // exe is <root>/.bin/sdlc
	}
	selfHandOff(os.Args[1:])
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
