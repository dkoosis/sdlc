package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A run with no known cost costs 0, and a line gives it no time or $0.00.
func TestNarrateUnknownCost(t *testing.T) {
	_, cost := narrate(strings.NewReader(`{"type":"result","duration_ms":61000,"total_cost_usd":null}`), io.Discard)
	if got := (runCost{took: 61 * time.Second, build: cost}).String(); got != "" || cost != 0 {
		t.Errorf("got %q %v", got, cost)
	}
}

// The cost is the last turn's, which counts the whole run: a builder woken by
// a background task ends with another result.
func TestNarrateLastCost(t *testing.T) {
	if _, cost := narrate(strings.NewReader(`{"type":"result","total_cost_usd":1}`+"\n"+`{"type":"result","total_cost_usd":2.5}`+"\n"), io.Discard); cost != 2.5 {
		t.Errorf("got %v, want the last cost", cost)
	}
}

// A builder's line prints whole, however long; only its later lines are left
// out, so what it decided is never cut off mid-sentence.
func TestNarrateWholeLine(t *testing.T) {
	long := strings.Repeat("word ", 40) + "so I'll rerun it later."
	var out bytes.Buffer
	narrate(strings.NewReader(`{"type":"assistant","message":{"content":[{"type":"text","text":"`+long+`\nsecond"}]}}`), &out)
	if !strings.Contains(out.String(), "so I'll rerun it later.") || strings.Contains(out.String(), "second") {
		t.Errorf("got %q", out.String())
	}
}

// The builder is told the commands that take the bead to a PR, its limits
// and fault step when the sweep sets them, and of a replay only when the bead
// has one, which is the sweep's to run after the build (sdlc-e5w7). The tests
// check commands and which parts the prompt is built from, not its wording,
// so a reword of its prose leaves them green (sdlc-v2y3.53, sdlc-sxwz.2).
func TestBuildPrompt(t *testing.T) {
	prompt := buildPrompt(bead{ID: "e.7"}, "", "", "")
	for _, want := range []string{"sdlc start e.7", "go test -run", "sdlc ship --commit <file> --closes e.7", `bd comments add e.7 "`, "bd defer e.7 --until", faultStep("e.7"),
		// it leaves the full run to CI, whatever the repo's guide says (sdlc-v2lk)
		"tests of the files you change", "Never start make check or a whole test suite, even where the repo's guide says to", "CI runs make check on the PR",
		// it gathers its reads in few turns, by line range not whole files, and trims test output (sdlc-wquq.3)
		"parallel tool calls", "grep -n -A", "sed -n", "grep FAIL",
		// a bead it files for later work waits for its own, or is held when no merge settles it (sdlc-0353)
		"--deps blocked-by:e.7", "discovered-from", "--labels hold", `bd comments add <new bead> "Held: `} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	// the limits are told whole, as limitsPrompt words them (sdlc-ho10)
	limits := limitsPrompt(90, 5)
	if limited := buildPrompt(bead{ID: "e.7"}, "", "", limits); !strings.Contains(limited, limits) || strings.Contains(prompt, limits) {
		t.Errorf("the limits are not told only when set:\n%s", limited)
	}
	if !strings.Contains(limits, "90 minutes") || !strings.Contains(limits, "$5,") {
		t.Errorf("the limits do not name 90 minutes and $5: %q", limits)
	}
	// acceptance with no replay line adds nothing; a replay line names its command
	if plain := buildPrompt(bead{ID: "e.7", Acceptance: "- [ ] recall holds."}, "", "", ""); plain != prompt {
		t.Errorf("a bead with no replay is told of one:\n%s", plain)
	}
	if replayed := buildPrompt(bead{ID: "e.7", Acceptance: "- [ ] recall holds.\nReplay: `make replay`"}, "", "", ""); !strings.Contains(replayed, "`make replay`") {
		t.Errorf("the prompt does not name the bead's replay: %q", replayed)
	}
	// a repo's stated tests name how it runs one test, and Go's -run is not named (sdlc-pyx5.1)
	stated := buildPrompt(bead{ID: "e.7"}, "", "", "", statedTest{"tests/test_*.py", "pytest -q"})
	if !strings.Contains(stated, "`pytest -q` for tests/test_*.py") || strings.Contains(stated, "go test") {
		t.Errorf("the prompt does not run the stated tests alone:\n%s", stated)
	}
}

