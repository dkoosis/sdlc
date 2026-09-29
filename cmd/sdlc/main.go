// Command sdlc is the completion-time controller CLI. The whole CLI is
// observe, next and check (assignment.md §9).
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/alecthomas/kong"

	"github.com/dkoosis/sdloop/internal/sdlc"
)

// CLI is the command tree.
type CLI struct {
	Observe ObserveCmd `cmd:"" help:"Print the canonical snapshot."`
	Next    NextCmd    `cmd:"" help:"Observe, route, append to evidence, print {action, reason}."`
	Check   CheckCmd   `cmd:"" help:"Run the public checks; record the result against the current fingerprint."`
}

// ObserveCmd implements `sdlc observe`.
type ObserveCmd struct{}

// NextCmd implements `sdlc next`.
type NextCmd struct{}

// CheckCmd implements `sdlc check`.
type CheckCmd struct{}

// Run prints the canonical snapshot.
func (*ObserveCmd) Run(out io.Writer) error {
	s, err := sdlc.Observe(".")
	if err != nil {
		return fmt.Errorf("observe: %w", err)
	}
	return writeJSON(out, s)
}

// Run routes the current snapshot to one decision.
func (*NextCmd) Run(out io.Writer) error {
	s, err := sdlc.Observe(".")
	if err != nil {
		return fmt.Errorf("observe: %w", err)
	}
	r, err := sdlc.Route(s)
	if err != nil {
		return fmt.Errorf("route: %w", err)
	}
	return writeJSON(out, r.Decision)
}

var errNotImplemented = errors.New("not implemented")

// Run runs the public checks.
func (*CheckCmd) Run() error {
	return fmt.Errorf("check: %w", errNotImplemented)
}

func writeJSON(out io.Writer, v any) error {
	if err := json.NewEncoder(out).Encode(v); err != nil {
		return fmt.Errorf("write json: %w", err)
	}
	return nil
}

func main() {
	var cli CLI
	ctx := kong.Parse(&cli,
		kong.Description("Completion-time controller: given what is true now, what should happen next?"),
		kong.UsageOnError(),
		kong.BindTo(io.Writer(os.Stdout), (*io.Writer)(nil)))
	ctx.FatalIfErrorf(ctx.Run())
}
