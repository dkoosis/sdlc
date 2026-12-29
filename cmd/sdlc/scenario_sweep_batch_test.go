package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// batchWorld is a world whose CI runs on every PR, with green PRs 5, 6 and
// 7 behind main, each on its own branch and closing its own bead. gh pr
// create of the batch opens #9 at the batch's pushed head, with the checks
// in gh/batch-ci, and adds that head to gh/batch-heads: each new head is a
// CI run of its own. #11's review threads are gh/threads-11, if any. These two
// cases extend the world's gh fake, which, like the rest of it, has no
// contract test: the real gh needs GitHub, a network and a repo to open PRs in.
func batchWorld(t *testing.T, batchCI string) (*world, []string) {
	t.Helper()
	w := newWorld(t)
	epic, first := w.epic()
	w.write("work/.github/workflows/check.yml", "on:\n  push:\n    branches: [main]\n  pull_request:\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "ci")
	w.git("push", "-q", "origin", "main")
	beads := []string{first, w.bd("create", "Build two", "--parent", epic, "--silent"), w.bd("create", "Build three", "--parent", epic, "--silent")}
	open := make([]string, 0, 3)
	for i, n := range []int{5, 6, 7} {
		branch := fmt.Sprintf("feat%d", n)
		w.git("switch", "-q", "-c", branch, "main")
		w.write(fmt.Sprintf("work/cmd/x%d.go", n), "package main\n")
		w.git("add", "-A")
		w.git("commit", "-q", "-m", branch)
		w.git("push", "-q", "-u", "origin", branch)
		w.git("switch", "-q", "main")
		w.write(fmt.Sprintf("gh/pr-view-%d", n), pullOn(n, branch, w.git("rev-parse", branch), green, "What.\n\nCloses: "+beads[i]+"\n"))
		open = append(open, fmt.Sprintf(`{"number":%d,"isDraft":false}`, n))
	}
	w.write("gh/pr-list-open", "["+strings.Join(open, ",")+"]")
	w.write("gh/behind", "1\n")
	w.write("gh/batch-ci", batchCI)
	g := strings.Replace(fakes["gh"], `"api graphql") f=threads;`, `"api graphql") f=threads; case "$*" in *" n=11 "*) [ -e "$WORLD/gh/threads-11" ] && f=threads-11;; esac;`, 1)
	// gh/moves-main-N moves origin's main as GitHub merges #N: someone else pushed
	// gh/installs-N is installed_plugins.json once #N merges: a newer sdlc is installed
	// a merge commit's parent is read from origin
	g = strings.Replace(g, `"api graphql") `, `"api repos/{owner}/{repo}/commits/"*) git -C "$WORLD/origin.git" rev-parse "${2##*/}^1"; exit 0;;
"api graphql") `, 1)
	// gh/installs-checks is installed_plugins.json once the batch's checks are read: a newer sdlc is installed while it waits
	g = strings.Replace(g, `"pr checks") `, `"pr checks") [ -e "$WORLD/gh/installs-checks" ] && cp "$WORLD/gh/installs-checks" "$WORLD/.claude/plugins/installed_plugins.json"; `, 1)
	// gh/merges-N merges #N's branch into origin's main, as GitHub does
	g = strings.Replace(g, `"pr merge") `, `"pr merge") [ -e "$WORLD/gh/merges-$3" ] && { o="$WORLD/origin.git"; c=$(git -C "$o" commit-tree -p main -p "feat$3" -m "#$3" "$(git -C "$o" merge-tree --write-tree main "feat$3")") && git -C "$o" update-ref refs/heads/main "$c" && jq -c --arg c "$c" '.mergeCommit={oid:$c}' "$WORLD/gh/pr-view-$3" > "$WORLD/gh/mc" && mv "$WORLD/gh/mc" "$WORLD/gh/pr-view-$3"; }; [ -e "$WORLD/gh/installs-$3" ] && cp "$WORLD/gh/installs-$3" "$WORLD/.claude/plugins/installed_plugins.json"; [ -e "$WORLD/gh/moves-main-$3" ] && { o="$WORLD/origin.git"; c=$(git -C "$o" commit-tree -p main -m moved "$(git -C "$o" rev-parse 'main^{tree}')") && git -C "$o" update-ref refs/heads/main "$c"; }; `, 1)
	w.script("gh", strings.Replace(g, `"pr create") `, `"pr create") case "$*" in *sdlc-batch*) git -C "$WORLD/origin.git" rev-parse sdlc-batch >> "$WORLD/gh/batch-heads"; printf '{"number":9,"headRefOid":"%s","statusCheckRollup":%s}' "$(git -C "$WORLD/origin.git" rev-parse sdlc-batch)" "$(cat "$WORLD/gh/batch-ci")" > "$WORLD/gh/pr-view-9";; esac; `, 1))
	return w, beads
}

// pullOn is open PR n on branch at head, with checks and body, as gh prints it.
func pullOn(n int, branch, head, checks, body string) string {
	return fmt.Sprintf(`{"number":%d,"title":"feat: %s","headRefName":%q,"headRefOid":%q,"baseRefName":"main","mergeable":"MERGEABLE","statusCheckRollup":%s,"files":[{"path":"cmd/x.go","additions":10}],"body":%q}`, n, branch, branch, head, checks, body)
}

// A sweep with three green PRs behind main tests them together on main in
// one draft PR, and once its one CI run is green merges each under its own
// title and closes its bead, with no update and no CI run of its own
// (sdlc-yyya). A PR held for dk, one with a finding unanswered and one that
// conflicts are left out of the batch and get their step as before.
func TestScenarioSweepLandsABatch(t *testing.T) {
	w, beads := batchWorld(t, green)
	w.write("gh/pr-view-8", pullOn(8, "feat8", "h8", green, "Do not merge until dk has read it.\n\nCloses: ex-8\n"))
	w.write("gh/pr-view-10", strings.Replace(pullOn(10, "feat10", "h10", green, ""), "MERGEABLE", "CONFLICTING", 1))
	w.write("gh/pr-view-11", pullOn(11, "feat11", "h11", green, ""))
	w.write("gh/threads-11", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]},"opener":{"nodes":[{"body":"a bug"}]}}]}}}}}`)
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false},{"number":6,"isDraft":false},{"number":7,"isDraft":false},{"number":8,"isDraft":false},{"number":10,"isDraft":false},{"number":11,"isDraft":false}]`)
	got, err := w.sdlc("", "sweep", "-t", "0")
	want := "batch of #5, #6 and #7: testing them together on main in #9, waiting for its CI, limit 1h0m0s\n" +
		"#5 feat: feat5: merged, on its batch's one CI run in #9\n" +
		"#6 feat: feat6: merged, on its batch's one CI run in #9\n" +
		"#7 feat: feat7: merged, on its batch's one CI run in #9\n" +
		"#8 feat: feat8: left for dk: it waits for dk: Do not merge until dk has read it.; ask dk in one line, and once he says go: sdlc merge 8 --dk '<his words>' --on " + dkKey([]string{"Do not merge until dk has read it."}) + "\n"
	if err != nil || !strings.HasPrefix(got+"\n", want) {
		t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
	}
	// a PR left for dk is a rescue of the bead its Closes line names (sdlc-4o2t.4)
	if runs, _ := os.ReadFile(w.dir + "/state/sdlc/sweep/runs.jsonl"); !strings.Contains(string(runs), `"bead":"ex-8","outcome":"rescued"`) {
		t.Errorf("the PR left for dk recorded no rescue of ex-8:\n%s", runs)
	}
	for _, left := range []string{"#10 feat: feat10: ", "#11 feat: feat11: "} {
		if !strings.Contains(got, left) {
			t.Errorf("%s has no line of its own:\n%s", left, got)
		}
	}
	c := w.calls()
	if strings.Contains(c, "pr update-branch") || strings.Contains(c, "pr checks 5") || strings.Contains(c, "pr checks 6") || strings.Contains(c, "pr checks 7") {
		t.Errorf("a PR of the batch had a CI run of its own:\n%s", c)
	}
	for _, call := range []string{"pr create --draft --base main --head sdlc-batch", "pr checks 9", "pr merge 5", "pr merge 6", "pr merge 7", "pr close 9 --delete-branch"} {
		if !strings.Contains(c, call) {
			t.Errorf("gh was not asked %q; calls:\n%s", call, c)
		}
	}
	for _, n := range []string{"8", "10", "11"} {
		if strings.Contains(c, "pr merge "+n) {
			t.Errorf("#%s merged; calls:\n%s", n, c)
		}
	}
	// the batch is main with each PR merged on top, in order
	for _, f := range []string{"cmd/x5.go", "cmd/x6.go", "cmd/x7.go"} {
		if _, err := w.run(w.dir, "", "git", "-C", w.dir+"/origin.git", "cat-file", "-e", "sdlc-batch:"+f); err != nil {
			t.Errorf("the batch lacks %s", f)
		}
	}
	for _, b := range beads {
		if got := w.bd("show", b, "--json"); !strings.Contains(got, `"status": "closed"`) {
			t.Errorf("%s is still open: %s", b, got)
		}
	}
}

