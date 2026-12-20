package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"syscall"

	"github.com/alecthomas/kong"
)

// CLI is bare sdlc and the flags every command shares. Bare `sdlc` prints
// the report; --hook wraps it as SessionStart hook JSON, for dk and the
// agent alike. Each command adds itself from its own file (addCommand).
type CLI struct {
	Report    struct{}         `cmd:"" default:"1" hidden:""`
	Version   kong.VersionFlag `help:"Print the version and exit."`
	Hook      bool             `help:"Print the report as SessionStart hook JSON."`
	Outcomes  bool             `help:"Print whether changes hold, review is worth its cost and dk's attention is spent well: rework and lands as meant on the last 50 merged PRs, each reviewer's findings and escapes, and each North Star measure over the last 30 days beside its value about 30 days before."`
	Readings  bool             `help:"Implies --outcomes: print only each North Star reading over the last 30 days, one a line of seven tab-separated fields."`
	Attention bool             `help:"Implies --outcomes --readings: print only dk's two attention readings, from transcripts and closed beads, reading no PR from GitHub."`
	Vault     string           `help:"The vault; a session at its root opens on dk's daily brief." env:"SDLC_VAULT" default:"~/nugbases/dk" type:"path"`
}

// env is what a command runs with: the streams and the shared flags.
type env struct {
	in       io.Reader
	out, err io.Writer
	vault    string
}

// cmd is one sdlc command. do runs it and returns the exit code; a command
// whose run returns an error passes it to fail.
type cmd interface {
	do(ctx context.Context, e env) int
}

// fail is the exit code for err: 0 for nil, else 1 with err on stderr.
func fail(e env, err error) int {
	if err == nil {
		return 0
	}
	fmt.Fprintln(e.err, "sdlc:", err)
	return 1
}

// listed is one entry in the command list: its place in --help, its
// name, help and kong tags, and a fresh copy of it for each parse.
type listed struct {
	place      int
	name, help string
	tags       []string
	fresh      func() cmd
}

var commands []listed

// addCommand adds a command to sdlc, shown at place among the others in
// --help; a command's own file calls it in a package-level var. It returns a function
// that takes the command out again, for a test.
func addCommand(place int, name, help string, fresh func() cmd, tags ...string) (remove func()) {
	commands = append(commands, listed{place, name, help, tags, fresh})
	return func() {
		commands = slices.DeleteFunc(commands, func(c listed) bool { return c.name == name })
	}
}

// exited is the code kong exits with, after --help or --version.
type exited int

// parse reads args into cli and a fresh copy of each command, and returns
// the command chosen: bare sdlc, or any command with --outcomes, is the report.
func parse(cli *CLI, args []string, out, errOut io.Writer) (cmd, error) {
	k, made, err := newKong(cli, out, errOut)
	if err != nil {
		return nil, err
	}
	kc, err := k.Parse(args)
	k.FatalIfErrorf(err) // as kong.Parse: the error, then exit 80 through kong.Exit

	// --outcomes is shared, so kong takes it after a command too: it prints
	// the outcomes and runs no command (sdlc merge 1 --outcomes merges nothing).
	// Its own flags mean nothing without it, so each implies it, and runs no
	// command either: none is accepted and then ignored.
	cli.Readings = cli.Readings || cli.Attention
	cli.Outcomes = cli.Outcomes || cli.Readings
	if n := kc.Selected(); !cli.Outcomes && n != nil && made[n.Name] != nil {
		return made[n.Name], nil
	}
	return bare{cli}, nil
}

// newKong is sdlc's command model over cli and a fresh copy of each
// command, by name.
func newKong(cli *CLI, out, errOut io.Writer) (*kong.Kong, map[string]cmd, error) {
	list := slices.SortedStableFunc(slices.Values(commands), func(a, b listed) int { return cmp.Compare(a.place, b.place) })
	made := map[string]cmd{}
	opts := make([]kong.Option, 0, 4+len(list))
	opts = append(opts,
		kong.Description("What are we doing, and what is the next step? With no command, sdlc prints the report: the North Star, the current epic, the last session's recap and the next step."),
		kong.Vars{"version": version},
		kong.Writers(out, errOut),
		kong.Exit(func(code int) { panic(exited(code)) }),
	)
	for _, c := range list {
		made[c.name] = c.fresh()
		opts = append(opts, kong.DynamicCommand(c.name, c.help, "", made[c.name], c.tags...))
	}
	k, err := kong.New(cli, opts...)
	return k, made, err
}

// bare is sdlc with no command: the report, as hook JSON with --hook, or
// --outcomes.
type bare struct{ cli *CLI }

func (b bare) do(ctx context.Context, e env) int {
	err := runReport(ctx, *b.cli, e.out)
	if b.cli.Hook && errors.Is(err, syscall.EAGAIN) {
		return 0 // the process table is full: a hook that failed would say so in every session started then (sdlc-phtt)
	}
	return fail(e, err)
}

// run is the binary: it parses args and runs the command chosen, or the
// report, and returns the exit code.
func run(args []string, in io.Reader, out, errOut io.Writer) (code int) {
	defer func() {
		if r := recover(); r != nil {
			c, ok := r.(exited)
			if !ok {
				panic(r)
			}
			code = int(c)
		}
	}()
	var cli CLI
	c, err := parse(&cli, args, out, errOut)
	if err != nil {
		return fail(env{err: errOut}, err)
	}
	e := env{in: in, out: out, err: errOut, vault: cli.Vault}
	return c.do(context.Background(), e)
}
