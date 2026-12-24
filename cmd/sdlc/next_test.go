package main

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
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
		held    = bead{ID: "e", Description: goal.Description, Labels: []string{"hold"}}
		under   = bead{ID: "e.2", Parent: "e", Title: "B", Status: "open"}
		later   = bead{ID: "e.6", Parent: "e", Title: "E", Status: "deferred", DeferUntil: "2026-10-20T00:00:00Z"}
		green   = []check{{Status: "COMPLETED", Conclusion: "SUCCESS"}}
		gatePR  = pr{Number: 7, Title: "feat: x", Checks: green, Files: []file{{Path: ".github/workflows/check.yml"}}}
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
		star   *lastReadings // no epic open, and the last health run's readings
	}{
		{"no stage, one bead ready", goal, 3, []bead{ready}, []bead{ready}, "start e.2", "build", nil, nil},
		{"goal written, still discover", goal, 0, nil, nil, "break the epic into beads", "plan", nil, nil},
		{"no goal", bead{}, 0, nil, nil, "write the epic's goal", "discover", nil, nil},
		{"no beads", goal, 0, nil, nil, "break the epic into beads", "plan", nil, nil},
		{"finish claimed first", goal, 2, []bead{claimed, ready}, []bead{ready}, "continue e.1", "build", nil, nil},
		{"start ready", goal, 2, []bead{ask, ready}, []bead{ask, ready}, "start e.2", "build", nil, nil},
		{"an epic labelled hold: lift it once dk answers, start none of its beads", held, 1, []bead{under}, []bead{under}, "e.2 is held: e is labelled hold, no other bead can start  →  once dk closes the needs-dk question under e, remove its hold label: bd label remove e hold", "plan", nil, nil},
		{"an epic labelled hold, its bead deferred: the deferral's step comes first", held, 2, []bead{later}, nil, "e.6 until 2026-10-20", "learn", nil, nil},
		{"ask dk", goal, 2, []bead{blocked, ask}, []bead{ask}, "ask dk e.4", "plan", nil, nil},
		{"blocked", goal, 1, []bead{blocked}, nil, "blocked", "build", nil, nil},
		{"blocked and deferred", goal, 2, []bead{blocked, sooner}, nil, "blocked", "build", nil, nil},
		{"all deferred, none dated", goal, 6, []bead{iced}, nil, "its open beads are all deferred: check", "learn", nil, nil},
		{"all deferred, one dated: learn, not wait", goal, 6, []bead{sooner}, nil, "e.6 until 2026-10-20", "learn", nil, nil},
		{"all closed, no Spec: line", goal, 3, nil, nil, "check the epic against its goal, open its requirements as a PR to SPEC.md for dk when SPEC.md does not hold them yet, then close it", "learn", nil, nil},
		{"the claimed bead's PR waits on CI: wait, not continue it", goal, 2, []bead{claimed}, nil, "wait for CI on #8", "build", []pr{{Number: 8, Title: "feat: x", Branch: "e.1-a", Checks: running.Checks}}, nil},
		{"a PR GitHub has not judged, CI running: the bead", goal, 1, []bead{ready}, []bead{ready}, "start e.2", "build", []pr{{Number: 8, Title: "feat: x", Mergeable: "UNKNOWN", Checks: running.Checks}}, nil},
		{"a green PR that changes the CI workflow: merge it", goal, 1, []bead{blocked}, nil, "merge #7", "ship", []pr{gatePR}, nil},
		{"a green PR that changes the CI workflow, then one failing CI: merge it first", goal, 1, []bead{ready}, []bead{ready}, "merge #7", "ship", []pr{gatePR, failing}, nil},
		{"the same bead once its PR is gone: back to build", goal, 1, []bead{blocked}, nil, "blocked", "build", nil, nil},
		{"a green PR whose findings all have replies: merge", goal, 1, []bead{blocked}, nil, "merge #9", "ship", []pr{{Number: 9, Title: "feat: x", Checks: green, Threads: []thread{answered}}}, nil},
		{"a green PR with a finding unanswered: answer it", goal, 1, []bead{blocked}, nil, "answer the findings on #9", "test", []pr{{Number: 9, Title: "feat: x", Checks: green, Threads: []thread{answered, unanswered}}}, nil},
		{"no epic, a worst measure: write the epic against it", bead{}, 0, nil, nil, "no epic is open; worst measure: lands as meant (%), 5491 to 12244  →  write the epic against it (/sdlc:epic)", "plan", nil, &lastReadings{worst: "lands as meant (%)", then: "5491", now: "12244"}},
		{"no epic, no readings: give the repo the target", bead{}, 0, nil, nil, "no epic is open; no North Star readings  →  give the repo make northstar-readings", "plan", nil, &lastReadings{none: true}},
		{"no epic, every reading holds: pick the next goal", bead{}, 0, nil, nil, "no epic is open; every reading holds  →  pick the next goal", "plan", nil, &lastReadings{held: true}},
		{"no epic, nothing to compare yet: pick the next goal", bead{}, 0, nil, nil, "no epic is open  →  pick the next goal", "plan", nil, &lastReadings{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := state{epic: tt.epic, total: tt.total, open: tt.open, ready: tt.ready, prs: tt.prs}
			if tt.star != nil {
				s.star = *tt.star
			}
			got := nextStep(s, tt.star == nil, work{branch: "main"})
			if !strings.Contains(got.why+"  →  "+got.do, tt.want) || got.stage != tt.serves || got.why == "" {
				t.Errorf("next = %+v, want it to contain %q, serve %s and say why", got, tt.want, tt.serves)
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

// In a repo, the step names the oldest bet past its date, then the oldest
// stalled bead, before any ready bead, whether or not either is in an epic;
// never a bead blocked on a question for dk, or one under a deferred
// parent (R102, sdlc-jg91.5, sdlc-yq5p). A stalled
// bead whose PR merged is owed a close, not a resumption (sdlc-e2rp).
// The deferred-parent case is the one #1029 missed (R33).
func TestScenarioStepNamesDue(t *testing.T) {
	w := newWorld(t)
	_, ready := w.epic()
	now := time.Now()
	md := func(d int) string { return now.AddDate(0, 0, d).Format("01-02") }
	step := func() string {
		t.Helper()
		out, err := w.sdlc("")
		must(t, err)
		for l := range strings.Lines(out) {
			if strings.HasPrefix(l, "▶") {
				return strings.TrimSpace(l)
			}
		}
		t.Fatalf("no step in\n%s", out)
		return ""
	}
	// a bead a session started outside any epic, its branch last touched 4 days ago
	stalled := w.bd("create", "delegate line", "--silent")
	w.bd("update", stalled, "--status", "in_progress", "--assignee", "dk")
	w.git("switch", "-q", "-c", stalled+"-work")
	env := w.env
	w.env = append(slices.Clone(env), "GIT_COMMITTER_DATE="+now.AddDate(0, 0, -4).Format(time.RFC3339))
	w.git("commit", "-q", "--allow-empty", "-m", "work")
	w.env = env
	w.git("switch", "-q", "main")
	if got, want := step(), "▶ build · "+stalled+" stalled since "+md(-4)+", no PR  →  resume it, or defer it with a date and a one-line reason"; got != want {
		t.Errorf("a stalled bead outside any epic and a ready epic bead:\ngot  %s\nwant %s", got, want)
	}
	// its PR merged after that work, so it is owed a close, not a resumption (sdlc-e2rp)
	w.write("gh/merged-named", `[{"data":{"search":{"nodes":[{"number":12,"title":"feat: x","headRefName":"`+stalled+`-work","body":"Closes: `+stalled+`","url":"https://github.com/o/app/pull/12","mergedAt":"`+now.AddDate(0, 0, -3).Format(time.RFC3339)+`"}]}}}]`)
	if got, want := step(), "▶ build · "+stalled+"'s work merged in app#12 on "+md(-3)+", bead still open  →  close it, or say what is left"; got != want {
		t.Errorf("a stalled bead whose PR merged:\ngot  %s\nwant %s", got, want)
	}
	must(t, os.Remove(filepath.Join(w.dir, "gh", "merged-named")))
	// blocked on a question for dk, it is not the step: the ready bead is
	question := w.bd("create", "which line ships?", "-l", "needs-dk", "--silent")
	w.bd("dep", "add", stalled, question)
	if got := step(); !strings.HasPrefix(got, "▶ build · nothing in progress, "+ready+" is ready") {
		t.Errorf("a stalled bead blocked on a needs-dk bead is the step: %s", got)
	}
	w.bd("close", question)
	// nor with a question for dk filed under it
	child := w.bd("create", "is the line still wanted?", "-l", "needs-dk", "--parent", stalled, "--silent")
	if got := step(); !strings.HasPrefix(got, "▶ build · nothing in progress, "+ready+" is ready") {
		t.Errorf("a stalled bead with an open needs-dk child is the step: %s", got)
	}
	w.bd("close", child)
	// nor under a deferred parent, which parks it as the sweep does (sdlc-algy)
	parent := w.bd("create", "delegation", "--silent")
	w.bd("update", stalled, "--parent", parent)
	w.bd("defer", parent, "--until", now.AddDate(0, 0, 7).Format(time.DateOnly))
	if got := step(); !strings.HasPrefix(got, "▶ build · nothing in progress, "+ready+" is ready") {
		t.Errorf("a stalled bead under a deferred parent is the step: %s", got)
	}
	w.bd("update", stalled, "--parent", "")
	// a bet past its date comes before the stalled bead, but not while another session's live claim holds it
	bet := w.bd("create", "saves rise with the reminder", "-l", "bet", "--defer", now.AddDate(0, 0, -1).Format(time.DateOnly), "--silent",
		"--metadata", `{"replay":"echo 1","baseline":"0 (12-01)","expected":"1"}`)
	betStep := "▶ learn · " + bet + "'s bet was due " + md(-1) + "  →  read its bet and do what the verdict says"
	w.must(w.work, "env", "BEADS_ACTOR=other-session", "bd", "update", bet, "--claim")
	if got := step(); strings.HasPrefix(got, "▶ learn · "+bet) {
		t.Errorf("a bet another session holds is the step: %s", got)
	}
	w.bd("update", bet, "--status", "open", "--assignee", "", "--force")
	if got := step(); got != betStep {
		t.Errorf("a past-due bet and a stalled bead:\ngot  %s\nwant %s", got, betStep)
	}
	// the sweep takes the same beads first, one builder at a time; an older
	// bet a session holds with no live lease, as one waiting on dk does, it passes over
	held := w.bd("create", "an older bet", "-l", "bet", "--defer", now.AddDate(0, 0, -2).Format(time.DateOnly), "--silent",
		"--metadata", `{"replay":"echo 1","baseline":"0 (12-01)","expected":"1"}`)
	w.bd("update", held, "--status", "in_progress", "--assignee", "other-session")
	w.script("claude", noPlugins+`sed -n 's/^Build bead \([^ ]*\).*/\1/p' >> "$WORLD/built"`)
	if got, err := w.sdlc("", "sweep", "--builders", "1"); err != nil {
		t.Fatalf("the sweep failed: %v\n%s", err, got)
	}
	if b, _ := os.ReadFile(w.dir + "/built"); !strings.HasPrefix(string(b), bet+"\n"+stalled+"\n") || strings.Contains(string(b), held) {
		t.Errorf("the sweep built %q, want %s then %s first, and not %s", b, bet, stalled, held)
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
		// it only refuses: a question for dk is a needs-dk bead
		if strings.Contains(string(data), "mnemd:decision") {
			t.Errorf("%s sends an agent to mnemd:decision", f)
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
	must(t, filepath.WalkDir(filepath.Join("..", "..", "skills"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err == nil && strings.Contains(string(data), "mnemd:decision") {
			t.Errorf("%s sends an agent to mnemd:decision", path)
		}
		return err
	}))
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
	before := nextStep(s, true, w)
	bin := t.TempDir()
	fakeBins(t, bin, map[string]string{"gh": `case "$1 $2" in
"run list") echo '[{"databaseId":42,"conclusion":"cancelled"},{"databaseId":41,"conclusion":"failure"}]';;
"run view") [ "$3" = 41 ] && echo '{"jobs":[{"name":"lint","conclusion":"success"},{"name":"test","conclusion":"failure"}]}';;
esac`})
	s.red = mainRed(t.Context())
	if got := nextStep(s, true, w); got.do != "fix main: test fails" {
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
	// the wait is 2s: check.yml's list takes 1.5s and audit.yml's two calls 0.3s each, so a wait
	// shared by the workflows runs out (2.1s) and a wait per workflow has 1.4s to spare
	wait := sourceWait
	sourceWait = 2 * time.Second
	t.Cleanup(func() { sourceWait = wait })
	fakeBin(t, bin, "gh", `case "$1 $2 $3 $4" in
"run list --workflow check.yml") sleep 1.5; echo '[{"databaseId":41,"conclusion":"success"}]';;
"run list --workflow audit.yml") sleep 0.3; echo '[{"databaseId":43,"conclusion":"failure"}]';;
"run list --workflow pr.yml") echo '[{"databaseId":44,"conclusion":"failure"}]';;
"run view 43 --json") sleep 0.3; echo '{"jobs":[{"name":"audit","conclusion":"failure"}]}';;
esac`)
	s.red = mainRed(t.Context())
	if got := nextStep(s, true, w); got.do != "fix main: audit fails" {
		t.Errorf("scheduled audit red: got %+v", got)
	}
	t.Chdir(wd)
	for name, gh := range map[string]string{"gh fails": "exit 1", "main green": `echo '[{"databaseId":41,"conclusion":"success"}]'`, "no run": `echo '[]'`} {
		fakeBin(t, bin, "gh", gh)
		s.red = mainRed(t.Context())
		if got := nextStep(s, true, w); got != before {
			t.Errorf("%s: got %+v, want %+v", name, got, before)
		}
	}
}

// A repo with no North Star is told to draft one; once the draft bead is
// open, the step asks dk, loudly, even with an epic open.
func TestDraftStep(t *testing.T) {
	w := work{branch: "main"}
	got := nextStep(state{noStar: true}, false, w)
	if !strings.HasPrefix(got.do, "North Star is missing: draft one with /sdlc:north-star") || got.skill != "sdlc:north-star" {
		t.Errorf("no North Star: %+v", got)
	}
	d := bead{ID: "x-1", Title: draftTitle, Labels: []string{"needs-dk"}}
	got = nextStep(state{draft: &d}, true, w)
	if want := "North Star is a DRAFT awaiting dk: ask dk x-1: " + draftTitle; got.do != want {
		t.Errorf("draft open: %q", got.do)
	}
	e := state{epic: bead{Description: "goal"}, total: 1, open: []bead{{ID: "x-2"}}, ready: []bead{{ID: "x-2"}}, draft: &d}
	if got = nextStep(e, true, w); !strings.HasPrefix(got.do, "North Star is a DRAFT") {
		t.Errorf("buildable bead hides the draft: %q", got.do)
	}
	if got = nextStep(state{}, false, w); strings.Contains(got.do, "North Star") {
		t.Errorf("North Star present: %q", got.do)
	}
}
