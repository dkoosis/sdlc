package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
)

// Watch relays the lines of a running sweep that need dk or the session,
// from the file its output goes to, and a status line each interval, for a Monitor to wake Claude on. It
// keeps its place in <path>.watch, so when the Monitor expires while the
// sweep runs, Claude re-arms it with the same command: it picks up at the
// first line it has not relayed, and its status lines keep their clock
// (sdlc-w9rh).
type Watch struct {
	Path  string        `arg:"" help:"The file the sweep's output goes to."`
	Every time.Duration `default:"30m" hidden:"" help:"How often to print a status line."`
}

var _ = addCommand(85, "watch", "Relay the lines of a running sweep that need dk, from the file its output goes to, and a status line every 30 minutes, until the sweep exits. Run it again after a Monitor expires: it picks up where it stopped.", func() cmd { return &Watch{} })

var (
	ansi = regexp.MustCompile("\x1b\\[[0-9;]*m")
	// waiting is a PR's own line, a batch's or the next bead's: the sweep's closing
	// line, which may name a waiting PR, is relayed (sdlc-cnj4)
	waiting   = regexp.MustCompile(`^(\S*#\d+ .*|batch of #.*|next bead): (waiting(: | for its CI)|bringing it up to main( and waiting for its CI)?$)`)
	sweepEnds = regexp.MustCompile(`^(sweep exited: |\[killed\])`)
	// calm is a bead building or checked, or a PR shipped or merged (alone,
	// in a batch or while its builder ran): the
	// board above the prompt and sdlc status show these, so they stay in
	// the file. Any other line, a shape not seen before among them, is
	// relayed, so no failure is silent.
	calm = regexp.MustCompile(`: (building, limit \S+|checking|\S+: (shipped|merged) as \S+( \([^)]*\))?|merged, on its batch's one CI run in #[0-9]+)$|[:;] merged$`)
)

// watchState is the watch's place: when the sweep's watch first ran, when
// it last printed a status line and how many lines the file had then, and
// how many lines it has relayed.
type watchState struct {
	start, saidAt   int64
	saidLines, seen int
}

// watchTick is how often a watch reads the file again; a test shortens it.
var watchTick = time.Second

func (w Watch) do(ctx context.Context, e env) int {
	return fail(e, w.run(ctx, e))
}

func (w Watch) run(ctx context.Context, e env) error {
	st := w.load()
	tick := time.NewTicker(watchTick)
	defer tick.Stop()
	for {
		b, err := os.ReadFile(w.Path)
		if err != nil {
			return fmt.Errorf("watch: %w", err)
		}
		// Only whole lines: the last may still be being written.
		lines := strings.SplitAfter(string(b[:bytes.LastIndexByte(b, '\n')+1]), "\n")
		lines = lines[:len(lines)-1]
		// The end is looked for in the whole file, so a watch re-armed after
		// it relayed the sweep's last line ends too.
		ended := false
		for i, l := range lines {
			l = ansi.ReplaceAllString(strings.TrimSuffix(l, "\n"), "")
			ended = ended || sweepEnds.MatchString(l)
			if i < st.seen || strings.HasPrefix(l, "  ") || waiting.MatchString(l) || calm.MatchString(l) {
				continue
			}
			if err := write(e.out, l+"\n"); err != nil {
				return err
			}
		}
		st.seen = len(lines)
		if ended {
			w.save(st)
			return nil
		}
		if now := time.Now(); now.Unix() >= st.saidAt+int64(w.Every.Seconds()) {
			if err := write(e.out, w.status(now, st, lines)+"\n"); err != nil {
				return err
			}
			st.saidAt, st.saidLines = now.Unix(), len(lines)
		}
		w.save(st)
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// status is how long the sweep has run and what it builds, or, when the
// file has not grown since the last status line, that it printed nothing.
func (w Watch) status(now time.Time, st watchState, lines []string) string {
	last := now
	if fi, err := os.Stat(w.Path); err == nil {
		last = fi.ModTime()
	}
	quiet := int(now.Sub(last).Minutes())
	at := now.Format("15:04")
	building := strings.Join(stillBuilding(lines), ", ")
	if building == "" {
		building = "nothing"
	}
	if len(lines) > st.saidLines {
		return fmt.Sprintf("sweep running %dm, at %s: building %s; it last printed %dm ago.", (now.Unix()-st.start)/60, at, building, quiet)
	}
	return fmt.Sprintf("sweep has printed nothing for %dm, at %s, while building %s: check the Mac is awake and the sweep is running; if both are, wait for the next report.", quiet, at, building)
}

// stillBuilding is each bead whose `building` line has no later line of its
// own, in the order they started: builders run side by side, and one can
// stop before an earlier one.
func stillBuilding(lines []string) []string {
	var order []string
	on := map[string]bool{}
	for _, l := range lines {
		l = ansi.ReplaceAllString(l, "")
		if l == "" || l[0] == ' ' || l[0] == '#' || l[0] == '\n' {
			continue
		}
		id, _, _ := strings.Cut(l, " ")
		if strings.Contains(l, ": building, limit ") {
			if !on[id] {
				order = append(order, id)
			}
			on[id] = true
			continue
		}
		on[id] = false
	}
	var out []string
	seen := map[string]bool{}
	for _, id := range order {
		if on[id] && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (w Watch) load() watchState {
	var st watchState
	if b, err := os.ReadFile(w.Path + ".watch"); err == nil {
		if _, err := fmt.Sscan(string(b), &st.start, &st.saidAt, &st.saidLines, &st.seen); err == nil {
			return st
		}
	}
	now := time.Now().Unix()
	return watchState{start: now, saidAt: now}
}

func (w Watch) save(st watchState) {
	// Whole or not at all: a Monitor that expires kills the watch mid-save.
	_ = writeWhole(w.Path+".watch", fmt.Appendf(nil, "%d %d %d %d\n", st.start, st.saidAt, st.saidLines, st.seen))
}
