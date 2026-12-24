package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// sdlc watch, which skills/sweep/SKILL.md starts in a Monitor, passes
// Bruce only the lines that need dk or the session, not a bead building,
// shipped or merged, and a status line each interval: "running" while
// the output file grows, "printed nothing" when it has not (sdlc-jftv). The
// interval is cut from 30 minutes to 2 seconds. Two builders run side by
// side and the later one stops first, so the status line names the earlier,
// which still runs (sdlc-oe6u). Re-armed with the same command after the
// Monitor expires, it repeats no milestone and keeps its clock (sdlc-w9rh).
func TestSweepWatchRelaysMilestonesAndStatus(t *testing.T) {
	shorten(t, &watchTick, 50*time.Millisecond)
	skill := readRepoFile(t, "skills/sweep/SKILL.md")
	if !strings.Contains(skill, "```sh\nsdlc watch \"<path>\"\n```") {
		t.Fatal("skills/sweep/SKILL.md's Monitor command is not sdlc watch \"<path>\"")
	}
	recorded, err := os.ReadFile(filepath.Join("testdata", "sweep-output.txt"))
	must(t, err)
	recorded = append(recorded, []byte(twoBuilders)...)
	p := filepath.Join(t.TempDir(), "out")
	must(t, os.WriteFile(p, recorded, 0o644))

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	stdout, exit := watch(t, p, "--every", "1s")
	lines := make(chan string)
	go func() {
		defer close(lines)
		for s := bufio.NewScanner(stdout); s.Scan(); {
			lines <- s.Text()
		}
	}()
	next := func() string {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatal("the loop ended early")
			}
			return l
		case <-ctx.Done():
			t.Fatal("the loop printed nothing in time")
		}
		return ""
	}
	appendLine := func(l string) {
		f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
		must(t, err)
		_, err = f.WriteString(l + "\n")
		must(t, err)
		must(t, f.Close())
	}

	// Building, shipped and merged lines stay in the file; a bead that
	// ended without a PR and a held PR are relayed.
	want := []string{
		"mn-pddk The garden tending loop moves its measure in a week, or is cut: opus: no PR opened, see mn-pddk.log (1m45s, $0.59)",
		"#1036 feat: mnemd's hooks show each nug by the claim it makes: left for dk: CI failed twice on TestScenarioBanner",
	}
	for i, w := range want {
		if got := next(); got != w {
			t.Fatalf("milestone %d is %q, want %q", i+1, got, w)
		}
	}
	running := regexp.MustCompile(`^sweep running [0-9]+m, at [0-9]{2}:[0-9]{2}: building mn-0dzi; it last printed [0-9]+m ago\.$`)
	silent := regexp.MustCompile(`^sweep has printed nothing for [0-9]+m, at [0-9]{2}:[0-9]{2}, while building mn-0dzi: check the Mac is awake and the sweep is running; if both are, wait for the next report\.$`)
	// The file grew in the first interval.
	if l := next(); !running.MatchString(l) {
		t.Fatalf("the first status line is %q, want the running line", l)
	}
	// It grows in the second, by five waiting lines and a narration line.
	appendLine("#1036 feat: mnemd's hooks show each nug by the claim it makes: bringing it up to main and waiting for its CI")
	appendLine("#1036 feat: mnemd's hooks show each nug by the claim it makes: bringing it up to main")
	appendLine("#1036 feat: mnemd's hooks show each nug by the claim it makes: waiting: CI is running: gh pr checks 1036")
	appendLine("batch of #7 and #8: waiting: the sweep builds and comes back to them once its CI has run")
	appendLine("next bead: waiting: no builder slot free on this machine until 14:05:00")
	appendLine("  \x1b[38;5;245mStill waiting.\x1b[0m")
	if l := next(); !running.MatchString(l) {
		t.Fatalf("the second status line is %q, want the running line", l)
	}
	// It does not grow in the third.
	if l := next(); !silent.MatchString(l) {
		t.Fatalf("the third status line is %q, want the silent line", l)
	}
	// the closing line is relayed, though it names a PR that waits
	closing := "no bead left to build: #1036 feat: mnemd's hooks show each nug by the claim it makes: waiting: CI is running: gh pr checks 1036"
	appendLine(closing)
	appendLine("sweep exited: 0")
	var rest []string
	for l := range lines {
		rest = append(rest, l)
	}
	if code := <-exit; code != 0 {
		t.Fatalf("the loop did not end on sweep exited: exit %d", code)
	}
	if len(rest) == 0 || rest[len(rest)-1] != "sweep exited: 0" {
		t.Fatalf("the loop's last lines are %q, want it to end on sweep exited: 0", rest)
	}
	if !slices.Contains(rest, closing) {
		t.Errorf("the loop dropped the sweep's closing line: %q", rest)
	}
	for _, l := range rest[:len(rest)-1] {
		if l != closing && !silent.MatchString(l) {
			t.Errorf("the loop printed %q after the silent line", l)
		}
	}
	// The output file still holds every line, narration included.
	if b, _ := os.ReadFile(p); !strings.Contains(string(b), "  \x1b[38;5;245mStill waiting.") {
		t.Error("the output file lost a narration line")
	}

	// Re-armed with the same command when the Monitor expires, on a file
	// that keeps growing, with every line relayed, the sweep started 61
	// minutes ago and the last status line 31 minutes ago, the watch repeats
	// no milestone and prints the running line at once, at the real
	// 30-minute interval.
	q := filepath.Join(t.TempDir(), "out")
	must(t, os.WriteFile(q, recorded, 0o644))
	now := time.Now()
	state := fmt.Sprintf("%d %d 1 %d\n", now.Add(-61*time.Minute).Unix(), now.Add(-31*time.Minute).Unix(), strings.Count(string(recorded), "\n"))
	must(t, os.WriteFile(q+".watch", []byte(state), 0o644))
	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	out2, exit2 := watch(t, q)
	p = q // appendLine now writes the re-armed watch's file
	done := make(chan struct{})
	go func() {
		defer close(done)
		for tick := time.NewTicker(300 * time.Millisecond); ; {
			select {
			case <-ctx2.Done():
				return
			case <-tick.C:
				appendLine("  \x1b[38;5;245mStill building.\x1b[0m")
			}
		}
	}()
	r2 := bufio.NewReader(out2)
	first, err := r2.ReadString('\n')
	cancel2()
	<-done
	appendLine("sweep exited: 0")
	go func() { _, _ = io.Copy(io.Discard, r2) }()
	<-exit2
	if err != nil || !running.MatchString(strings.TrimSuffix(first, "\n")) || !strings.HasPrefix(first, "sweep running 61m,") {
		t.Fatalf("the re-armed watch first printed %q (%v), want the running line", first, err)
	}
	// Re-armed once more after it relayed sweep exited:, it prints nothing
	// and ends.
	out3, exit3 := watch(t, q)
	rest3, _ := io.ReadAll(out3)
	if code := <-exit3; code != 0 || len(rest3) != 0 {
		t.Fatalf("the watch re-armed after the sweep exited printed %q and exited %d, want nothing and 0", rest3, code)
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

// watch runs sdlc watch through run(), as the binary would, and returns
// its output and a channel that gets its exit code.
func watch(t *testing.T, args ...string) (io.Reader, <-chan int) {
	t.Helper()
	r, w := io.Pipe()
	exit := make(chan int, 1)
	go func() {
		code := run(append([]string{"watch"}, args...), strings.NewReader(""), w, io.Discard)
		_ = w.Close()
		exit <- code
	}()
	return r, exit
}