// A batch whose CI fails merges none of its PRs: the sweep brings each up to
// main and lands each whose own CI is green, and the one that fails it
// leaves open, with why, after its rounds of fixes, as before (sdlc-yyya).
func TestScenarioSweepBatchFails(t *testing.T) {
	w, beads := batchWorld(t, strings.Replace(green, "SUCCESS", "FAILURE", 1))
	for _, n := range []int{5, 6, 7} {
		checks := green
		if n == 7 {
			checks = strings.Replace(green, "SUCCESS", "FAILURE", 1)
		}
		// gh pr update-branch moves the head to hN, whose CI is checks
		w.write(fmt.Sprintf("gh/pr-view-%d.updated", n), pullOn(n, fmt.Sprintf("feat%d", n), fmt.Sprintf("h%d", n), checks, "What.\n\nCloses: "+beads[n-5]+"\n"))
	}
	got, err := w.sdlc("", "sweep", "-t", "0")
	want := "batch of #5, #6 and #7: testing them together on main in #9, waiting for its CI, limit 1h0m0s\n" +
		"batch of #5, #6 and #7: its CI in #9 is failing: landing them one at a time\n" +
		"#5 feat: feat5: bringing it up to main and waiting for its CI\n#5 feat: feat5: merged\n" +
		"#6 feat: feat6: bringing it up to main and waiting for its CI\n#6 feat: feat6: merged\n" +
		"#7 feat: feat7: bringing it up to main and waiting for its CI\n#7 feat: feat7: fixing its CI\n#7 feat: feat7: fixing its CI\n" +
		"#7 feat: feat7: left for dk after 2 rounds of fixes: CI is failing: gh pr checks 7\n"
	if err != nil || !strings.HasPrefix(got+"\n", want) {
		t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
	}
	if c := w.calls(); !strings.Contains(c, "pr close 9 --delete-branch") || strings.Contains(c, "pr merge 7") {
		t.Errorf("the batch PR was not closed, or #7 merged; calls:\n%s", c)
	}
	if got := w.bd("show", beads[2], "--json"); strings.Contains(got, `"status": "closed"`) {
		t.Errorf("#7's bead closed: %s", got)
	}
}

