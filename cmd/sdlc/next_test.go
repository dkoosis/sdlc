package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// The engine names the one next step from the epic and its beads, the
// stage it serves and why.
func TestNext(t *testing.T) {
	var (
		goal    = bead{Description: "Goal: x.\n\nNorth Star measure: fewer restatements. Today dk restates."}
		claimed = bead{ID: "e.1", Title: "A", Status: "in_progress"}
		ready   = bead{ID: "e.2", Title: "B", Status: "open"}
		blocked = bead{ID: "e.3", Title: "C", Status: "open"}
		ask     = bead{ID: "e.4", Title: "Where?", Status: "open", Labels: []string{"needs-dk"}}
		sooner  = bead{ID: "e.6", Title: "E", Status: "deferred", DeferUntil: "2026-10-20T00:00:00Z"}
		iced    = bead{ID: "e.7", Title: "F", Status: "deferred"}
		green   = []check{{Status: "COMPLETED", Conclusion: "SUCCESS"}}
		dkPR    = pr{Number: 7, Title: "feat: x", Checks: green, Files: []file{{Path: ".github/workflows/check.yml"}}}
		failing = pr{Number: 8, Title: "feat: x", Checks: []check{{Status: "COMPLETED", Conclusion: "FAILURE"}}}
		running = pr{Number: 8, Title: "feat: x", Checks: []check{{Status: "IN_PROGRESS"}}}
		said    = func(logins ...string) thread {
			var t thread
			t.Path = "cmd/x.go"
			for _, l := range logins {
				var c say
				c.Author.Login = l
				t.Comments.Nodes = append(t.Comments.Nodes, c)
			}
			return t
		}
		answered, unanswered = said("cubic-dev-ai", "dkoosis"), said("cubic-dev-ai")
	)
	rotating(t)
	tests := []struct {
		name   string
		epic   bead
		total  int
		open   []bead
		ready  []bead
		want   string
		serves string
		prs    []pr
		then   string
	}{
		{"no stage, one bead ready", goal, 3, []bead{ready}, []bead{ready}, "start e.2", "build", nil, ""},
		{"goal written, still discover", goal, 0, nil, nil, "break the epic into beads", "plan", nil, ""},
		{"no goal", bead{}, 0, nil, nil, "write the epic's goal", "discover", nil, ""},
		{"no beads", goal, 0, nil, nil, "break the epic into beads", "plan", nil, ""},
		{"finish claimed first", goal, 2, []bead{claimed, ready}, []bead{ready}, "continue e.1", "build", nil, ""},
		{"start ready", goal, 2, []bead{ask, ready}, []bead{ask, ready}, "start e.2", "build", nil, ""},
		{"ask dk", goal, 2, []bead{blocked, ask}, []bead{ask}, "ask dk e.4", "plan", nil, ""},
		{"blocked", goal, 1, []bead{blocked}, nil, "blocked", "build", nil, ""},
		{"blocked and deferred", goal, 2, []bead{blocked, sooner}, nil, "blocked", "build", nil, ""},
		{"all deferred, none dated", goal, 6, []bead{iced}, nil, "its open beads are all deferred: check", "learn", nil, ""},
		{"all deferred, one dated: learn, not wait", goal, 6, []bead{sooner}, nil, "check", "learn", nil, ""},
		{"all closed, no Spec: line", goal, 3, nil, nil, "check the epic against its goal, open its requirements as a PR to SPEC.md for dk when SPEC.md does not hold them yet, then close it", "learn", nil, ""},
		{"a dk PR, then one failing CI: fix it, dk's second", goal, 1, []bead{ready}, []bead{ready}, "fix CI on #8", "build", []pr{dkPR, failing}, "dk reviews and merges #7"},
		{"a dk PR, then one waiting on CI: the bead, dk's second", goal, 1, []bead{ready}, []bead{ready}, "start e.2", "build", []pr{dkPR, running}, "dk reviews and merges #7"},
		{"the claimed bead's PR waits on CI: wait, not continue it", goal, 2, []bead{claimed}, nil, "wait for CI on #8", "build", []pr{{Number: 8, Title: "feat: x", Branch: "e.1-a", Checks: running.Checks}}, ""},
		{"a PR GitHub has not judged, CI running: the bead", goal, 1, []bead{ready}, []bead{ready}, "start e.2", "build", []pr{{Number: 8, Title: "feat: x", Mergeable: "UNKNOWN", Checks: running.Checks}}, ""},
		{"only PRs that wait: dk's merge, as before", goal, 1, []bead{blocked}, nil, "dk reviews and merges #7", "ship", []pr{dkPR, running}, ""},
		{"the bead's own PR waits on dk: ship", goal, 1, []bead{blocked}, nil, "dk reviews and merges #7", "ship", []pr{{Number: 7, Title: "feat: x", Branch: "e.3-c", Checks: green, Files: dkPR.Files}}, ""},
		{"the same bead once its PR is gone: back to build", goal, 1, []bead{blocked}, nil, "blocked", "build", nil, ""},
		{"only PRs that wait, CI first: wait, dk's second", goal, 1, []bead{blocked}, nil, "wait for CI on #8", "build", []pr{running, dkPR}, "dk reviews and merges #7"},
		{"a green PR whose findings all have replies: merge", goal, 1, []bead{blocked}, nil, "merge #9", "ship", []pr{{Number: 9, Title: "feat: x", Checks: green, Threads: []thread{answered}}}, ""},
		{"a green PR with a finding unanswered: answer it", goal, 1, []bead{blocked}, nil, "answer the findings on #9", "test", []pr{{Number: 9, Title: "feat: x", Checks: green, Threads: []thread{answered, unanswered}}}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := state{epic: tt.epic, total: tt.total, open: tt.open, ready: tt.ready, prs: tt.prs}
			got, then := nextStep(s, true, work{branch: "main"})
			if !strings.Contains(got.do, tt.want) || got.stage != tt.serves || got.why == "" {
				t.Errorf("next = %+v, want it to contain %q, serve %s and say why", got, tt.want, tt.serves)
			}
			if !strings.HasPrefix(then.do, tt.then) || (tt.then == "") != (then.do == "") {
				t.Errorf("then = %+v, want %q", then, tt.then)
			}
		})
	}
}

