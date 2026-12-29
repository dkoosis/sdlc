package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// An epic whose only bead was a question dk answered has nothing built:
// it is in plan, not learn, and its count shows nothing merged.
func TestScenarioAnsweredQuestionIsNoWork(t *testing.T) {
	w := newWorld(t)
	epic, bead := w.epic()
	w.bd("update", bead, "--add-label", "needs-dk")
	if report, _ := w.sdlc(""); !strings.Contains(report, "▶ plan · "+bead+" needs dk, no other bead can start  →  ask dk "+bead) {
		t.Fatalf("an open question: got\n%s", report)
	}
	w.bd("close", bead)
	if report, _ := w.sdlc(""); !strings.Contains(report, "Ship it (0 merged · 0 in review · 0 to build)") || !strings.Contains(report, "▶ plan · "+epic+" has a goal and no beads  →  break the epic into beads") {
		t.Fatalf("an answered question: got\n%s", report)
	}
}

// A PR dk merged on GitHub leaves its bead open; the report closes it,
// whether or not an epic is open, and says so; it asks dk for nothing
// (sdlc-1k0, sdlc-b3l). A PR merged into a branch other than main shipped
// nothing, so its bead stays open and the report says nothing of it, unless
// a PR merged into main closes it too (sdlc-itj, sdlc-b9um.3).
func TestScenarioMergedLeftOpen(t *testing.T) {
	w := newWorld(t)
	loose := w.bd("create", "Loose", "--silent")
	stacked := w.bd("create", "Stacked", "--silent")
	rebuilt := w.bd("create", "Rebuilt", "--silent")
	w.write("gh/pr-list-merged", `[{"number":134,"title":"fix: x","baseRefName":"main","body":"Closes: `+loose+`\n"},`+
		`{"number":166,"title":"feat: y","baseRefName":"sdlc-4wx-a","body":"Closes: `+stacked+`\n"},`+
		`{"number":167,"title":"feat: z","baseRefName":"main","body":"Closes: `+rebuilt+`\n"},`+
		`{"number":165,"title":"feat: z","baseRefName":"sdlc-4wx-a","body":"Closes: `+rebuilt+`\n"}]`)
	got, _ := w.sdlc("")
	if !strings.Contains(got, "closed "+loose+": #134 merged") || strings.Contains(got, "bd close") {
		t.Errorf("the report does not say it closed %s, or asks dk to:\n%s", loose, got)
	}
	if s := w.bd("show", loose, "--json"); !strings.Contains(s, `"closed"`) {
		t.Errorf("%s is still open:\n%s", loose, s)
	}
	if strings.Contains(got, "#166") || strings.Contains(got, "#165") {
		t.Errorf("the report names a PR merged into a branch other than main:\n%s", got)
	}
	if s := w.bd("show", stacked, "--json"); strings.Contains(s, `"closed"`) {
		t.Errorf("%s closed, though #166 merged into a branch:\n%s", stacked, s)
	}
	// a bead rebuilt into main after an earlier merge into a branch is closed, not also left open
	if !strings.Contains(got, "closed "+rebuilt+": #167 merged") || strings.Contains(got, "left "+rebuilt+" open") {
		t.Errorf("the report does not say only that it closed %s:\n%s", rebuilt, got)
	}
}

