// Command sdlc is the engine: it reads the current epic and names
// the next step toward closing it (SPEC.md).
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"
)

// version is stamped by the Makefile (-X main.version): r<PR>-<commit> for a
// release, a merge to main, else the commit.
var version = "dev"

// maxDepth is how many sdlc may run inside one another, each started by the
// one before through some command it runs. sdlc sweep's builder, its hook
// and its ship's review run sdlc about four deep; a fake bd that ran sdlc
// status from bd ready ran it 3,673 deep and filled the Mac's process table
// (sdlc-lwux).
const maxDepth = 8

func main() {
	if slices.Contains(os.Args[1:], "--hook") { // before the hand-off, which runs another folder's copy
		keepPluginFolder(filepath.Dir(filepath.Dir(selfPath())), os.Getenv("HOME"), time.Now()) // exe is <root>/.bin/sdlc
	}
	selfHandOff(os.Args[1:])
	// after the hand-off, which runs main again in the copy it hands to
	if refused := deeper(); refused != "" {
		fmt.Fprintln(os.Stderr, refused)
		os.Exit(1) // not 2, which Claude Code reads from a hook as a block: a refused delegate hook would refuse every tool call

	}
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// deeper counts this sdlc in SDLC_DEPTH, which each program it starts
// inherits, or says why it refuses to run past maxDepth.
func deeper() (refused string) {
	n, _ := strconv.Atoi(os.Getenv("SDLC_DEPTH"))
	if n >= maxDepth {
		return fmt.Sprintf("sdlc: refused to start: %d sdlc already run one inside another (SDLC_DEPTH), the most allowed; a command sdlc runs is running sdlc again", n)
	}
	_ = os.Setenv("SDLC_DEPTH", strconv.Itoa(n+1))
	return ""
}