// A batch stops landing once main moves under it: a push to main as #5
// merged means CI never ran on the main #6 and #7 would land on, so they go
// the one-at-a-time way.
func TestScenarioSweepBatchStopsWhenMainMoves(t *testing.T) {
	w, _ := batchWorld(t, green)
	w.write("gh/moves-main-5", "")
	// #5's merge commit is read, and its parent is not the main CI ran on
	view, err := os.ReadFile(w.dir + "/gh/pr-view-5")
	must(t, err)
	w.write("gh/pr-view-5", strings.Replace(string(view), `{"number":5,`, `{"number":5,"mergeCommit":{"oid":"m5"},`, 1))
	w.env = append(w.env, "SDLC_CHECKS_WAIT=1s")
	got, err := w.sdlc("", "sweep", "-t", "0")
	want := "batch of #5, #6 and #7: testing them together on main in #9, waiting for its CI, limit 1h0m0s\n" +
		"#5 feat: feat5: merged, on its batch's one CI run in #9\n" +
		"batch of #5, #6 and #7: main moved under it: the rest land one at a time\n"
	if err != nil || !strings.HasPrefix(got+"\n", want) {
		t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
	}
	if c := w.calls(); !strings.Contains(c, "pr update-branch 6") {
		t.Errorf("#6 did not go the one-at-a-time way; calls:\n%s", c)
	}
}

// A batch whose merge commit for #5 is not read, as main moves, says so,
// not that main moved under it, and lands the rest one at a time.
func TestScenarioSweepBatchMergeCommitUnread(t *testing.T) {
	w, _ := batchWorld(t, green)
	w.write("gh/moves-main-5", "")
	w.env = append(w.env, "SDLC_CHECKS_WAIT=1s")
	got, err := w.sdlc("", "sweep", "-t", "0")
	want := "batch of #5, #6 and #7: testing them together on main in #9, waiting for its CI, limit 1h0m0s\n" +
		"#5 feat: feat5: merged, on its batch's one CI run in #9\n" +
		"batch of #5, #6 and #7: #5's merge commit is not read: the rest land one at a time\n"
	if err != nil || !strings.HasPrefix(got+"\n", want) {
		t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
	}
}