// A bead reopened after its PR merged stays open, at the banner and at a
// sweep's step: the merge was an earlier round's. One open since before the
// merge is closed as before (sdlc-vo6n).
func TestScenarioMergedReopenedStaysOpen(t *testing.T) {
	for name, args := range map[string][]string{"the banner": nil, "a sweep": {"sweep"}} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			epic, _ := w.epic()
			stale := w.bd("create", "Stale", "--parent", epic, "--silent")
			back := w.bd("create", "Back", "--parent", epic, "--silent")
			merged := time.Now().UTC().Format(time.RFC3339) // bd and GitHub give whole seconds: a close that second is after it
			w.bd("update", stale, "--priority", "1")        // an edit is no reopening
			w.bd("close", back)
			w.bd("reopen", back)
			w.write("gh/pr-list-merged", `[{"number":190,"title":"fix: x","baseRefName":"main","mergedAt":"`+merged+`","body":"Closes: `+stale+`\nCloses: `+back+`\n"}]`)
			got, _ := w.sdlc("", args...)
			if !strings.Contains(got, "closed "+stale+": #190 merged") || strings.Contains(got, "closed "+back) {
				t.Errorf("want %s closed and %s left open:\n%s", stale, back, got)
			}
			if s := w.bd("show", stale, "--json"); !strings.Contains(s, `"status": "closed"`) {
				t.Errorf("%s, open from before #190 merged, is still open:\n%s", stale, s)
			}
			if s := w.bd("show", back, "--json"); strings.Contains(s, `"status": "closed"`) {
				t.Errorf("%s, reopened after #190 merged, was closed again:\n%s", back, s)
			}
		})
	}
}

// A bead whose PR merged and which stays open, as bd cannot give its history
// or GitHub the PR, is said, and the banner does not say to build it again
// (sdlc-da2v).
func TestScenarioBannerMergedUnreadIsNotToBuild(t *testing.T) {
	for name, tt := range map[string]struct{ history, view, want string }{
		"its history": {`[ "$1" = history ] && { echo "bd: database is locked" >&2; exit 1; }; `, "", " stays open: whether it was reopened since #190 merged: not read: bd history: "},
		"its PR":      {"", "not json", "#190 merged, but it is not read: "},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			w.write("gh/pr-list-merged", `[{"number":190,"title":"fix: x","baseRefName":"main","mergedAt":"`+time.Now().UTC().Format(time.RFC3339)+`","body":"Closes: `+bead+`\n"}]`)
			if tt.view != "" {
				w.write("gh/pr-view-190", tt.view)
			}
			w.script("bd", tt.history+`PATH=${PATH#"$WORLD/bin:"} exec bd "$@"`)
			got, _ := w.sdlc("")
			if !strings.Contains(got, tt.want) {
				t.Errorf("the banner does not say why %s stays open:\n%s", bead, got)
			}
			if strings.Contains(got, "start "+bead) || !strings.Contains(got, "settle why "+bead+" is still open") {
				t.Errorf("the banner's step for %s, whose PR merged:\n%s", bead, got)
			}
		})
	}
}

// twentyNewer is 20 merged PRs that close nothing, newest-created first,
// as gh lists them, for a fixture that ends in one opened before them.
func twentyNewer() string {
	prs := make([]string, 0, 20)
	for i := range 20 {
		prs = append(prs, fmt.Sprintf(`{"number":%d,"title":"fix: n","baseRefName":"main","body":""}`, 220-i))
	}
	return strings.Join(prs, ",")
}

// A PR opened first and merged after 20 newer ones still closes its bead
// in the report: gh lists merged PRs newest-created first, and the fake
// keeps the first --limit of them (sdlc-8okz.7).
func TestScenarioMergedLateClosesBead(t *testing.T) {
	w := newWorld(t)
	late := w.bd("create", "Late", "--silent")
	w.write("gh/pr-list-merged", `[`+twentyNewer()+`,{"number":100,"title":"fix: x","baseRefName":"main","body":"Closes: `+late+`\n"}]`)
	if got, _ := w.sdlc(""); !strings.Contains(got, "closed "+late+": #100 merged") {
		t.Errorf("the report does not close %s:\n%s", late, got)
	}
	if calls := w.calls(); !strings.Contains(calls, "merged:>="+time.Now().Add(-14*24*time.Hour).UTC().Format(time.DateOnly)) || strings.Contains(calls, "--limit 20") {
		t.Errorf("the merged PRs are not chosen by merge date:\n%s", calls)
	}
}

