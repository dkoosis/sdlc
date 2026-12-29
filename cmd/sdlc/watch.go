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

// Watch waits for news from a running sweep, in the file its output goes to,
// prints it and exits, so a session that runs it in the background spends a
// turn only on news: a line that is not routine, or a sweep that has gone
// quiet. It keeps its place in <path>.watch, so the same command run again
// picks up at the first line it has not relayed (sdlc-ism0.23).
type Watch struct {
	Path  string        `arg:"" help:"The file the sweep's output goes to."`
	Quiet time.Duration `default:"30m" hidden:"" help:"How long the file may stay unchanged before the watch says so, once."`
}

var _ = addCommand(85, "watch", "Wait for a running sweep's next news, from the file its output goes to, print it and exit: a PR merged or held, a bead stopped, gaps filed, 30 minutes with nothing printed, the sweep's end. Run it again for the next: it picks up where it stopped.", func() cmd { return &Watch{} })

var (
	ansi = regexp.MustCompile("\x1b\\[[0-9;]*m")
	// waiting is a PR's own line, a batch's or the next bead's: the sweep's closing
	// line, which may name a waiting PR, is relayed (sdlc-cnj4)
	waiting   = regexp.MustCompile(`^(\S*#\d+ .*|batch of #.*|next bead): (waiting(: | for its CI)|bringing it up to main( and waiting for its CI)?$)`)
	sweepEnds = regexp.MustCompile(`^(sweep exited: |\[killed\])`)
	// calm is a bead building or checked, or a PR shipped: the board above
	// the prompt and sdlc status show these, so they stay in the file. Any
	// other line, a shape not seen before among them, is relayed, so no
	// failure is silent.
	calm = regexp.MustCompile(`: (building, limit \S+|checking|\S+: shipped as \S+( \([^)]*\))?)$`)
)

// watchState is the watch's place: how many lines it has read, and how many
// the file had when it last said the sweep was quiet, so it says so once.
type watchState struct{ seen, quietAt int }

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
		ended, news := false, false
		for i, l := range lines {
			l = ansi.ReplaceAllString(strings.TrimSuffix(l, "\n"), "")
			ended = ended || sweepEnds.MatchString(l)
			if i < st.seen || strings.HasPrefix(l, "  ") || waiting.MatchString(l) || calm.MatchString(l) {
				continue
			}
			if err := write(e.out, l+"\n"); err != nil {
				return err
			}
			news = true
		}
		st.seen = len(lines)
		if fi, err := os.Stat(w.Path); err == nil && !ended && !news && st.quietAt != len(lines) {
			if quiet := time.Since(fi.ModTime()); quiet >= w.Quiet {
				if err := write(e.out, quietLine(quiet, lines)+"\n"); err != nil {
					return err
				}
				st.quietAt, news = len(lines), true
			}
		}
		w.save(st)
		if ended || news {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// quietLine says that the sweep has printed nothing for quiet, and what it
// builds.
func quietLine(quiet time.Duration, lines []string) string {
	building := strings.Join(stillBuilding(lines), ", ")
	if building == "" {
		building = "nothing"
	}
	return fmt.Sprintf("sweep has printed nothing for %dm, at %s, while building %s: check the Mac is awake and the sweep is running.", int(quiet.Minutes()), time.Now().Format("15:04"), building)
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

// placeFormat is the state file's one line. Its words keep a file an older
// watch wrote, four bare numbers, from being misread as this one's.
const placeFormat = "read %d quiet %d\n"

func (w Watch) load() watchState {
	var st watchState
	if b, err := os.ReadFile(w.Path + ".watch"); err == nil {
		if _, err := fmt.Sscanf(string(b), placeFormat, &st.seen, &st.quietAt); err == nil {
			return st
		}
	}
	return watchState{quietAt: -1}
}

func (w Watch) save(st watchState) {
	// Whole or not at all: the harness may kill the watch mid-save.
	_ = writeWhole(w.Path+".watch", fmt.Appendf(nil, placeFormat, st.seen, st.quietAt))
}
