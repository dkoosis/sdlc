package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A result with no cost gives the time alone, not $0.00, and costs 0.
func TestNarrateUnknownCost(t *testing.T) {
	if got, _, cost := narrate(strings.NewReader(`{"type":"result","duration_ms":61000,"total_cost_usd":null}`), io.Discard); got != " (0s)" || cost != 0 {
		t.Errorf("got %q %v", got, cost)
	}
}

// The time is how long the builder ran, not the last turn's duration_ms: a
// builder woken by a background task ends with a short turn.
func TestNarrateWholeTime(t *testing.T) {
	pr, pw := io.Pipe()
	go func() {
		_, _ = io.WriteString(pw, `{"type":"result","duration_ms":900000,"total_cost_usd":1}`+"\n")
		time.Sleep(1100 * time.Millisecond)
		_, _ = io.WriteString(pw, `{"type":"result","duration_ms":5,"total_cost_usd":2.5}`+"\n")
		_ = pw.Close()
	}()
	if got, _, cost := narrate(pr, io.Discard); (got != " (1s, $2.50)" && got != " (2s, $2.50)") || cost != 2.5 { // 2s on a loaded machine
		t.Errorf("got %q %v, want the elapsed 1s and the last cost", got, cost)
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

// The builder is told the commands that take the bead to a PR, and of a
// replay only when the bead has one, which is the sweep's to run after the
// build (sdlc-e5w7). The tests check commands, not the prompt's wording, so a
// reword of its prose leaves them green (sdlc-v2y3.53).
func TestBuildPrompt(t *testing.T) {
	prompt := buildPrompt(bead{ID: "e.7"}, "", "", "")
	for _, want := range []string{"sdlc start e.7", "go test -run", "sdlc ship --commit <file> --closes e.7", `bd comments add e.7 "`, "checked at <the source you read>", "unchecked:", "the reason that something does not exist follows step 4",
		// it gathers its reads in few turns, by lines not whole files, and trims test output (sdlc-wquq.3)
		"Before you edit, gather what the bead needs in as few turns as you can", "parallel tool calls", "grep -n -A or sed -n", "rather than a whole file with cat", "tail, grep FAIL"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	if strings.Contains(prompt, "replay") {
		t.Errorf("a bead with no replay is told of one: %q", prompt)
	}
	// it is told its limits are a backstop for the whole work, and a fault in
	// its tools is reported on the bead and in its last words, apart from
	// step 4's decision for dk (sdlc-ho10)
	limited := buildPrompt(bead{ID: "e.7"}, "", "", limitsPrompt(90, 5))
	for _, want := range []string{"stops at 90 minutes or $5,", "Use the time and money the acceptance criteria need", "commit what you have and say in your last message what is left",
		"a missing file, a credential that fails, a tool that fails without saying so", `in a comment on the bead (bd comments add e.7 "…") and in your last message`, "not step 4's decision for dk"} {
		if !strings.Contains(limited, want) {
			t.Errorf("the prompt lacks %q:\n%s", want, limited)
		}
	}
	replayed := buildPrompt(bead{ID: "e.7", Acceptance: "- [ ] recall holds.\nReplay: `make replay`"}, "", "", "")
	if !strings.Contains(replayed, "Its replay, `make replay`, is not yours to run: after you ship, the sweep runs it on the PR") {
		t.Errorf("the prompt does not leave the bead's replay to the sweep: %q", replayed)
	}
}

// The checker is told the commands that read, close or keep open the epic
// and file its gaps; step 4 asks whether the epic's work has run before it
// closes the epic (sdlc-qbyb); no builder's log.
func TestCheckPrompt(t *testing.T) {
	p := checkPrompt(bead{ID: "e", Title: "goal"})
	for _, want := range []string{"bd show e", "bd list --parent e", "bd close e", "--parent e", "--labels needs-dk"} {
		if !strings.Contains(p, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	_, step4, _ := strings.Cut(p, "\n4. ")
	if want := `bd comments add e "` + keptPrefix + "<YYYY-MM-DD>: "; !strings.Contains(step4, want) {
		t.Errorf("step 4 lacks %q:\n%s", want, step4)
	}
	if ran, closes := strings.Index(step4, "If it has run"), strings.Index(step4, "bd close e"); ran < 0 || closes < ran {
		t.Errorf("step 4 closes the epic before it asks whether its work has run:\n%s", step4)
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
		if strings.Contains(prompt, "run make check") || strings.Contains(prompt, "Reproduce it with make check") {
			t.Errorf("%s: the prompt runs the full gate, which sdlc ship runs (R40): %q", tt.name, prompt)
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