// When gh cannot list the merged PRs, the report says so and closes no
// bead (sdlc-8okz.7).
func TestScenarioMergedUnavailable(t *testing.T) {
	w := newWorld(t)
	loose := w.bd("create", "Loose", "--silent")
	w.write("gh/pr-list-merged", `[{"number":134,"title":"fix: x","baseRefName":"main","body":"Closes: `+loose+`\n"}]`)
	w.write("gh/merged-fails", "")
	if got, _ := w.sdlc(""); !strings.Contains(got, "merged PRs unavailable, so a bead they closed may still show open: HTTP 502") || strings.Contains(got, "closed "+loose) {
		t.Errorf("the report does not give the note, or closes %s:\n%s", loose, got)
	}
	if s := w.bd("show", loose, "--json"); strings.Contains(s, `"closed"`) {
		t.Errorf("%s closed, though gh could not list the merged PRs:\n%s", loose, s)
	}
}

// A finding on a merged PR that no one answered, because it came after the
// merge or dk merged first, shows in the banner while the PR is under 14
// days merged, on any page of the search; one with a reply or a resolution
// does not (sdlc-51z). It shows even when the open PRs cannot be read.
func TestScenarioMergedFindingUnanswered(t *testing.T) {
	at := func(days int) time.Time { return time.Now().Add(-time.Duration(days) * 24 * time.Hour).UTC() }
	finding := func(path string, resolved bool, by ...string) string {
		c := make([]string, 0, len(by))
		for _, b := range by {
			c = append(c, `{"author":{"login":"`+b+`"}}`)
		}
		return fmt.Sprintf(`{"isResolved":%t,"path":%q,"comments":{"nodes":[%s]}}`, resolved, path, strings.Join(c, ","))
	}
	merged := func(n, days int, threads ...string) string {
		return fmt.Sprintf(`{"number":%d,"mergedAt":%q,"reviewThreads":{"nodes":[%s]}}`, n, at(days).Format(time.RFC3339), strings.Join(threads, ","))
	}
	page := func(prs ...string) string {
		return `{"data":{"search":{"nodes":[` + strings.Join(prs, ",") + `]}}}`
	}
	pages := `[` + page(
		merged(160, 2, finding("cmd/c.go", false, "cubic", "a"), finding("cmd/d.go", true, "cubic")),
		merged(120, 15, finding("cmd/e.go", false, "cubic")),
	) + `,` + page(
		merged(159, 1, finding("cmd/a.go", false, "cubic"), finding("cmd/b.go", false, "cubic")),
	) + `]`
	w := newWorld(t)
	w.write("gh/merged-threads", pages)
	w.write("gh/pr-list-open", `not json`)
	got, _ := w.sdlc("")
	if !strings.Contains(got, "GitHub unavailable") {
		t.Errorf("the open PRs fail, but the banner does not say so:\n%s", got)
	}
	if want := "! #159 merged with a finding unanswered on cmd/a.go: /sdlc:findings 159"; strings.Count(got, want) != 1 {
		t.Errorf("the banner does not name #159's finding once, as %q:\n%s", want, got)
	}
	for _, n := range []string{"#160", "#120"} {
		if strings.Contains(got, n) {
			t.Errorf("%s has no finding to answer within 14 days, but the banner names it:\n%s", n, got)
		}
	}
	if want := "--paginate --slurp -F q=repo:{owner}/{repo} is:pr is:merged merged:>=" + at(14).Format(time.DateOnly); !strings.Contains(w.calls(), want) {
		t.Errorf("the search does not page through the PRs merged within 14 days, with %q:\n%s", want, w.calls())
	}
}

