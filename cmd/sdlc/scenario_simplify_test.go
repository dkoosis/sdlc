package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Before make check, ship runs the simplify skill in cut mode on opus over
// a branch that adds 25 code lines or more, commits its cuts and says what
// it cut in the Pre-push review section; a run that fails leaves the branch
// as it was, and a make check that fails on the cuts drops them (R89).
func TestScenarioShipSimplifies(t *testing.T) {
	// cutWorld is a branch adding a helper over lines code lines, a make check
	// that check runs, and a claude whose cut mode does what cut says.
	cutWorld := func(t *testing.T, lines int, check, cut string) *world {
		t.Helper()
		w := newWorld(t)
		w.env = append(w.env, "SDLC_SIMPLIFY=on")
		w.write("work/Makefile", "check:\n\t@"+check+"\n")
		w.git("add", "-A")
		w.git("commit", "-q", "-m", "make")
		w.git("push", "-q", "origin", "main")
		w.git("switch", "-q", "-c", "slim")
		w.write("work/cmd/x.go", "package main\n\nfunc keep() int { return helper() }\n\nfunc helper() int {\n"+strings.Repeat("\t_ = 0\n", lines-7)+"\treturn 1\n}\n")
		w.git("add", "-A")
		w.git("commit", "-q", "-m", "slim")
		w.write("gh/pr-view-slim", strings.Replace(pull(9, ""), "{", `{"headRefOid":"`+w.git("rev-parse", "HEAD")+`",`, 1))
		w.script("claude", noPlugins+`in=$(cat)
case "$in" in
*"cut mode"*)
	printf '%s\n' "$*" >> "$WORLD/simplify-argv"
	`+cut+`
	echo '{"type":"result","duration_ms":1000,"total_cost_usd":0.41,"result":"done"}';;
*) echo '{"type":"result","duration_ms":1000,"total_cost_usd":0.1,"result":"{\"findings\":0}"}';;
esac`)
		return w
	}
	const helperless = `printf 'package main\n\nfunc keep() int { return 1 }\n' > cmd/x.go`
	body := func(w *world) string { b, _ := os.ReadFile(w.dir + "/gh/body"); return string(b) }
	t.Run("a branch adding 40 code lines is cut and committed before make check", func(t *testing.T) {
		w := cutWorld(t, 40, "true", helperless)
		got, err := w.sdlc("Ships slim.\n", "ship", "--closes", "none", "--title", "feat: ship slims")
		if err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		if subj := w.git("log", "-1", "--format=%s"); subj != "refactor: simplify cuts 37 added lines" {
			t.Errorf("head commit %q, want the simplify commit\n%s", subj, got)
		}
		if b := body(w); !strings.Contains(b, "## Pre-push review\n") || !strings.Contains(b, "\nsimplify opus, $0.41: cut 37 of 40 added lines\n") {
			t.Errorf("the Pre-push review section lacks the simplify line:\n%s", b)
		}
		if !regexp.MustCompile(`(?m)^simplify: \$0\.41 \S+, opus: cut 37 lines$`).MatchString(got) {
			t.Errorf("no closing line gives the run's cost:\n%s", got)
		}
		if argv, _ := os.ReadFile(w.dir + "/simplify-argv"); !strings.Contains(string(argv), "--model opus") || !strings.Contains(string(argv), "--max-budget-usd 1.00") {
			t.Errorf("the simplify claude is not opus capped at $1: %s", argv)
		}
		if w.must(w.dir, "git", "--git-dir=origin.git", "rev-parse", "slim") != w.git("rev-parse", "HEAD") {
			t.Error("the pushed branch lacks the simplify commit")
		}
	})
	t.Run("a branch adding 10 code lines gets no run", func(t *testing.T) {
		w := cutWorld(t, 10, "true", helperless)
		head := w.git("rev-parse", "HEAD")
		if got, err := w.sdlc("Ships slim.\n", "ship", "--closes", "none", "--title", "feat: ship slims"); err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		if _, err := os.Stat(w.dir + "/simplify-argv"); err == nil || w.git("rev-parse", "HEAD") != head {
			t.Error("simplify ran on a branch adding 10 code lines")
		}
		if b := body(w); !strings.Contains(b, "\nsimplify opus: not run: the branch adds 10 code lines, under 25\n") {
			t.Errorf("the section does not say simplify did not run:\n%s", b)
		}
	})
	t.Run("a make check that fails on the cuts drops them", func(t *testing.T) {
		w := cutWorld(t, 40, "grep -q helper cmd/x.go", helperless)
		head := w.git("rev-parse", "HEAD")
		got, err := w.sdlc("Ships slim.\n", "ship", "--closes", "none", "--title", "feat: ship slims")
		if err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		if w.git("rev-parse", "HEAD") != head || !strings.Contains(got, "they are dropped and make check runs again") {
			t.Errorf("the simplify commit stands after make check failed on it:\n%s", got)
		}
		if b := body(w); !strings.Contains(b, "\nsimplify opus, $0.41: cut 0 of 40 added lines; cuts dropped, make check failed on them\n") {
			t.Errorf("the section lacks the cuts-dropped line:\n%s", b)
		}
	})
	// make check would read the edit and the push would not send it
	for _, c := range []struct{ name, file, says string }{
		{"a file the cut left alone", "notes.txt", "not shipped: tracked files changed since this ship began"},
		{"a file the cut changed", "cmd/x.go", "then git reset --keep "},
	} {
		t.Run("an edit made while ship runs is kept and stops the ship when a cut is dropped: "+c.name, func(t *testing.T) {
			w := cutWorld(t, 40, "echo mine >> "+c.file+"; grep -q helper cmd/x.go", helperless)
			w.write("work/notes.txt", "old\n")
			w.git("add", "notes.txt")
			w.git("commit", "-q", "-m", "notes")
			got, err := w.sdlc("Ships slim.\n", "ship", "--closes", "none", "--title", "feat: ship slims")
			if err == nil || !strings.Contains(got, c.says) {
				t.Errorf("want %q, got %v\n%s", c.says, err, got)
			}
			if b, _ := os.ReadFile(w.work + "/" + c.file); !strings.HasSuffix(string(b), "mine\n") {
				t.Errorf("the edit is gone: %q", b)
			}
			if _, err := w.run(w.dir, "", "git", "--git-dir=origin.git", "rev-parse", "--verify", "-q", "slim"); err == nil {
				t.Error("the branch was pushed")
			}
		})
	}
	t.Run("a ship with --no-check runs no cut", func(t *testing.T) {
		w := cutWorld(t, 40, "true", helperless)
		head := w.git("rev-parse", "HEAD")
		if got, err := w.sdlc("Ships slim.\n", "ship", "--no-check", "--closes", "none", "--title", "feat: ship slims"); err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		if _, err := os.Stat(w.dir + "/simplify-argv"); err == nil || w.git("rev-parse", "HEAD") != head {
			t.Error("simplify cut a branch that no make check verifies")
		}
		if b := body(w); !strings.Contains(b, "\nsimplify opus: not run: --no-check skips the make check a cut needs\n") {
			t.Errorf("the section does not say why simplify did not run:\n%s", b)
		}
	})
	t.Run("a ship that leaves make check to CI runs no cut", func(t *testing.T) {
		w := cutWorld(t, 40, "true", helperless)
		w.env = append(w.env, "SDLC_HEADLESS=1")
		w.write("work/.github/workflows/check.yml", "on: [push, pull_request]\njobs:\n  check:\n    steps:\n      - run: make check\n")
		w.git("add", "-A")
		w.git("commit", "-q", "-m", "ci")
		head := w.git("rev-parse", "HEAD")
		if got, err := w.sdlc("Ships slim.\n", "ship", "--closes", "none", "--title", "feat: ship slims"); err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		if _, err := os.Stat(w.dir + "/simplify-argv"); err == nil || w.git("rev-parse", "HEAD") != head {
			t.Error("simplify cut a branch whose make check is CI's")
		}
		if b := body(w); !strings.Contains(b, "\nsimplify opus: not run: make check is left to CI, and a cut needs it\n") {
			t.Errorf("the section does not say why simplify did not run:\n%s", b)
		}
	})
	t.Run("a cut that no make check ran on is dropped", func(t *testing.T) {
		w := cutWorld(t, 40, "true", helperless)
		w.git("rm", "-q", "Makefile")
		w.git("commit", "-q", "-m", "no make")
		head := w.git("rev-parse", "HEAD")
		got, err := w.sdlc("Ships slim.\n", "ship", "--closes", "none", "--title", "feat: ship slims")
		if err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		if w.git("rev-parse", "HEAD") != head {
			t.Errorf("a cut no make check verified was pushed:\n%s", got)
		}
		if b := body(w); !strings.Contains(b, "; cuts dropped, make check did not run on them\n") {
			t.Errorf("the section lacks the cuts-dropped line:\n%s", b)
		}
	})
	t.Run("a cut that moves code to a new file commits the file, from a subdirectory too", func(t *testing.T) {
		w := cutWorld(t, 40, "true", helperless+`; printf 'package main\n\nfunc two() int { return 2 }\n' > cmd/y.go`)
		w.write("work/notes.txt", "mine\n") // untracked before the run, so not the cut's
		if got, err := w.run(w.work+"/cmd", "Ships slim.\n", sdlcBin, "ship", "--closes", "none", "--title", "feat: ship slims"); err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		if _, err := w.run(w.dir, "", "git", "--git-dir=origin.git", "cat-file", "-e", "slim:notes.txt"); err == nil {
			t.Error("a ship from a subdirectory committed a file that was untracked before the run")
		}
		if _, err := w.run(w.dir, "", "git", "--git-dir=origin.git", "cat-file", "-e", "slim:cmd/y.go"); err != nil {
			t.Error("the pushed simplify commit lacks the file the cut wrote")
		}
		if b := body(w); !strings.Contains(b, "\nsimplify opus, $0.41: cut 34 of 40 added lines\n") {
			t.Errorf("the section does not count the new file's lines:\n%s", b)
		}
	})
	const term = "# review\n\nA reader judges it.\n\nAvoid: quick look\n"
	t.Run("a phrase the terms avoid stops the ship before simplify and make check", func(t *testing.T) {
		w := cutWorld(t, 40, `touch "$$WORLD/checked"`, helperless)
		w.write("vault/projects/dk/work/terms/review.md", term)
		w.write("work/notes.md", "then a quick look runs\n")
		w.git("add", "notes.md")
		w.git("commit", "-q", "-m", "notes")
		got, err := w.sdlc("Ships slim.\n", "ship", "--closes", "none", "--title", "feat: ship slims")
		if err == nil || !strings.Contains(got, `notes.md:1: "quick look": say review`) {
			t.Errorf("want the phrase refused, got %v\n%s", err, got)
		}
		for _, ran := range []string{"/simplify-argv", "/checked"} {
			if _, err := os.Stat(w.dir + ran); err == nil {
				t.Errorf("the ship left %s, so it ran the step before it refused", ran)
			}
		}
	})
	t.Run("a cut that adds a phrase the terms avoid is dropped", func(t *testing.T) {
		w := cutWorld(t, 40, "true", helperless+`; echo "then a quick look runs" > notes.md`)
		w.write("vault/projects/dk/work/terms/review.md", term)
		head := w.git("rev-parse", "HEAD")
		got, err := w.sdlc("Ships slim.\n", "ship", "--closes", "none", "--title", "feat: ship slims")
		if err != nil || !strings.Contains(got, `notes.md:1: "quick look": say review`) {
			t.Fatalf("want the phrase named and the branch shipped, got %v\n%s", err, got)
		}
		if w.git("rev-parse", "HEAD") != head || w.must(w.dir, "git", "--git-dir=origin.git", "rev-parse", "slim") != head {
			t.Errorf("the cut stands or was pushed:\n%s", got)
		}
		if b := body(w); !strings.Contains(b, "; cuts dropped, they add a phrase the project's terms avoid\n") {
			t.Errorf("the section lacks the cuts-dropped line:\n%s", b)
		}
	})
	t.Run("a claude that exits 1 leaves the branch as it was", func(t *testing.T) {
		w := cutWorld(t, 40, "true", helperless+`; echo x > cmd/y.go; echo mine > "$WORLD/work/mine.txt"; echo '{"type":"result","total_cost_usd":0.2}'; exit 1`)
		head := w.git("rev-parse", "HEAD")
		got, err := w.sdlc("Ships slim.\n", "ship", "--closes", "none", "--title", "feat: ship slims")
		if err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		if !regexp.MustCompile(`(?m)^simplify: \$0\.20 \S+, opus: did not finish$`).MatchString(got) {
			t.Errorf("no closing line gives what the failed run cost:\n%s", got)
		}
		if _, err := os.Stat(w.work + "/cmd/y.go"); w.git("rev-parse", "HEAD") != head || w.git("status", "--porcelain", "--untracked-files=no") != "" || err == nil {
			t.Error("a failed simplify run changed the branch")
		}
		if b, _ := os.ReadFile(w.work + "/mine.txt"); string(b) != "mine\n" {
			t.Error("a failed simplify run removed a file someone wrote in the worktree during it")
		}
		if trees := w.git("worktree", "list"); strings.Contains(trees, "sdlc-simplify-") {
			t.Errorf("the scratch worktree is left:\n%s", trees)
		}
		if b := body(w); !strings.Contains(b, "\nsimplify opus: not run: claude exited 1\n") {
			t.Errorf("the section lacks the not-run line:\n%s", b)
		}
	})
	t.Run("a file someone writes during a run that cuts stays out of the cut", func(t *testing.T) {
		w := cutWorld(t, 40, "true", helperless+`; echo mine > "$WORLD/work/mine.txt"`)
		if got, err := w.sdlc("Ships slim.\n", "ship", "--closes", "none", "--title", "feat: ship slims"); err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		if files := w.git("show", "--name-only", "--format=%s", "HEAD"); files != "refactor: simplify cuts 37 added lines\n\ncmd/x.go" {
			t.Errorf("the simplify commit is not the cut alone:\n%s", files)
		}
		if b, _ := os.ReadFile(w.work + "/mine.txt"); string(b) != "mine\n" {
			t.Error("the file someone wrote during the run is gone")
		}
	})
	for name, end := range map[string]string{"fails": "; exit 1", "cuts": ""} {
		t.Run("a tracked file someone edits during a run that "+name+" keeps the edit and stops the ship", func(t *testing.T) {
			w := cutWorld(t, 40, "true", helperless+`; echo '# mine' >> "$WORLD/work/Makefile"`+end)
			head := w.git("rev-parse", "HEAD")
			got, err := w.sdlc("Ships slim.\n", "ship", "--closes", "none", "--title", "feat: ship slims")
			if err == nil || !strings.Contains(got, "not shipped: tracked files changed since this ship began") {
				t.Errorf("shipped a tree that is not HEAD: %v\n%s", err, got)
			}
			if b, _ := os.ReadFile(w.work + "/Makefile"); !strings.HasSuffix(string(b), "# mine\n") || w.git("rev-parse", "HEAD") != head {
				t.Error("the edit is gone, or the cut was committed under it")
			}
		})
	}
}