// A question in the epic's newest comment does not steer the step: the
// engine reads no words in comments (SPEC.md R24), so the report names the
// step it names with no comment.
func TestScenarioNextIgnoresQuestion(t *testing.T) {
	w := newWorld(t)
	epic, bead := w.epic()
	before, err := w.sdlc("")
	must(t, err)
	w.bd("comments", "add", epic, "handoff:\nwhere: PR 9 is open. Should the rule go?")
	after, err := w.sdlc("")
	must(t, err)
	want := "▶ build · nothing in progress, " + bead + " is ready  →  start " + bead
	if !strings.Contains(before, want) || !strings.Contains(after, want) {
		t.Errorf("want %q with and without the question; got\n%s\nthen\n%s", want, before, after)
	}
}

// With a PR open that dk reviews and a bead ready, the report's Next is
// the bead, and dk's PR is the step after it (sdlc-8okz.1, R38).
func TestScenarioNextPassesDKsPR(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.write("gh/pr-list-open", `[{"number":7,"title":"docs: x","headRefName":"docs","baseRefName":"main","statusCheckRollup":`+green+`,"files":[{"path":"CLAUDE.md","additions":2}]}]`)
	got, err := w.sdlc("")
	must(t, err)
	want := "▶ build · nothing in progress, " + bead + " is ready  →  start " + bead
	if i := strings.Index(got, want); i < 0 || !strings.Contains(got[i:], "\n▶ ship · #7 is green  →  dk reviews and merges #7") {
		t.Errorf("want %q, then dk's PR; got\n%s", want, got)
	}
}

// An epic's beads count as merged when closed, in review when open with
// an open PR, and to build when open with none.
func TestCounts(t *testing.T) {
	open := []bead{{ID: "e.2"}, {ID: "e.3"}, {ID: "e.4"}}
	s := state{total: 4, open: open, prs: []pr{{Number: 9, Branch: "e.2-a"}, {Number: 10, Title: "feat: x (e.4)"}}}
	if m, r, b := s.counts(); m != 1 || r != 2 || b != 1 {
		t.Errorf("counts = %d merged, %d in review, %d to build; want 1, 2, 1", m, r, b)
	}
}

// Every sdlc skill a step names has its folder under skills/, so the banner
// never points at a recipe that is not there. A skill from another plugin
// is named by its plugin and not checked here.
func TestStepSkillsExist(t *testing.T) {
	src, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	named := regexp.MustCompile(`skill: "([^"]*)"`)
	n := 0
	for _, f := range src {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range named.FindAllStringSubmatch(string(data), -1) {
			n++
			plugin, name, ok := strings.Cut(m[1], ":")
			if !ok {
				t.Errorf("%s names skill %q without its plugin", f, m[1])
				continue
			}
			if plugin != "sdlc" {
				continue
			}
			if _, err := os.Stat(filepath.Join("..", "..", "skills", name, "SKILL.md")); err != nil {
				t.Errorf("%s names skill %q, but skills/%s/SKILL.md is missing", f, m[1], name)
			}
		}
	}
	if n == 0 {
		t.Error("no step names a skill")
	}
}