// The checker is told the commands that read, close or keep open the epic
// and file its gaps; it closes the epic or keeps it open only in step 4, which
// asks whether the epic's work has run (sdlc-qbyb); no builder's log.
func TestCheckPrompt(t *testing.T) {
	p := checkPrompt(bead{ID: "e", Title: "goal"})
	for _, want := range []string{"bd show e", "bd list --parent e", "bd close e", "--parent e", "--labels needs-dk"} {
		if !strings.Contains(p, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	before, step4, _ := strings.Cut(p, "\n4. ")
	for _, want := range []string{"bd close e", `bd comments add e "` + keptPrefix + "<YYYY-MM-DD>: "} {
		if !strings.Contains(step4, want) || strings.Contains(before, want) {
			t.Errorf("%q is not in step 4 alone:\n%s", want, p)
		}
	}
	if strings.Contains(p, ".log") {
		t.Errorf("the prompt names a builder's transcript:\n%s", p)
	}
}

// A builder stopped at the time limit or the silence limit takes the tools it
// started with it: nothing of it goes on editing the checkout (sdlc-0xa,
// sdlc-5cjn).
func TestRunBuilderStopsChildren(t *testing.T) {
	for want, s := range map[string]Sweep{
		"stopped at the time limit":   {Minutes: 0.02},
		"stopped when it went silent": {Minutes: 1, Silence: 1200 * time.Millisecond},
	} {
		t.Run(want, func(t *testing.T) {
			dir := t.TempDir()
			t.Setenv("XDG_STATE_HOME", dir)
			fakeBins(t, dir, map[string]string{"claude": noPlugins + "sleep 300 & echo $! > " + dir + "/pid\nwait"})
			s.status = &progress{}
			fail, _ := s.runBuilder(t.Context(), io.Discard, "", "b", "")
			if !strings.HasPrefix(fail, want) {
				t.Fatalf("got %q", fail)
			}
			raw, err := os.ReadFile(dir + "/pid")
			pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
			if err != nil || pid == 0 {
				t.Fatalf("the builder did not start its child: %v", err)
			}
			t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })
			// a zombie no one reaps cannot run either, so it counts as stopped
			for deadline := time.Now().Add(5 * time.Second); syscall.Kill(pid, 0) == nil; time.Sleep(50 * time.Millisecond) {
				if st, _ := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output(); strings.HasPrefix(strings.TrimSpace(string(st)), "Z") {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("the builder's child %d still runs", pid)
				}
			}
		})
	}
}

// The fix prompt's ship command keeps the PR's title as the shell reads
// it, whatever it holds.
func TestFixPromptQuotesTitle(t *testing.T) {
	title := "fix: dk's `$HOME` stays"
	_, prompt := fixPrompt(pr{Number: 9, Title: title, Branch: "b"}, "")
	_, cmd, _ := strings.Cut(prompt, "push: ")
	cmd, _, _ = strings.Cut(cmd, " < /dev/null")
	got, err := exec.Command("sh", "-c", "printf %s "+strings.TrimPrefix(cmd, "sdlc ship --commit <file> --closes none --title ")).Output()
	if err != nil || string(got) != title {
		t.Errorf("the shell reads %q (%v), want %q", got, err, title)
	}
}