// Only merged work is installed (sdlc-b3l): ship deploys nothing, and bumps
// the version of a plugin its branch changes, once; after a merge, however
// it was made, the report updates the plugin; one dk disabled stays disabled.
func TestScenarioPluginsGoLiveOnMerge(t *testing.T) {
	w := newWorld(t)
	w.write("market/.claude-plugin/marketplace.json", `{"plugins":[{"name":"p","source":"./p"}]}`)
	w.write("market/p/.claude-plugin/plugin.json", `{"name":"p","version":"1.0.1"}`)
	w.write("installed", "1.0.0")
	w.script("claude", `echo "$*" >> "$WORLD/claude.log"
case "$*" in
  "plugin marketplace list --json") echo '[{"name":"m","installLocation":"'"$WORLD"'/market"}]';;
  "plugin list --json") echo '[{"id":"p@m","version":"'"$(cat "$WORLD/installed")"'","installPath":"'"$WORLD"'","enabled":false}]';;
  "plugin update p@m") cp "$WORLD/market/p/.claude-plugin/plugin.json" "$WORLD/x" && echo 1.0.1 > "$WORLD/installed";;
esac`)
	if got, _ := w.sdlc(""); !strings.Contains(got, "updated p@m to 1.0.1: it stays disabled in settings") {
		t.Fatalf("a merged version was not installed, or the report does not say it stays disabled:\n%s", got)
	}
	log, _ := os.ReadFile(w.dir + "/claude.log")
	if !strings.Contains(string(log), "plugin update p@m\n") { // market is not a clone: claude refreshes it
		t.Errorf("claude never ran %q; ran:\n%s", "plugin update p@m", log)
	}
	if strings.Contains(string(log), "plugin enable") {
		t.Errorf("p@m is disabled in settings, but the report enabled it:\n%s", log)
	}
	if got, _ := w.sdlc(""); strings.Contains(got, "updated") {
		t.Errorf("the install is current, but the report updated it again:\n%s", got)
	}

	w.write("work/.claude-plugin/plugin.json", `{"name":"q","version":"0.2.9"}`)
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "plugin")
	w.git("push", "-q", "origin", "main")
	w.git("switch", "-q", "-c", "try")
	w.write("work/skills/s.md", "two\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "two")
	const shape = "Ship checks the title.\n\nMeets R1.\n\n- [x] x\n"
	w.write("gh/pr-view-try", strings.Replace(pull(9, ""), "{", `{"headRefOid":"@HEAD@",`, 1)) // GitHub shows each head ship pushes
	for range 2 {
		if _, err := w.sdlc(shape, "ship", "--closes", "none", "--title", "feat: two"); err != nil {
			t.Fatal(err)
		}
	}
	if got := w.git("show", "origin/try:.claude-plugin/plugin.json"); !strings.Contains(got, `"0.2.10"`) {
		t.Errorf("ship did not bump the version once:\n%s", got)
	}
	// cc-plugins' commit check takes these types, and no others.
	if got := w.git("log", "-1", "--format=%s", "origin/try"); !regexp.MustCompile(`^(feat|fix|docs|chore|refactor|test|perf|ci)!?: .`).MatchString(got) {
		t.Errorf("the bump commit's subject fails cc-plugins' commit check: %s", got)
	}
}

// A note that does not post leaves the PR's bead open, so the next report
// posts it and then closes the bead (sdlc-4wx.13). A PR merged into a branch
// other than main is tried for no note (sdlc-b9um.3).
func TestScenarioReportRetriesNoteThatFailed(t *testing.T) {
	const merged = `{"number":%d,"title":"feat: x","baseRefName":"%s","headRefOid":"abc","statusCheckRollup":[{"context":"sdlc/review","state":"SUCCESS"}],"files":[{"path":"cmd/x.go","additions":10}],"body":"Closes: %s\n","reviews":[%s]}`
	w := newWorld(t)
	_, bead := w.epic()
	other := w.bd("create", "Other", "--silent")
	w.write("gh/rating", "medium: it changes 10 lines of code\n")
	w.write("gh/pr-list-merged", "["+fmt.Sprintf(merged, 7, "main", bead, "")+","+fmt.Sprintf(merged, 10, "main", other, `{"author":{"login":"cubic-dev-ai"}}`)+","+fmt.Sprintf(merged, 9, "sdlc-4wx-a", other, "")+"]")
	w.write("gh/comment-fails", "")
	got, _ := w.sdlc("")
	if strings.Contains(got, "#9") {
		t.Errorf("the report names #9, merged into a branch:\n%s", got)
	}
	for _, want := range []string{"#7 merged, but its comment that no bot reviewed it is not posted", "closed " + other + ": #10 merged"} {
		if !strings.Contains(got, want) {
			t.Fatalf("want %q in\n%s", want, got)
		}
	}
	if s := w.bd("show", bead, "--json"); strings.Contains(s, `"closed"`) {
		t.Fatalf("%s closed with its note unposted", bead)
	}
	must(t, os.Remove(w.dir+"/gh/comment-fails"))
	if got, _ := w.sdlc(""); !strings.Contains(got, "closed "+bead+": #7 merged") {
		t.Fatalf("got\n%s", got)
	}
	if c := w.calls(); strings.Count(c, "pr comment 7 --body Merged with no bot review\n") != 2 || strings.Contains(c, "pr comment 9") {
		t.Errorf("want #7's note tried twice and #9's never; calls:\n%s", c)
	}
}

