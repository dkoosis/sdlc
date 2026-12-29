package main

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// sdlc watch, which skills/sweep/SKILL.md runs in the background, exits,
// and so wakes the session, only when the sweep has news: a PR merged or
// held, a bead with no PR, gaps filed, a sweep gone quiet (said once) and
// its end. A builder's narration, a waiting line and a bead building or
// shipped do not end it, however long the sweep runs. Run again with the same
// command it repeats nothing (sdlc-ism0.23, sdlc-w9rh). Two builders run side
// by side and the later one stops first, so the quiet line names the earlier,
// which still runs (sdlc-oe6u).
func TestSweepWatchExitsOnlyOnNews(t *testing.T) {
	shorten(t, &watchTick, 20*time.Millisecond)
	skill := readRepoFile(t, "skills/sweep/SKILL.md")
	if !strings.Contains(skill, "```sh\nsdlc watch \"<path>\"\n```") {
		t.Fatal("skills/sweep/SKILL.md's watch command is not sdlc watch \"<path>\"")
	}
	recorded, err := os.ReadFile(filepath.Join("testdata", "sweep-output.txt"))
	must(t, err)
	p := filepath.Join(t.TempDir(), "out")
	must(t, os.WriteFile(p, append(recorded, []byte(twoBuilders)...), 0o644))
	// An older sdlc's place, as a sweep that updates sdlc leaves it, is
	// not read as this one's.
	must(t, os.WriteFile(p+".watch", []byte("1766990000 1766990000 1 2\n"), 0o644))
	appendLines := func(lines ...string) {
		t.Helper()
		f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
		must(t, err)
		_, err = f.WriteString(strings.Join(lines, "\n") + "\n")
		must(t, err)
		must(t, f.Close())
	}
	news := func(when string, w watching, want ...string) {
		t.Helper()
		select {
		case got := <-w:
			if got.code != 0 || got.out != strings.Join(want, "\n")+"\n" {
				t.Fatalf("%s: the watch exited %d and printed\n%s\nwant 0 and\n%s", when, got.code, got.out, strings.Join(want, "\n"))
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: the watch did not exit", when)
		}
	}
	still := func(when string, w watching) {
		t.Helper()
		select {
		case got := <-w:
			t.Fatalf("%s: the watch exited %d and printed %q, want it to go on", when, got.code, got.out)
		case <-time.After(300 * time.Millisecond):
		}
	}

	news("the lines so far", watch(p),
		"#1034 feat: mnemd's hooks show no nugs to a run that sets MNEMD_SHOW=off: merged",
		"#1035 feat: mnemd's watch no longer fires the 15 intentions it fired most: merged",
		"mn-pddk The garden tending loop moves its measure in a week, or is cut: opus: no PR opened, see mn-pddk.log (1m45s, $0.59)",
		"#1037 feat: mnemd's recall reads the new index: merged, on its batch's one CI run in #1040",
		"mn-3ss2.4 mnemd's capture names the session: opus: merged as #1038 (3m2s, $0.40)",
		"#1036 feat: mnemd's hooks show each nug by the claim it makes: left for dk: CI failed twice on TestScenarioBanner")

	w := watch(p)
	still("nothing new", w)
	appendLines("#1036 feat: mnemd's hooks show each nug by the claim it makes: bringing it up to main and waiting for its CI",
		"#1036 feat: mnemd's hooks show each nug by the claim it makes: bringing it up to main",
		"#1036 feat: mnemd's hooks show each nug by the claim it makes: waiting: CI is running: gh pr checks 1036",
		"batch of #7 and #8: waiting: the sweep builds and comes back to them once its CI has run",
		"next bead: waiting: no builder slot free on this machine until 14:05:00",
		"mn-3ss2 mnemd's hooks earn their place: checking",
		"  \x1b[38;5;245mStill waiting.\x1b[0m")
	still("routine lines", w)
	gaps := "mn-3ss2 mnemd's hooks earn their place: opus: gaps filed: mn-3ss2.5 (2m0s, $0.30)"
	appendLines(gaps)
	news("gaps filed", w, gaps)

	// Printing nothing for 31 minutes is news once; more output starts the
	// clock again.
	quietFor := func(d time.Duration) {
		t.Helper()
		at := time.Now().Add(-d)
		must(t, os.Chtimes(p, at, at))
	}
	quietFor(29 * time.Minute)
	w = watch(p)
	still("29 minutes quiet", w)
	quiet := regexp.MustCompile(`^sweep has printed nothing for 31m, at [0-9]{2}:[0-9]{2}, while building mn-0dzi: check the Mac is awake and the sweep is running\.\n$`)
	quietFor(31 * time.Minute)
	if got := <-w; got.code != 0 || !quiet.MatchString(got.out) {
		t.Fatalf("31 minutes quiet: the watch exited %d and printed %q", got.code, got.out)
	}
	w = watch(p)
	still("still quiet", w)
	appendLines("  Writing the test.")
	still("printing again", w)
	quietFor(31 * time.Minute)
	if got := <-w; got.code != 0 || !quiet.MatchString(got.out) {
		t.Fatalf("quiet again: the watch exited %d and printed %q", got.code, got.out)
	}

	// The closing line is relayed, though it names a PR that waits.
	closing := "no bead left to build: #1036 feat: mnemd's hooks show each nug by the claim it makes: waiting: CI is running: gh pr checks 1036"
	appendLines(closing, "sweep exited: 0")
	news("the sweep's end", watch(p), closing, "sweep exited: 0")
	// Run once more after the end, it prints nothing and exits.
	if got := <-watch(p); got.code != 0 || got.out != "" {
		t.Fatalf("after the sweep's end the watch exited %d and printed %q, want 0 and nothing", got.code, got.out)
	}
}

// twoBuilders is two builders run side by side: mn-pddk starts after
// mn-0dzi and stops first, without a PR, while mn-0dzi still builds.
const twoBuilders = `mn-0dzi A merged change to mnemd's Go binaries is installed on the Mac within the hour: building, limit 1h30m0s
mn-pddk The garden tending loop moves its measure in a week, or is cut: building, limit 1h30m0s
  Reading the bead.
mn-pddk The garden tending loop moves its measure in a week, or is cut: opus: no PR opened, see mn-pddk.log (1m45s, $0.59)
  Writing the test.
#1037 feat: mnemd's recall reads the new index: merged, on its batch's one CI run in #1040
mn-3ss2.4 mnemd's capture names the session: opus: merged as #1038 (3m2s, $0.40)
#1036 feat: mnemd's hooks show each nug by the claim it makes: left for dk: CI failed twice on TestScenarioBanner
`

type watched struct {
	code int
	out  string
}

type watching <-chan watched

// watch runs sdlc watch on path through run(), as the binary would, and
// sends its exit code and output when it exits.
func watch(path string) watching {
	c := make(chan watched, 1)
	go func() {
		var out strings.Builder
		code := run([]string{"watch", path}, strings.NewReader(""), &out, io.Discard)
		c <- watched{code, out.String()}
	}()
	return c
}
