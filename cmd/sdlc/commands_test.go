package main

import (
	"context"
	"io"
	"strings"
	"testing"
)

// echo is a command that exists only in this test file.
type echo struct {
	Word string `arg:""`
}

func (c echo) do(_ context.Context, e env) int {
	in, _ := io.ReadAll(e.in)
	_, _ = io.WriteString(e.out, c.Word+" "+string(in)+" "+e.vault)
	return 3
}

// A command added from its own file alone is in --help and run()
// dispatches to it, with its args, stdin, the vault and its exit code.
func TestRunDispatchesAnAddedCommand(t *testing.T) {
	t.Cleanup(addCommand(999, "echo", "Say the word.", func() cmd { return &echo{} }))
	var out, errOut strings.Builder
	code := run([]string{"--vault", "/v", "echo", "hi"}, strings.NewReader("there"), &out, &errOut)
	if code != 3 || out.String() != "hi there /v" {
		t.Errorf("run = %d, printed %q, stderr %q; want 3, %q", code, out.String(), errOut.String(), "hi there /v")
	}
	out.Reset()
	if code := run([]string{"--help"}, nil, &out, &errOut); code != 0 || !strings.Contains(out.String(), "echo <word>") {
		t.Errorf("--help = %d, printed %q; want echo listed", code, out.String())
	}
}
