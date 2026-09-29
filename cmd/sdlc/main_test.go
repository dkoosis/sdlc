package main

import (
	"io"
	"slices"
	"testing"

	"github.com/alecthomas/kong"
)

// TestCommandSurface pins the whole CLI to observe, next and check (§9).
// Kong makes commands easy to add; that is no reason to add them.
func TestCommandSurface(t *testing.T) {
	var cli CLI
	p, err := newParser(&cli, kong.Writers(io.Discard, io.Discard))
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, 0, len(p.Model.Children))
	for _, n := range p.Model.Children {
		got = append(got, n.Name)
	}
	want := []string{"observe", "next", "check"}
	if !slices.Equal(got, want) {
		t.Fatalf("commands = %v, want %v", got, want)
	}
}

func TestParseEachCommand(t *testing.T) {
	for _, cmd := range []string{"observe", "next", "check"} {
		var cli CLI
		p, err := newParser(&cli, kong.Writers(io.Discard, io.Discard))
		if err != nil {
			t.Fatal(err)
		}
		ctx, err := p.Parse([]string{cmd})
		if err != nil {
			t.Fatalf("parse %q: %v", cmd, err)
		}
		if ctx.Command() != cmd {
			t.Fatalf("command = %q, want %q", ctx.Command(), cmd)
		}
	}
}