// The builder is told the task the PR's wait calls for: a rebase for a
// conflict, the failed check for failing CI, else the findings.
func TestFixPromptFitsTheWait(t *testing.T) {
	for _, tt := range []struct {
		name, doing, want string
		pr                pr
	}{
		{"conflicts", "rebasing it onto main", "git rebase origin/main", pr{Number: 9, Mergeable: "CONFLICTING", Checks: []check{{Conclusion: "FAILURE"}}}},
		{"CI failing", "fixing its CI", "gh run rerun <run id> --failed", pr{Number: 9, Checks: []check{{Status: "COMPLETED", Conclusion: "FAILURE"}}}},
		{"findings", "answering its review", "/sdlc:findings", pr{Number: 9, Checks: []check{{Status: "COMPLETED", Conclusion: "SUCCESS"}}}},
	} {
		limits := limitsPrompt(90, 5)
		doing, prompt := fixPrompt(tt.pr, limits)
		if doing != tt.doing || !strings.Contains(prompt, tt.want) {
			t.Errorf("%s: got %q and a prompt without %q", tt.name, doing, tt.want)
		}
		if !strings.Contains(prompt, limits) { // the fix runs under the build's limits (sdlc-ho10)
			t.Errorf("%s: the prompt does not name its limits: %q", tt.name, prompt)
		}
		if !strings.Contains(prompt, "tests of the files you change") || !strings.Contains(prompt, "Never start make check or a whole test suite, even where the repo's guide says to: CI runs make check") {
			t.Errorf("%s: the prompt does not leave the full run to CI (sdlc-v2lk): %q", tt.name, prompt)
		}
		if strings.Contains(prompt, "run make check") || strings.Contains(prompt, "Reproduce it with make check") {
			t.Errorf("%s: the prompt runs the full gate, which CI runs (R40): %q", tt.name, prompt)
		}
	}
	// failing CI is reproduced with the repo's stated tests, else Go's -run (sdlc-pyx5.1)
	failing := pr{Number: 9, Checks: []check{{Status: "COMPLETED", Conclusion: "FAILURE"}}}
	if _, prompt := fixPrompt(failing, ""); !strings.Contains(prompt, "go test -run '^TestName$'") {
		t.Errorf("with no stated tests the CI fix does not name go test -run: %q", prompt)
	}
	if _, prompt := fixPrompt(failing, "", statedTest{"tests/test_*.py", "pytest -q"}); !strings.Contains(prompt, "`pytest -q`") || strings.Contains(prompt, "go test") {
		t.Errorf("with stated tests the CI fix does not run them alone: %q", prompt)
	}
}

// statedTests reads the Tests section of a repo's AGENTS.md; a missing file
// or section, or a malformed bullet, reads as no list, so the Go prompt.
func TestStatedTests(t *testing.T) {
	for _, tt := range []struct {
		name, agents string
		want         []statedTest
	}{
		{"no AGENTS.md", "", nil},
		{"no Tests section", "# Rules\n\n- `a/*.py`: `pytest -q`\n", nil},
		{"malformed bullet", "## Tests\n\n- a/*.py: pytest -q\n- `b/*.py`: `uv run`x\n- `c/*.py`: ``\n", nil},
		{"stated", "# Repo\n\n## Tests\n\n- `windmill/tests/test_*.py`: `uv run pytest -q`\n- bad\n- `t/*.ts`: `npx vitest run`\n\n## Next\n\n- `x/*`: `y`\n",
			[]statedTest{{"windmill/tests/test_*.py", "uv run pytest -q"}, {"t/*.ts", "npx vitest run"}}},
	} {
		root := t.TempDir()
		if tt.agents != "" {
			if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte(tt.agents), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		got := statedTests(root)
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: read %v, want %v", tt.name, got, tt.want)
		}
		if tt.want == nil && !strings.Contains(buildPrompt(bead{ID: "e.7"}, "", "", "", got...), "go test -run") {
			t.Errorf("%s: the prompt does not fall back to go test -run", tt.name)
		}
	}
}

// The sweep's lines give a builder's time limit to the second, not as the
// nanoseconds a fractional --minutes leaves.
func TestLimitText(t *testing.T) {
	for in, want := range map[time.Duration]string{97675172834: "1m38s", 90 * time.Minute: "1h30m0s", 300 * time.Millisecond: "300ms"} {
		if got := limitText(in); got != want {
			t.Errorf("limitText(%d) = %q, want %q", in, got, want)
		}
	}
}
