package main

import (
	"slices"
	"testing"

	"github.com/alecthomas/kong"
)

// The whole CLI is observe, next and check (§9). Kong makes commands easy to
// add; that is no reason to add them.
func TestCommandSurface(t *testing.T) {
	cmds := kong.Must(&CLI{}).Model.Children
	got := make([]string, len(cmds))
	for i, n := range cmds {
		got[i] = n.Name
	}
	if want := []string{"observe", "next", "check"}; !slices.Equal(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
}