// While the last check.yml run on main failed, or a scheduled workflow's, a run a newer one cancelled
// passed over, the banner's next step is to fix main, naming the job that failed, ahead of the checkout's own; when gh
// cannot say, the step is what it was (epic sdlc-gtj, R31; NFR-6).
func TestMainRed(t *testing.T) {
	s := state{epic: bead{Description: "Goal: x."}, total: 1, open: []bead{{ID: "b-1", Title: "x"}}, ready: []bead{{ID: "b-1", Title: "x"}}}
	w := work{branch: "b-1-x", changed: 2}
	before, _ := nextStep(s, true, w)
	bin := t.TempDir()
	fakeBins(t, bin, map[string]string{"gh": `case "$1 $2" in
"run list") echo '[{"databaseId":42,"conclusion":"cancelled"},{"databaseId":41,"conclusion":"failure"}]';;
"run view") [ "$3" = 41 ] && echo '{"jobs":[{"name":"lint","conclusion":"success"},{"name":"test","conclusion":"failure"}]}';;
esac`})
	s.red = mainRed(t.Context())
	if got, _ := nextStep(s, true, w); got.do != "fix main: test fails" {
		t.Errorf("main red: got %+v", got)
	}
	// another repo's scheduled audit.yml counts as check.yml does; a workflow on push alone does not
	repo := t.TempDir()
	for name, body := range map[string]string{"audit.yml": "on:\n  schedule:\n    - cron: '0 6 * * *'\n", "pr.yml": "on:\n  pull_request:\n"} {
		must(t, os.MkdirAll(repo+"/.github/workflows", 0o755))
		must(t, os.WriteFile(repo+"/.github/workflows/"+name, []byte(body), 0o644))
	}
	must(t, exec.Command("git", "init", "-q", repo).Run())
	wd, _ := os.Getwd()
	t.Chdir(repo)
	// each gh call takes 0.4s and the wait is 1s: three calls fit only if each workflow has its own
	wait := sourceWait
	sourceWait = time.Second
	t.Cleanup(func() { sourceWait = wait })
	fakeBin(t, bin, "gh", `sleep 0.4
case "$1 $2 $3 $4" in
"run list --workflow check.yml") echo '[{"databaseId":41,"conclusion":"success"}]';;
"run list --workflow audit.yml") echo '[{"databaseId":43,"conclusion":"failure"}]';;
"run list --workflow pr.yml") echo '[{"databaseId":44,"conclusion":"failure"}]';;
"run view 43 --json") echo '{"jobs":[{"name":"audit","conclusion":"failure"}]}';;
esac`)
	s.red = mainRed(t.Context())
	if got, _ := nextStep(s, true, w); got.do != "fix main: audit fails" {
		t.Errorf("scheduled audit red: got %+v", got)
	}
	t.Chdir(wd)
	for name, gh := range map[string]string{"gh fails": "exit 1", "main green": `echo '[{"databaseId":41,"conclusion":"success"}]'`, "no run": `echo '[]'`} {
		fakeBin(t, bin, "gh", gh)
		s.red = mainRed(t.Context())
		if got, _ := nextStep(s, true, w); got != before {
			t.Errorf("%s: got %+v, want %+v", name, got, before)
		}
	}
}

// With no epic open, the step is to pick the next goal. Past 9,000 lines of
// Go code it also says the code is worth a look, and opens no epic to cut it
// (R42).
func TestStarStep(t *testing.T) {
	if got := starStep(9400).do; got != "9400 lines of Go code, past 9000: look at whether the code is still straightforward and well organized, and pick the next goal" {
		t.Errorf("past 9000: %q", got)
	}
	if got := starStep(9000).do; got != "9000 lines of Go code: pick the next goal" {
		t.Errorf("at 9000: %q", got)
	}
	if got := starStep(0).do; got != "pick the next goal" {
		t.Errorf("unread: %q", got)
	}
}

// A repo with no North Star is told to draft one; once the draft bead is
// open, the step asks dk, loudly, even with an epic open.
func TestDraftStep(t *testing.T) {
	w := work{branch: "main"}
	got, _ := nextStep(state{noStar: true}, false, w)
	if !strings.HasPrefix(got.do, "North Star is missing: draft one with /sdlc:north-star") || got.skill != "sdlc:north-star" {
		t.Errorf("no North Star: %+v", got)
	}
	d := bead{ID: "x-1", Title: draftTitle, Labels: []string{"needs-dk"}}
	got, _ = nextStep(state{draft: &d}, true, w)
	if want := "North Star is a DRAFT awaiting dk: ask dk x-1: " + draftTitle; got.do != want {
		t.Errorf("draft open: %q", got.do)
	}
	e := state{epic: bead{Description: "goal"}, total: 1, open: []bead{{ID: "x-2"}}, ready: []bead{{ID: "x-2"}}, draft: &d}
	if got, _ = nextStep(e, true, w); !strings.HasPrefix(got.do, "North Star is a DRAFT") {
		t.Errorf("buildable bead hides the draft: %q", got.do)
	}
	if got, _ = nextStep(state{}, false, w); strings.Contains(got.do, "North Star") {
		t.Errorf("North Star present: %q", got.do)
	}
}