// A merged PR whose rating cannot be read gets no note, which would read
// the missing rating as a call for a bot; the next report tries again.
func TestScenarioReportSkipsNoteWhenRatingFails(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.write("gh/pr-list-merged", `[{"number":9,"title":"feat: x","baseRefName":"main","headRefOid":"abc","statusCheckRollup":[{"context":"sdlc/review","state":"SUCCESS"}],"files":[{"path":"cmd/x.go","additions":10}],"body":"Closes: `+bead+`\n","reviews":[]}]`)
	w.write("gh/rating-fails", "")
	got, _ := w.sdlc("")
	if !strings.Contains(got, "#9 merged, but its rating is not read") || strings.Contains(w.calls(), "pr comment 9") || strings.Contains(got, "closed "+bead) {
		t.Fatalf("got\n%s\ncalls:\n%s", got, w.calls())
	}
}

// A green PR with a bot's finding unreplied is not the banner's merge: its
// Next is to answer the finding, and merge refuses it for the same reason
// (sdlc-8okz.2, R39). When the threads read fails or hangs, the banner
// names merge as it would without threads, within its wait.
func TestScenarioBannerNamesUnansweredFinding(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	reviewed := strings.Replace(pull(7, "Did it.\n\n## Pre-push review\n\nsonnet, $0.24: 0 findings, 0 fixed, 0 declined\n"), `"SUCCESS"}]`, `"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
	w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncopilot\t2999-10-21\n")
	w.write("gh/rating", "medium: it changes 10 lines of code\n")
	w.write("gh/pr-list-open", "["+reviewed+"]")
	w.write("gh/pr-view-7", reviewed)
	w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]},"opener":{"nodes":[{"body":"a wrong sum"}]}}]}}}}}`)
	const reason = "the finding on cmd/x.go by cubic-dev-ai has no reply and is not resolved"
	got, err := w.sdlc("")
	must(t, err)
	if !strings.Contains(got, "  →  answer the findings on #7") || !strings.Contains(got, reason) {
		t.Errorf("want the banner to answer the finding on #7, %s; got\n%s", reason, got)
	}
	if got, err := w.sdlc("", "merge", "7"); err == nil || !strings.Contains(got, reason) {
		t.Errorf("want merge refused because %s; got %v\n%s", reason, err, got)
	}
	w.env = append(w.env, "SDLC_SOURCE_WAIT=3s") // the hung read's wait, inside the 10s this allows
	for _, f := range []string{"gh/threads-fails", "gh/threads-hang"} {
		w.write(f, "")
		start := time.Now()
		got, err := w.sdlc("")
		must(t, err)
		if !strings.Contains(got, "  →  merge #7") || time.Since(start) > 10*time.Second {
			t.Errorf("with %s, want merge #7 as without threads, inside the wait; took %s, got\n%s", f, time.Since(start), got)
		}
		must(t, os.Remove(w.dir+"/"+f))
	}
}