// A batch hands the rest to a newer sdlc once a merge installs one, as the
// sweep does between PRs: the old copy lands no more.
func TestScenarioSweepBatchHandsOn(t *testing.T) {
	w, _ := batchWorld(t, green)
	root := w.dir + "/.claude/plugins/cache/sdlc/sdlc/"
	exe := root + "old/.bin/sdlc"
	w.must(w.dir, "mkdir", "-p", filepath.Dir(exe))
	w.must(w.dir, "cp", sdlcBin, exe)
	w.write(".claude/plugins/cache/sdlc/sdlc/new/bin/sdlc", "#!/bin/sh\necho \"new copy: $*\"\n")
	w.must(w.dir, "chmod", "+x", root+"new/bin/sdlc")
	installed := func(at string) string {
		return `{"version":2,"plugins":{"sdlc@sdlc":[{"installPath":"` + root + at + `","lastUpdated":"2026-10-17T04:45:49.942Z"}]}}`
	}
	w.write(".claude/plugins/installed_plugins.json", installed("old"))
	w.write("gh/installs-5", installed("new"))
	got, _ := w.run(w.work, "", exe, "sweep", "-t", "0")
	if !strings.Contains(got, "#5 feat: feat5: merged, on its batch's one CI run in #9\nnew copy: sweep -t 0") {
		t.Errorf("the batch did not hand on after #5:\n%s", got)
	}
	if c := w.calls(); strings.Contains(c, "pr merge 6") || strings.Contains(c, "pr merge 7") {
		t.Errorf("the old copy landed more of the batch; calls:\n%s", c)
	}
}

// A timed sweep builds while its batch's CI runs, and comes back and lands
// the batch on that one run once it has passed, with no second push of the
// batch (sdlc-neyr). The batch's CI ends only once the bead's builder has
// started: a sweep that waits for it first builds nothing before its time is
// up.
func TestScenarioSweepBuildsWhileBatchCIRuns(t *testing.T) {
	w, _ := batchWorld(t, `[{"status":"IN_PROGRESS","conclusion":""}]`)
	w.bd("create", "Build four", "--silent")
	g, err := os.ReadFile(w.dir + "/bin/.gh")
	must(t, err)
	w.script("gh", ciEndsOnBuild(string(g)))
	// the builder starts: the batch's CI passes on the head it was pushed at
	w.script("claude", noPlugins+`case "$(cat)" in *"Build bead"*) printf '%s' '`+green+`' > "$WORLD/gh/batch-ci"; jq -c '.statusCheckRollup=`+green+`' "$WORLD/gh/pr-view-9" > "$WORLD/v" && mv "$WORLD/v" "$WORLD/gh/pr-view-9"; git -C "$WORLD/origin.git" rev-parse sdlc-batch > "$WORLD/batch-head"; touch "$WORLD/built";; esac`)
	w.env = append(w.env, "SDLC_CHECKS_WAIT=5s") // a sweep that fails this ends sooner
	got, _ := w.sdlc("", "sweep", "-t", "90s")
	building := strings.Index(got, ": building, limit")
	if !strings.HasPrefix(got, "batch of #5, #6 and #7: testing them together on main in #9") || building < 0 {
		t.Fatalf("want the batch pushed, then a bead built:\n%s", got)
	}
	for _, n := range []string{"5", "6", "7"} {
		if at := strings.Index(got, "#"+n+" feat: feat"+n+": merged, on its batch's one CI run in #9\n"); at < building {
			t.Errorf("#%s did not land on its batch's run after the bead began:\n%s", n, got)
		}
	}
	at, _ := os.ReadFile(w.dir + "/batch-head")
	if now := w.must(w.dir, "git", "-C", w.dir+"/origin.git", "rev-parse", "sdlc-batch"); len(at) == 0 || strings.TrimSpace(string(at)) != now {
		t.Errorf("the batch was pushed again after its CI began, at %s, now %s", at, now)
	}
}

// A batch whose CI passed lands all its PRs on that one run when the sweep
// hands over to a newer sdlc while it waits or between landings
// (sdlc-vd36). In the sdlc repo each merge installs a newer sdlc, so the
// old copy execs the new one; the new copy builds the batch of what is left
// on main as it is now, whose tree is the one CI passed, and lands them on
// that run, pushing no new head.
func TestScenarioSweepBatchHandsOnWithoutASecondRun(t *testing.T) {
	for name, at := range map[string]string{"while it waits": "checks", "after #5 lands": "5", "with one PR left": "6"} {
		t.Run(name, func(t *testing.T) {
			w, beads := batchWorld(t, green)
			root := w.dir + "/.claude/plugins/cache/sdlc/sdlc/"
			for _, v := range []string{"old", "new"} {
				w.must(w.dir, "mkdir", "-p", root+v+"/bin")
				w.must(w.dir, "cp", sdlcBin, root+v+"/bin/sdlc")
			}
			installed := func(v string) string {
				return `{"version":2,"plugins":{"sdlc@sdlc":[{"installPath":"` + root + v + `","lastUpdated":"2026-10-17T04:45:49.942Z"}]}}`
			}
			w.write(".claude/plugins/installed_plugins.json", installed("old"))
			w.write("gh/installs-"+at, installed("new"))
			if at != "checks" { // the new copy builds the rest on the main they merged into
				w.write("gh/merges-5", "")
				w.write("gh/merges-6", "")
			}
			w.env = append(w.env, "SDLC_CHECKS_WAIT=1s")
			got, _ := w.run(w.work, "", root+"old/bin/sdlc", "sweep", "-t", "0")
			for _, n := range []int{5, 6, 7} {
				if line := fmt.Sprintf("#%d feat: feat%d: merged, on its batch's one CI run in #9\n", n, n); !strings.Contains(got+"\n", line) {
					t.Errorf("no %q:\n%s", line, got)
				}
			}
			heads, err := os.ReadFile(w.dir + "/gh/batch-heads")
			must(t, err)
			if hs := strings.Fields(string(heads)); len(hs) != 2 || hs[0] != hs[1] {
				t.Errorf("the batch was opened at heads %v, want the one CI passed, opened again by the new copy:\n%s", hs, got)
			}
			for _, b := range beads {
				if got := w.bd("show", b, "--json"); !strings.Contains(got, `"status": "closed"`) {
					t.Errorf("%s is still open: %s", b, got)
				}
			}
		})
	}
}

// A batch PR whose only checks skipped it, as a workflow that skips drafts
// does, ran no CI: it lands none of its PRs.
func TestScenarioSweepBatchSkipped(t *testing.T) {
	w, _ := batchWorld(t, `[{"status":"COMPLETED","conclusion":"SKIPPED","detailsUrl":"https://github.com/o/r/actions/runs/55/job/9"}]`)
	w.env = append(w.env, "SDLC_CHECKS_WAIT=1s")
	got, err := w.sdlc("", "sweep", "-t", "0")
	want := "batch of #5, #6 and #7: testing them together on main in #9, waiting for its CI, limit 1h0m0s\n" +
		"batch of #5, #6 and #7: no CI check passed in #9, as one that skips a draft: landing them one at a time\n"
	if err != nil || !strings.HasPrefix(got+"\n", want) {
		t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
	}
}

// A batch the opening pass left to its CI lands while a builder still runs,
// not once that builder ends (sdlc-sd79): the sweep reads the batch's CI
// every SDLC_BATCH_POLL while it builds. The fake builder passes the batch's
// CI, then runs until #5 merges or 30s pass, and says which; one that
// starts after #5 merged says nothing.
func TestScenarioSweepLandsABatchMidBuild(t *testing.T) {
	w, _ := batchWorld(t, `[{"status":"IN_PROGRESS","conclusion":""}]`)
	w.bd("create", "Build four", "--silent")
	g, err := os.ReadFile(w.dir + "/bin/.gh")
	must(t, err)
	w.script("gh", ciEndsOnBuild(string(g)))
	w.script("claude", noPlugins+`case "$(cat)" in *"Build bead"*) printf '%s' '`+green+`' > "$WORLD/gh/batch-ci"; jq -c '.statusCheckRollup=`+green+`' "$WORLD/gh/pr-view-9" > "$WORLD/v" && mv "$WORLD/v" "$WORLD/gh/pr-view-9"; touch "$WORLD/built"
grep -q "pr merge 5" "$WORLD/gh.log" || for i in $(seq 300); do grep -q "pr merge 5" "$WORLD/gh.log" && { touch "$WORLD/merged-mid-build"; break; }; sleep 0.1; done;; esac`)
	w.env = append(w.env, "SDLC_CHECKS_WAIT=5s", "SDLC_BATCH_POLL=200ms")
	got, _ := w.sdlc("", "sweep", "-t", "90s", "--builders", "1")
	if _, err := os.Stat(w.dir + "/merged-mid-build"); err != nil {
		t.Fatalf("the batch did not land while its builder ran:\n%s", got)
	}
	for _, n := range []string{"5", "6", "7"} {
		if !strings.Contains(got, "#"+n+" feat: feat"+n+": merged, on its batch's one CI run in #9\n") {
			t.Errorf("#%s did not land on its batch's run:\n%s", n, got)
		}
	}
}