// A worktree holding a commit not on GitHub is named in the banner as not
// shipped, with its branch; one with nothing to ship is not, nor one whose
// tip is the head of a merged PR, though its squash merge left its commits
// on no remote, nor one whose changes origin/main has though its merged
// PR's head was made on GitHub and never fetched (sdlc-h079). One with a
// commit past its merged PR's head is still named, even one that undoes the
// branch's work, and one whose PR merged into its stacked parent, not main.
// The stacked case is the one #1033 missed (R33).
func TestScenarioBannerStranded(t *testing.T) {
	w := newWorld(t)
	w.epic()
	commit := func(wt, file string) string {
		w.git("worktree", "add", "-q", w.dir+"/"+wt, "-B", wt, "main")
		w.write(wt+"/"+file, file+"\n")
		w.must(w.dir+"/"+wt, "git", "add", file)
		w.must(w.dir+"/"+wt, "git", "commit", "-q", "-m", "built "+file)
		return strings.TrimSpace(w.git("rev-parse", wt))
	}
	commit("held", "held.txt")
	w.write("held/dirty.txt", "x\n")
	w.git("worktree", "add", "-q", w.dir+"/clean", "-b", "clean", "main")
	squashed := commit("squashed", "squashed.txt")
	merged := commit("reworked", "reworked.txt")
	w.must(w.dir+"/reworked", "git", "revert", "--no-edit", "HEAD") // after the merge, undoing it
	commit("updated", "updated.txt")
	commit("squash", "updated.txt") // the squash of updated's PR, on origin/main
	stacked := commit("stacked", "stacked.txt")
	w.must(w.dir+"/squash", "git", "push", "-q", "origin", "HEAD:main")
	w.git("worktree", "remove", w.dir+"/squash")
	w.git("branch", "-D", "squash")
	w.write("gh/pr-list-merged", `[{"number":692,"title":"feat: x","baseRefName":"main","headRefName":"squashed","headRefOid":"`+squashed+`","body":""},`+
		`{"number":694,"title":"feat: y","baseRefName":"main","headRefName":"reworked","headRefOid":"`+merged+`","body":""},`+
		`{"number":695,"title":"feat: z","baseRefName":"main","headRefName":"updated","headRefOid":"1111111111111111111111111111111111111111","body":""},`+
		`{"number":693,"title":"feat: z, first","baseRefName":"main","headRefName":"updated","headRefOid":"`+strings.TrimSpace(w.git("rev-parse", "main"))+`","body":""},`+
		`{"number":696,"title":"feat: w","baseRefName":"squashed","headRefName":"stacked","headRefOid":"`+stacked+`","body":""}]`)
	report, err := w.sdlc("")
	want := "Not shipped: " + w.dir + "/held on held: commits not on GitHub: 1, files changed: 1, last commit"
	for _, gone := range []string{"clean", "squashed", "updated"} {
		if strings.Contains(report, w.dir+"/"+gone+" on") {
			t.Errorf("%s is named as not shipped:\n%s", gone, report)
		}
	}
	if err != nil || !strings.Contains(report, want) {
		t.Errorf("a stranded worktree: %v\n%s\nwant %q", err, report, want)
	}
	if want := w.dir + "/reworked on reworked: commits not on GitHub: 2"; !strings.Contains(report, want) {
		t.Errorf("a worktree with a commit no merged PR holds: want %q in\n%s", want, report)
	}
	if want := w.dir + "/stacked on stacked: commits not on GitHub: 1"; !strings.Contains(report, want) {
		t.Errorf("a worktree whose PR merged into its stacked parent, not main: want %q in\n%s", want, report)
	}
	w.write("gh/pr-list-merged", `[]`) // its PR past the merged list's window, the revert is still named
	if report, _ := w.sdlc(""); !strings.Contains(report, w.dir+"/reworked on reworked: commits not on GitHub: 2") {
		t.Errorf("a worktree whose commits change nothing, with no merged PR listed, is not named:\n%s", report)
	}
}
