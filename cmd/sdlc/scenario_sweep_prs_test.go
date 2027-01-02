package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A bead's PR can live in another of dk's repos: a sweep's builder ships a
// bead of this repo as a PR in plugins. The sweep's line names that PR, and
// neither the next sweep nor the banner builds the bead again. Merged from
// the plugins checkout, the PR closes the bead in the repo beside it that
// holds it; merged on GitHub, this repo's report closes it. Either way the
// close reason names the merge (sdlc-qzd0). The fake's search answers
// as GitHub's does; no test reaches GitHub, which needs dk's token, so the
// query was checked by hand against it.
func TestScenarioBeadPRInAnotherRepo(t *testing.T) {
	w := newWorld(t)
	epic, bead := w.epic()
	foreign := `[{"data":{"search":{"nodes":[{"number":12,"title":"fix: x","url":"https://github.com/o/plugins/pull/12","headRefName":"fix","baseRefName":"main","body":"Did it.\n\nCloses: ` + bead + `\n"}]}}}]`
	w.write("foreign", foreign)
	w.script("claude", noPlugins+"cat > /dev/null\ncp \"$WORLD/foreign\" \"$WORLD/gh/elsewhere\"\n")
	got, err := w.sdlc("", "sweep")
	if err != nil || !strings.Contains(got, bead+" Build it: opus: shipped as plugins#12") {
		t.Fatalf("the sweep does not name the PR in the other repo: %v\n%s", err, got)
	}
	// it shipped that PR, so its closing line names it and why it is open (sdlc-cnj4)
	if !strings.HasSuffix(got, "\nno bead left to build: plugins#12 fix: x: not merged: no checkout of its repo beside this one") {
		t.Errorf("the closing line does not say why the PR it shipped to another repo is open:\n%s", got)
	}
	w.script("claude", noPlugins+"touch \"$WORLD/built\"\n")
	if got, _ := w.sdlc("", "sweep"); !strings.HasSuffix(got, "no bead left to build") || exists(w.dir+"/built") {
		t.Errorf("the next sweep built a bead whose PR is open in another repo:\n%s", got)
	} else if !strings.Contains(got, "plugins#12 fix: x: not merged: no checkout of its repo beside this one\n") {
		t.Errorf("the sweep does not say why it left the PR in another repo:\n%s", got)
	}
	if got, err := w.start(); err != nil || !strings.Contains(got, "1 in review · 0 to build") || !strings.Contains(strings.Join(strings.Fields(got), " "), "wait for plugins#12: fix: x") { // the ▶ line wraps under its facts
		t.Errorf("the banner would build a bead whose PR is open in another repo: %v\n%s", err, got)
	}

	// with a checkout of plugins beside this repo, the sweep merges the PR
	// from it, which closes the bead in this repo, and goes on to the epic's
	// next bead, which the open PR held (sdlc-paeb)
	plugins := w.dir + "/plugins"
	w.must(w.dir, "git", "init", "-q", "--bare", "plugins.git")
	w.must(w.dir, "git", "clone", "-q", w.dir+"/plugins.git", plugins)
	w.must(plugins, "git", "commit", "-q", "--allow-empty", "-m", "one")
	w.must(plugins, "git", "push", "-q", "origin", "main")
	w.must(plugins, "git", "push", "-q", "origin", "main:feat")
	w.write("gh/pr-view-12", strings.Replace(pull(12, "Did it.\n\nCloses: "+bead+"\n"), `"number":12,`, `"number":12,"url":"https://github.com/o/plugins/pull/12",`, 1))
	// held for dk there, its line's release command runs in plugins: here it
	// would act on this repo's #12 (sdlc-f2km)
	open, err := os.ReadFile(w.dir + "/gh/pr-view-12")
	must(t, err)
	w.write("gh/pr-view-12", strings.Replace(string(open), "Did it.", "Do not merge; once he says go: ship it.", 1))
	got, err = w.sdlc("", "sweep")
	if line := regexp.MustCompile(`(?m)^plugins#12 .*it waits for dk: Do not merge; once he says go: ship it\.; ask dk in one line, and once he says go: cd '\S*/plugins' && sdlc merge 12 --dk '<his words>' --on \w+$`); err != nil || !line.MatchString(got) {
		t.Fatalf("the line of a PR held in plugins does not end with a release command that runs there: %v\n%s", err, got)
	}
	w.write("gh/pr-view-12", string(open))
	next := w.bd("create", "Build more", "--parent", epic, "--silent")
	// a PR in plugins whose rating calls for a Claude review gets it from
	// the sweep there, in its ask step, which then takes the PR's step once
	// more (sdlc-mjfj, sdlc-zrj3); GitHub not listing the review yet, the PR
	// waits for the next sweep and is not failed
	head := w.must(plugins, "git", "rev-parse", "HEAD")
	reviewed, err := os.ReadFile(w.dir + "/gh/pr-view-12")
	must(t, err)
	w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncopilot\t2999-10-21\n")
	w.write("gh/rating", "medium: it changes 60 lines of code")
	// its sdlc/review status is where the rating is read
	reviewed = []byte(strings.Replace(string(reviewed), green, green[:len(green)-1]+`,{"context":"sdlc/review","state":"SUCCESS"}]`, 1))
	w.write("gh/pr-view-12", strings.TrimSuffix(string(reviewed), "}")+`,"headRefOid":"`+strings.TrimSpace(head)+`"}`)
	w.write("answer", string(marshalOrPanic(map[string]any{"type": "result", "duration_ms": 12000, "total_cost_usd": 0.03, "result": `{"findings":0}`}))+"\n")
	w.script("claude", noPlugins+"cat > /dev/null\ncat \"$WORLD/answer\"")
	got, err = w.sdlc("", "sweep")
	if posted, _ := os.ReadFile(w.dir + "/gh/posted"); !strings.Contains(string(posted), "Review: claude/opus") || !strings.Contains(got, ": review: $0.03 0s, opus: 0 findings, posted on #12; waiting: GitHub does not list its Claude review yet\n") {
		t.Fatalf("the sweep left the PR in plugins with no Claude review: %v\n%s\nposted: %s", err, got, posted)
	}
	// unreviewed again, it is due a Claude review, which GitHub lists once
	// posted (pr-view-12.posted): the sweep posts it and, in the same step,
	// sees to the PR's finding and merges it. The fake lists a posted review
	// at once; no test reaches GitHub, which needs dk's token
	w.write("gh/pr-view-12.posted", strings.TrimSuffix(string(reviewed), "}")+`,"reviews":[{"author":{"login":"dkoosis"},"body":"Review: claude/opus via cli","state":"COMMENTED"}]}`)
	must(t, os.Remove(w.dir+"/gh/posted"))

	// its finding, left open, a builder answers in plugins before the
	// merge, as for a PR of plugins' own (sdlc-ldcv)
	w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
	unposted, listed := w.dir+"/gh/pr-view-12", w.dir+"/gh/pr-view-12.posted"
	before, err := os.ReadFile(unposted)
	must(t, err)
	after, err := os.ReadFile(listed)
	must(t, err)
	// the usage limit its builder hits in plugins is this sweep's too (sdlc-e5pl)
	w.script("claude", noPlugins+`case "$(cat)" in *"/sdlc:findings"*) `+usageLimited+`;; *) cat "$WORLD/answer";; esac`+"\n")
	if got, err = w.sdlc("", "sweep"); err != nil || !strings.Contains(got, "plugins#12 fix: x: not merged: #12 feat: x: waiting: "+usageLimit) || !strings.HasSuffix(got, "\n"+usageLimit+": "+usageSays) {
		t.Fatalf("the sweep does not end on the usage limit hit in plugins: %v\n%s", err, got)
	}
	_ = os.Remove(w.dir + "/gh/posted") // the review that sweep posted, undone
	w.write("gh/pr-view-12", string(before))
	w.write("gh/pr-view-12.posted", string(after))
	w.script("claude", noPlugins+`case "$(cat)" in *"/sdlc:findings"*) git rev-parse --show-toplevel > "$WORLD/answered"; echo '{}' > "$WORLD/gh/threads";; *) touch "$WORLD/built"; cat "$WORLD/answer";; esac`+"\n")
	// a PR the search matched that closes no bead of this repo is not merged
	other := `{"number":13,"title":"fix: y","url":"https://github.com/o/plugins/pull/13","headRefName":"y","baseRefName":"main","body":"Closes: zz-1\n"}`
	w.write("gh/elsewhere", strings.Replace(foreign, `"nodes":[`, `"nodes":[`+other+`,`, 1))
	got, err = w.sdlc("", "sweep")
	if err != nil || !strings.Contains(got, "plugins#12 fix: x: #12 feat: x: merged\n") || !strings.Contains(got, next+" Build more: building") {
		t.Fatalf("the sweep did not merge the PR in plugins and build the epic's next bead: %v\n%s", err, got)
	}
	if posted, _ := os.ReadFile(w.dir + "/gh/posted"); !strings.Contains(string(posted), "Review: claude/opus") {
		t.Errorf("the sweep merged the PR in plugins with no Claude review: %s\n%s", posted, got)
	}
	if b, _ := os.ReadFile(w.dir + "/answered"); !strings.Contains(string(b), "/plugins/.claude/worktrees/feat") {
		t.Errorf("no builder answered the finding in plugins: %q\n%s", b, got)
	}
	if strings.Contains(got, "plugins#13") {
		t.Errorf("the sweep saw to a PR that closes no bead of this repo:\n%s", got)
	}
	if got := w.bd("show", bead, "--json"); !strings.Contains(got, `"status": "closed"`) || !strings.Contains(got, "Merged as plugins#12: feat: x") {
		t.Errorf("the bead is open, or its close reason does not name the merge: %s", got)
	}

	// merged on GitHub, the PR leaves the open search and this repo's report closes the bead
	// the reopen only resets the fixture: this merge comes after it, so the
	// bead is not one reopened for another round
	w.bd("reopen", bead)
	w.write("gh/elsewhere", `[]`)
	w.write("gh/elsewhere-merged", strings.Replace(foreign, `"number":12,`, `"number":12,"mergedAt":"`+time.Now().Add(time.Second).UTC().Format(time.RFC3339)+`",`, 1))
	if got, _ := w.sdlc(""); !strings.Contains(got, "closed "+bead+": plugins#12 merged") {
		t.Errorf("the report did not close the bead of a PR merged in another repo:\n%s", got)
	}
	// a search that fails is named, as the banner may then offer a bead in review elsewhere
	w.write("gh/elsewhere", "HTTP 502")
	if got, err := w.start(); err != nil || !strings.Contains(got, "PRs in other repos unavailable") {
		t.Errorf("the banner does not say the other repos' PRs went unread: %v\n%s", err, got)
	}
	if got := w.bd("show", bead, "--json"); !strings.Contains(got, `"status": "closed"`) || !strings.Contains(got, "Merged as plugins#12: fix: x") {
		t.Errorf("the bead is open, or its close reason does not name the merge: %s", got)
	}
}

// A builder can ship its bead as a PR in a repo of another GitHub owner. The
// sweep's line gives that PR's URL and says it waits to be merged there. No
// sweep merges it, though a checkout of a repo of that name sits beside this
// one, nor builds the bead again while it is open, and a PR there that only
// names the bead in its title is not the bead's (sdlc-aeyw). The fake's
// search answers as GitHub's does; no test reaches GitHub, which needs dk's
// token, so the query was checked by hand against it.
func TestScenarioBeadPRUnderAnotherOwner(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	const url = "https://github.com/them/plugins/pull/12"
	found := func(title, closes string) string {
		return `[{"data":{"search":{"nodes":[{"number":12,"title":"` + title + `","url":"` + url + `","headRefName":"fix","baseRefName":"main","body":"Closes: ` + closes + `\n"}]}}}]`
	}
	w.must(w.dir, "git", "init", "-q", "plugins")

	w.write("shipped", found("after "+bead, bead+"9"))
	w.script("claude", noPlugins+"cat > /dev/null\ncp \"$WORLD/shipped\" \"$WORLD/gh/foreign\"\n")
	if got, err := w.sdlc("", "sweep"); err != nil || !strings.Contains(got, bead+" Build it: opus: no PR opened") || strings.Contains(got, url) {
		t.Fatalf("the sweep took a PR that does not close the bead for its own: %v\n%s", err, got)
	}

	w.write("shipped", found("fix: x", bead))
	w.write("gh/foreign", `[]`)
	got, err := w.sdlc("", "sweep")
	if err != nil || !strings.Contains(got, bead+" Build it: opus: shipped as "+url+", which waits to be merged there") || strings.Contains(got, "no PR opened") {
		t.Fatalf("the sweep does not name the PR under another owner: %v\n%s", err, got)
	}
	closing := regexp.MustCompile(`\n[^\n]*: ` + regexp.QuoteMeta(url) + ` fix: x: [^\n]+$`) // the last line names it (sdlc-cnj4)
	if !closing.MatchString(got) || !strings.HasSuffix(got, "under another GitHub owner") {
		t.Errorf("the closing line does not say why the PR it shipped is open:\n%s", got)
	}
	w.script("claude", noPlugins+"touch \"$WORLD/built\"\n")
	got, err = w.sdlc("", "sweep")
	if err != nil || exists(w.dir+"/built") || !strings.Contains(got, url+" fix: x: not merged: it waits to be merged there, under another GitHub owner\n") {
		t.Errorf("the next sweep built the bead again, or does not say why it left its PR: %v\n%s", err, got)
	}
	// the search of the owner's own repos timing out hides no PR the other found
	w.write("gh/elsewhere-slow", "")
	if got, _ := w.sdlc("", "sweep"); exists(w.dir+"/built") || !strings.Contains(got, url) {
		t.Errorf("one search timing out hid the PR the other found:\n%s", got)
	}
	must(t, os.Remove(w.dir+"/gh/elsewhere-slow"))
	// a builder stopped at its limit after it shipped has its PR named too
	w.write("gh/foreign", `[]`)
	w.bd("update", bead, "--status", "open", "--assignee", "")
	w.script("claude", noPlugins+"cat > /dev/null\ncp \"$WORLD/shipped\" \"$WORLD/gh/foreign\"\nexec sleep 1000\n")
	if got, err := w.sdlc("", "sweep", "--minutes", "0.01"); err != nil || !regexp.MustCompile(bead+` Build it: opus: stopped at the time limit.*; shipped as `+url+`, which waits to be merged there`).MatchString(got) {
		t.Errorf("a stopped builder's line does not name its PR: %v\n%s", err, got)
	} else if !closing.MatchString(got) {
		t.Errorf("the closing line does not name a stopped builder's PR:\n%s", got)
	}
	if calls := w.calls(); strings.Contains(calls, "pr merge") || strings.Contains(calls, "pr view 12") {
		t.Errorf("the sweep saw to a PR under another owner:\n%s", calls)
	}
}

// wordsWorld is a world whose epic's one bead names card.txt as its golden
// file and has merged as #11, which added card.txt's three lines; voice, when
// not "", is docs/voice.md on main. claude, as the cold reader, answers
// $WORLD/flags; as the checker it counts its run and closes the epic; as a
// builder it keeps the bead it was given.
func wordsWorld(t *testing.T, voice string, golden bool) (w *world, epic, id string) {
	t.Helper()
	w = newWorld(t)
	epic, id = w.epic()
	if golden {
		w.bd("update", id, "--acceptance", "It says \"Welcome back\".\nGolden: `card.txt`")
	}
	w.bd("close", id)
	if voice != "" {
		w.write("work/docs/voice.md", voice)
	}
	w.write("work/card.txt", "Welcome back\nYour notes are saved\nSee you soon\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "feat: the card greets the user (#11)")
	// another epic's PR adds lines to the same file, one with a line's text
	// this epic wrote, which are not this epic's to review
	w.write("work/card.txt", "Welcome back\nYour notes are saved\nSee you soon\nAnother epic's line\nWelcome back\n")
	w.git("commit", "-q", "-am", "feat: another epic's card line (#12)")
	w.git("push", "-q", "origin", "main")
	w.write("gh/pr-list-open", `[]`)
	w.write("gh/pr-list-merged", `[{"number":11,"title":"feat: the card greets the user","baseRefName":"main","body":"Closes: `+id+`\n"}]`)
	w.write("flags", `[{"line":"card.txt:2: Your notes are saved","why":"the guide never says notes","instead":"Your words are kept"}]`)
	w.script("claude", noPlugins+`p=$(cat)
case "$p" in "You read lines a client's user"*) echo x >> "$WORLD/word-reads"; printf %s "$p" > "$WORLD/words-prompt"; [ -e "$WORLD/read-fails" ] && exit 1
  printf '%s\n' "{\"type\":\"result\",\"total_cost_usd\":0.05,\"result\":$(jq -Rs . < "$WORLD/flags")}";;
"Check epic"*) echo x >> "$WORLD/checks"; bd close `+epic+` >/dev/null;;
*) echo "$p" | head -1 >> "$WORLD/built";; esac
`)
	return w, epic, id
}

// After an epic's last bead merges, in a repo with docs/voice.md, the
// sweep's epic check files one needs-dk bead under it listing each line its
// merged PRs added to the golden files its beads name, read cold against the
// voice file first; the epic waits on it, other beads still build, and once
// dk closes it the epic is checked and closes, with no second review.
func TestScenarioSweepReviewsWords(t *testing.T) {
	w, epic, _ := wordsWorld(t, "Hi, good to see you.\n", true)
	got, err := w.sdlc("", "sweep")
	var words *bead
	for _, b := range w.children(epic) {
		if isWords(b, epic) {
			words = &b
		}
	}
	title := "review the words " + epic + " shows the client's user (3 lines)"
	if err != nil || words == nil || words.Title != title || !strings.Contains(got, epic+" Ship it: opus: held for dk: "+words.ID+" "+title) {
		t.Fatalf("got %v\n%s\nwant the words review filed: %+v", err, got, words)
	}
	if !slices.Contains(words.Labels, "needs-dk") {
		t.Errorf("the review is not dk's: %v", words.Labels)
	}
	for _, want := range []string{"- card.txt:1: Welcome back\n", "- card.txt:2: Your notes are saved\n  flagged: the guide never says notes; it would read: Your words are kept\n", "- card.txt:3: See you soon\n", "cold read: $0.05, fable: flagged 1 of 3 lines"} {
		if !strings.Contains(words.Description, want) {
			t.Errorf("the review's body lacks %q:\n%s", want, words.Description)
		}
	}
	if strings.Contains(words.Description, "Another epic's line") || strings.Contains(words.Description, "card.txt:5") {
		t.Errorf("the review lists a line another epic wrote:\n%s", words.Description)
	}
	if p, _ := os.ReadFile(w.dir + "/words-prompt"); !strings.Contains(string(p), "Hi, good to see you.") || !strings.Contains(string(p), "card.txt:2: Your notes are saved") {
		t.Errorf("the cold read was not given the voice guide and the lines:\n%s", p)
	}
	if _, err := os.Stat(w.dir + "/checks"); err == nil {
		t.Errorf("the epic was checked while its words wait on dk:\n%s", got)
	}
	if s := w.bd("show", epic, "--json"); strings.Contains(s, `"status": "closed"`) || strings.Contains(s, `"status":"closed"`) {
		t.Errorf("the epic closed while its words wait on dk")
	}
	if st, err := w.sdlc("", "status"); err != nil || !strings.Contains(st, "\n"+epic+" waits on dk: review the words it shows the client's user (3 lines)") {
		t.Errorf("sdlc status: %v\n%s", err, st)
	}
	// no build waits on the words: a bead started by hand starts, and the sweep builds another
	started := w.bd("create", "Started by hand", "--parent", epic, "--silent")
	if out, err := w.sdlc("", "start", started); err != nil || !strings.Contains(out, "on branch "+started+"-") {
		t.Errorf("sdlc start with the words open: %v\n%s", err, out)
	}
	other := w.bd("create", "Other epic", "-t", "epic", "--description", "Goal: y.", "--silent")
	swept := w.bd("create", "Swept next", "--parent", other, "--silent")
	got, err = w.sdlc("", "sweep")
	if b, _ := os.ReadFile(w.dir + "/built"); err != nil || !strings.Contains(string(b), swept) {
		t.Errorf("the sweep did not build %s with the words open: %v\n%s\nbuilt: %s", swept, err, got, b)
	}
	// dk closes the review; the epic is checked and closes, with no second review
	w.bd("close", words.ID, started, swept, other)
	if got, err = w.sdlc("", "sweep"); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	if c, _ := os.ReadFile(w.dir + "/checks"); len(c) != 2 {
		t.Errorf("the epic was checked %d times once its words closed, want once:\n%s", len(c)/2, got)
	}
	n := 0
	for _, b := range w.children(epic) {
		if isWords(b, epic) {
			n++
		}
	}
	if r, _ := os.ReadFile(w.dir + "/word-reads"); n != 1 || len(r) != 2 {
		t.Errorf("%d reviews and %d reads, want one of each:\n%s", n, len(r)/2, got)
	}
}

// Once dk closes an epic's words review, a gap bead its checker files that
// adds a line to a golden file gets a second review listing that line
// alone, before the epic closes; when dk closes that one too, the epic is
// checked and closes with no third (sdlc-qxy1).
func TestScenarioSweepReviewsWordsAGapAdds(t *testing.T) {
	w, epic, id := wordsWorld(t, "Hi.\n", true)
	first := func() *bead {
		for _, b := range w.children(epic) {
			if isWords(b, epic) && b.Status != statusClosed {
				return &b
			}
		}
		return nil
	}
	got, err := w.sdlc("", "sweep")
	r := first()
	if err != nil || r == nil {
		t.Fatalf("want the first review filed: %v\n%s\n%+v", err, got, r)
	}
	w.bd("close", r.ID)
	// the checker files a gap bead the first time, and closes the epic after
	w.script("claude", noPlugins+`p=$(cat)
case "$p" in "You read lines a client's user"*) echo x >> "$WORLD/word-reads"; printf '%s\n' '{"type":"result","total_cost_usd":0.05,"result":"[]"}';;
"Check epic"*) echo x >> "$WORLD/checks"; if [ -e "$WORLD/gap" ]; then bd close `+epic+` >/dev/null; else bd create "Say goodbye" --parent `+epic+` --acceptance 'Golden: `+"`card.txt`"+`' --silent > "$WORLD/gap"; fi;;
*) echo "$p" | head -1 >> "$WORLD/built";; esac
`)
	if got, err = w.sdlc("", "sweep"); err != nil {
		t.Logf("sweep after the first review: %v\n%s", err, got)
	}
	gapID, _ := os.ReadFile(w.dir + "/gap")
	gap := strings.TrimSpace(string(gapID))
	if gap == "" {
		t.Fatalf("the checker filed no gap:\n%s", got)
	}
	// the gap merges as #13, adding one line to card.txt
	w.write("work/card.txt", "Welcome back\nYour notes are saved\nSee you soon\nAnother epic's line\nWelcome back\nGoodbye for now\n")
	w.git("commit", "-q", "-am", "feat: the card says goodbye (#13)")
	w.git("push", "-q", "origin", "main")
	w.write("gh/pr-list-merged", `[{"number":11,"title":"feat: the card greets the user","baseRefName":"main","body":"Closes: `+id+`\n"},{"number":13,"title":"feat: the card says goodbye","baseRefName":"main","body":"Closes: `+gap+`\n"}]`)
	w.bd("close", gap, "--force") // the sweep claimed it to build
	got, err = w.sdlc("", "sweep")
	second := first()
	title := "review the words " + epic + " shows the client's user (1 line)"
	if err != nil || second == nil || second.Title != title || !strings.Contains(got, "held for dk: "+second.ID+" "+title) {
		t.Fatalf("want a second review of the gap's line: %v\n%s\n%+v", err, got, second)
	}
	if !strings.Contains(second.Description, "- card.txt:6: Goodbye for now\n") || strings.Contains(second.Description, "card.txt:1:") {
		t.Errorf("the second review lists more than the gap's line:\n%s", second.Description)
	}
	if c, _ := os.ReadFile(w.dir + "/checks"); len(c) != 2 {
		t.Errorf("the epic was checked while the gap's words wait on dk:\n%s", got)
	}
	// dk closes it; no line is left unlisted, so the epic is checked and closes
	w.bd("close", second.ID)
	if got, err = w.sdlc("", "sweep"); err != nil {
		t.Fatalf("%v\n%s", err, got)
	}
	n := 0
	for _, b := range w.children(epic) {
		if isWords(b, epic) {
			n++
		}
	}
	if s := w.bd("show", epic, "--json"); n != 2 || !strings.Contains(s, `"closed"`) {
		t.Errorf("want two reviews and the epic closed, got %d:\n%s\n%s", n, got, s)
	}
}

// An epic that changed no line in a golden file, or a repo with no
// docs/voice.md, gets no words review and is checked as before; a cold read
// that fails still files the review, saying so, and the engine never
// writes docs/voice.md.
func TestScenarioSweepReviewsWordsOnlyWhereAClientReads(t *testing.T) {
	for name, c := range map[string]struct {
		voice  string
		golden bool
		merged string // the PR that merged the epic's bead, "" for #11, which wrote card.txt
	}{"no voice file": {"", true, ""}, "no golden file": {"Hi.\n", false, ""}, "golden file the epic left alone": {"Hi.\n", true, "13"}} {
		t.Run(name, func(t *testing.T) {
			w, epic, id := wordsWorld(t, c.voice, c.golden)
			if c.merged != "" {
				w.write("gh/pr-list-merged", `[{"number":`+c.merged+`,"title":"feat: x","baseRefName":"main","body":"Closes: `+id+`\n"}]`)
			}
			got, err := w.sdlc("", "sweep")
			if c, _ := os.ReadFile(w.dir + "/checks"); err != nil || len(c) != 2 || strings.Contains(got, "review the words") {
				t.Errorf("want the epic checked as before: %v\n%s", err, got)
			}
			if len(w.children(epic)) != 1 {
				t.Errorf("a bead was filed: %+v", w.children(epic))
			}
		})
	}
	t.Run("cold read fails", func(t *testing.T) {
		w, epic, _ := wordsWorld(t, "Hi.\n", true)
		w.write("read-fails", "")
		got, err := w.sdlc("", "sweep")
		var body string
		for _, b := range w.children(epic) {
			if isWords(b, epic) {
				body = b.Description
			}
		}
		if err != nil || !strings.Contains(body, "cold read failed") || !strings.Contains(body, "- card.txt:2: Your notes are saved\n") {
			t.Errorf("want the review filed with its lines and the failure: %v\n%s\nbody: %s", err, got, body)
		}
		if v := w.git("show", "origin/main:docs/voice.md"); v != "Hi." {
			t.Errorf("docs/voice.md changed: %q", v)
		}
	})
}

// The words review reads the lines of each of this repo's merged PRs that
// closed a bead, and only this repo's: a PR merged in another repo has that
// repo's number. A bd that cannot list the beads before the check holds the
// check, which would otherwise close the epic with no review.
func TestScenarioSweepReviewsWordsOfEachLocalPR(t *testing.T) {
	review := func(w *world, epic string) string {
		for _, b := range w.children(epic) {
			if isWords(b, epic) {
				return b.Description
			}
		}
		return ""
	}
	t.Run("a PR of the same number in another repo", func(t *testing.T) {
		w, epic, id := wordsWorld(t, "Hi.\n", true)
		// this repo's #11 is found only by the bead's own read; the merged list has another repo's #12
		w.write("gh/pr-list-merged", `[]`)
		w.write("gh/pr-list-all", `[{"number":11,"state":"MERGED","mergedAt":"2026-11-01T00:00:00Z","title":"feat: the card greets the user","headRefName":"x","body":"Closes: `+id+`\n"}]`)
		w.write("gh/elsewhere-merged", `[{"data":{"search":{"nodes":[{"number":12,"title":"feat: x","url":"https://github.com/o/plugins/pull/12","baseRefName":"main","body":"Closes: `+id+`\n"}]}}}]`)
		got, err := w.sdlc("", "sweep")
		if body := review(w, epic); err != nil || !strings.Contains(body, "- card.txt:3: See you soon\n") || strings.Contains(body, "Another epic's line") {
			t.Errorf("want only #11's lines: %v\n%s\nbody: %s", err, got, body)
		}
	})
	t.Run("two merged PRs close one bead", func(t *testing.T) {
		w, epic, id := wordsWorld(t, "Hi.\n", true)
		w.write("gh/pr-list-merged", `[{"number":11,"title":"feat: a","baseRefName":"main","body":"Closes: `+id+`\n"},{"number":12,"title":"feat: b","baseRefName":"main","body":"Closes: `+id+`\n"}]`)
		got, err := w.sdlc("", "sweep")
		if body := review(w, epic); err != nil || !strings.Contains(body, "- card.txt:1: Welcome back\n") || !strings.Contains(body, "- card.txt:4: Another epic's line\n") {
			t.Errorf("want both PRs' lines: %v\n%s\nbody: %s", err, got, body)
		}
	})
	t.Run("bd cannot list the beads", func(t *testing.T) {
		w, _, _ := wordsWorld(t, "Hi.\n", true)
		bd, err := exec.LookPath("bd")
		must(t, err)
		// the sweep's second full list is the one before the check
		w.script("bd", `case "$*" in "list --all --exclude-type event"*) echo x >> "$WORLD/lists"; [ "$(wc -l < "$WORLD/lists")" -eq 2 ] && { echo 'database is locked' >&2; exit 1; };; esac; exec `+bd+` "$@"`)
		got, _ := w.sdlc("", "sweep")
		if _, err := os.Stat(w.dir + "/checks"); err == nil || !strings.Contains(got, "words review not read: ") {
			t.Errorf("want the check held: %s", got)
		}
	})
}

// A PR dk merged on GitHub, with no banner since, leaves its bead open; the
// sweep closes it and does not build it (sdlc-sow.21), even while a session
// that has gone still holds it (sdlc-4ojl).
func TestScenarioSweepClosesMerged(t *testing.T) {
	w := newWorld(t)
	epic, bead := w.epic()
	w.must(w.work, "env", "BEADS_ACTOR=other-session", "bd", "update", bead, "--claim")
	w.write("gh/pr-list-merged", `[{"number":180,"title":"fix: assignee is \"nobody\"","baseRefName":"main","body":"Closes: `+bead+`\n"}]`)
	w.script("claude", noPlugins+`grep -q "^Build bead" && touch "$WORLD/built"
bd close `+epic+` >/dev/null`)
	got, err := w.sdlc("", "sweep")
	if want := "closed " + bead + ": #180 merged\n" + epic + " Ship it: checking\n" + epic + " Ship it: opus: closed\nno bead left to build"; err != nil || got != want {
		t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
	}
	if _, err := os.Stat(w.dir + "/built"); err == nil {
		t.Error("the sweep built a bead whose PR has merged")
	}
	if s := w.bd("show", bead, "--json"); !strings.Contains(s, `"closed"`) {
		t.Errorf("%s is still open:\n%s", bead, s)
	}
}

// An epic's sweep closes the merged bead under a closed bead under the epic,
// as triage's split leaves it, and does not build it again (sdlc-002o).
func TestScenarioSweepEpicClosesMergedUnderClosed(t *testing.T) {
	w := newWorld(t)
	epic, split := w.epic()
	half := w.bd("create", "Half of it", "--parent", split, "--silent")
	w.bd("close", split, "--force")
	w.write("gh/pr-list-merged", `[{"number":182,"title":"fix: half","baseRefName":"main","body":"Closes: `+half+`\n"}]`)
	w.script("claude", noPlugins+`grep -q "^Build bead" && touch "$WORLD/built"
bd close `+epic+` >/dev/null`)
	got, err := w.sdlc("", "sweep", epic)
	if err != nil || !strings.HasPrefix(got, "closed "+half+": #182 merged\n") {
		t.Fatalf("got %v\n%s\nwant %s closed first", err, got, half)
	}
	if exists(w.dir + "/built") {
		t.Error("the sweep built a bead whose PR has merged")
	}
	if s := w.bd("show", half, "--json"); !strings.Contains(s, `"status": "closed"`) {
		t.Errorf("%s is still open:\n%s", half, s)
	}
}

// A merged PR whose bead bd does not close holds back only that bead: the
// sweep says once what settles it, builds the others, those of the same epic
// included, never builds that bead again and never closes it with --force
// (sdlc-651u, sdlc-u00m).
func TestScenarioSweepBuildsBesideUnclosedMergedBead(t *testing.T) {
	bd, err := exec.LookPath("bd")
	must(t, err)
	for _, tc := range []struct {
		name string
		// setUp makes the merged bead and gives its id, the line the sweep
		// says of it and the beads it builds
		setUp func(w *world, epic, bead string) (merged, line string, built []string)
	}{
		{"an epic over an open question", func(w *world, epic, bead string) (string, string, []string) {
			q := w.bd("create", "Which one?", "--parent", epic, "-l", "needs-dk", "--silent")
			return epic, "#180 merged, but " + epic + " is not closed: 2 open child issue(s); finish or close " + bead + ", " + q + ", and sdlc then closes " + epic, []string{bead}
		}},
		{"a bead over its open child", func(w *world, epic, bead string) (string, string, []string) {
			q := w.bd("create", "Which one?", "--parent", bead, "-l", "needs-dk", "--silent")
			next := w.bd("create", "The next one", "--parent", epic, "--silent")
			return bead, "#180 merged, but " + bead + " is not closed: 1 open child issue(s); finish or close " + q + ", and sdlc then closes " + bead, []string{next}
		}},
		{"a bead an ended sweep left, behind an open blocker", func(w *world, epic, bead string) (string, string, []string) {
			on := w.bd("create", "First this", "--defer", "2099-01-01", "--silent")
			next := w.bd("create", "The next one", "--parent", epic, "--silent")
			w.bd("dep", "add", bead, on)
			w.bd("update", bead, "--status", "in_progress", "--assignee", "sweep-999999")
			return bead, "#180 merged, but " + bead + " is not closed: blocked by " + on + "; finish or close " + on + ", and sdlc then closes " + bead, []string{next}
		}},
		{"a close that fails", func(w *world, epic, bead string) (string, string, []string) {
			next := w.bd("create", "The next one", "--parent", epic, "--silent")
			w.write("close-fails", "")
			return bead, "database is locked; close it once bd's refusal is fixed: bd close " + bead, []string{next}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			epic, bead := w.epic()
			merged, line, want := tc.setUp(w, epic, bead)
			w.script("bd", `[ "$1" = close ] && echo "$*" >> "$WORLD/closes"
[ "$1" = close ] && [ -e "$WORLD/close-fails" ] && { echo 'database is locked' >&2; exit 1; }
exec `+bd+` "$@"`)
			w.write("gh/pr-list-merged", `[{"number":180,"title":"fix: x","baseRefName":"main","body":"Closes: `+merged+`\n"}]`)
			w.script("claude", noPlugins+`sed -n 's/^Build bead \([^ ]*\).*/\1/p' >> "$WORLD/built"`)
			read := func(name string) string {
				b, _ := os.ReadFile(filepath.Join(w.dir, name)) // none yet reads as empty
				return string(b)
			}
			got, _ := w.sdlc("", "sweep")
			if strings.Count(got, line+"\n") != 1 {
				t.Errorf("got\n%s\nwant once\n%s", got, line)
			}
			if built := strings.Fields(read("built")); !slices.Equal(built, want) {
				t.Errorf("built %q, want %q:\n%s", built, want, got)
			}
			if closes := read("closes"); closes == "" || strings.Contains(closes, "--force") {
				t.Errorf("bd close ran as\n%s", closes)
			}
			if s := w.bd("show", merged, "--json"); strings.Contains(s, `"status": "closed"`) {
				t.Errorf("%s is closed:\n%s", merged, s)
			}
		})
	}
}

// A sweep that merges a PR whose bead does not close says the PR merged, with
// why the bead is open, alone or in a batch, never that it did not merge
// (sdlc-ke3m).
func TestScenarioSweepMergesPRWithBlockedBead(t *testing.T) {
	bd, err := exec.LookPath("bd")
	must(t, err)
	one := func(t *testing.T) (*world, string) {
		t.Helper()
		w := newWorld(t)
		_, bead := w.epic()
		w.branch()
		w.write("gh/pr-view-7", pull(7, "What.\n\nCloses: "+bead+"\n"))
		w.write("gh/pr-list-open", `[{"number":7,"isDraft":false}]`)
		w.git("push", "-q", "origin", "feat:main")
		return w, bead
	}
	for _, tc := range []struct {
		name string
		// setUp makes PR 7 and gives its bead and the PR's line
		setUp func(t *testing.T) (w *world, bead, want string)
	}{
		{"an open blocker", func(t *testing.T) (*world, string, string) {
			t.Helper()
			w, bead := one(t)
			return w, bead, "#7 feat: x: merged; " + blockedBead(w, bead, "blocker") + "\n"
		}},
		{"a close that fails", func(t *testing.T) (*world, string, string) {
			t.Helper()
			w, bead := one(t)
			w.script("bd", `[ "$1" = close ] && { echo 'database is locked' >&2; exit 1; }
exec `+bd+` "$@"`)
			return w, bead, "#7 feat: x: merged; #7 merged, but " + bead + " is not closed: bd close " + bead
		}},
		{"an open blocker, in a batch", func(t *testing.T) (*world, string, string) {
			t.Helper()
			w, beads := batchWorld(t, green)
			return w, beads[2], "#7 feat: feat7: merged, on its batch's one CI run in #9; " + blockedBead(w, beads[2], "blocker") + "\n"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, bead, want := tc.setUp(t)
			got, err := w.sdlc("", "sweep", "-t", "0")
			if err != nil || !strings.Contains(got+"\n", want) || strings.Contains(got, "not merged") {
				t.Errorf("got %v\n%s\nwant\n%s", err, got, want)
			}
			if tc.name == "a close that fails" && !strings.Contains(got, "database is locked") {
				t.Errorf("bd's error is not said:\n%s", got)
			}
			if s := w.bd("show", bead, "--json"); strings.Contains(s, `"status": "closed"`) {
				t.Errorf("%s is closed:\n%s", bead, s)
			}
		})
	}
}

// When the merged PRs or the beads cannot be read, the sweep builds nothing:
// it cannot tell which bead's PR merged, and would build that bead again.
func TestScenarioSweepStopsWhenMergedUnread(t *testing.T) {
	bd, err := exec.LookPath("bd")
	must(t, err)
	for _, tc := range []struct{ name, fails, want string }{
		{"the merged PRs", "gh/merged-fails", "no bead built: merged PRs unavailable"},
		{"a merged PR", "gh/pr-view-180", "no bead built: a merged PR's bead is still open"},
		{"the beads", "list-fails", "no bead built: bd list"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			w.script("bd", `[ "$*" = "list --limit 0 --json" ] && [ -e "$WORLD/list-fails" ] && { echo 'database is locked' >&2; exit 1; }
exec `+bd+` "$@"`)
			w.write("gh/pr-list-merged", `[{"number":180,"title":"fix: x","baseRefName":"main","body":"Closes: `+bead+`\n"}]`)
			w.write(tc.fails, "not JSON")
			w.script("claude", noPlugins+`touch "$WORLD/built"`)
			got, _ := w.sdlc("", "sweep")
			if !strings.Contains(got, tc.want) || exists(w.dir+"/built") {
				t.Errorf("built %v, got\n%s\nwant %s", exists(w.dir+"/built"), got, tc.want)
			}
		})
	}
}

// A merged PR does not close a parent over its open children, and the refusal
// leaves its holder's claim (sdlc-4ojl). The sweep names the open child, not a
// close to run: once the child closes, sdlc closes the parent in the holder's
// name, since bd refuses one in any other (sdlc-jwvd).
func TestScenarioMergedParentStaysOpen(t *testing.T) {
	w := newWorld(t)
	epic, bead := w.epic()
	w.bd("update", epic, "--assignee", "sweep-1")
	w.write("gh/pr-list-merged", `[{"number":181,"title":"fix: y","baseRefName":"main","body":"Closes: `+epic+`\n"}]`)
	if got, _ := w.sdlc("", "sweep"); !strings.Contains(got, "#181 merged, but "+epic+" is not closed: 1 open child issue(s); finish or close "+bead+", and sdlc then closes "+epic+"\n") {
		t.Fatalf("got\n%s", got)
	}
	if s := w.bd("show", epic, "--json"); strings.Contains(s, `"status": "closed"`) || !strings.Contains(s, `"assignee": "sweep-1"`) {
		t.Errorf("%s closed over its open child, or lost its claim:\n%s", epic, s)
	}
}

// On Copilot's turn the sweep asks it as a reviewer, once: a review request,
// not a comment.
func TestScenarioSweepAsksCopilot(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", pullMedium(5, ""))
	got, err := w.sdlc("", "sweep", "-t", "0")
	if err != nil || !strings.HasPrefix(got+"\n", "#5 feat: x: asked copilot: it changes 1160 lines of code\n") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if c := w.calls(); strings.Count(c, "pr edit 5 --add-reviewer @copilot") != 1 || strings.Contains(c, "pr comment") || strings.Contains(c, "pr merge") {
		t.Errorf("the sweep did not ask copilot once as a reviewer; calls:\n%s", c)
	}
}

// GitHub can accept a review request and not record it. The sweep says so in
// place of "asked copilot", waits on copilot from its own ask, asking no one
// twice, and once 20 minutes have passed asks the next bot in turn (sdlc-sf2z).
func TestScenarioSweepPassesOverDroppedRequest(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/drops-requests", "")
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", strings.Replace(pullMedium(5, ""), "{", `{"url":"https://github.com/o/r/pull/5",`, 1))
	asks := w.dir + "/state/sdlc/asks.tsv"
	for _, tt := range []struct {
		name, want      string
		copilots, cubic int
	}{
		{"dropped", "#5 feat: x: GitHub dropped the review request to copilot: the next reviewer in turn gets it after ", 1, 0},
		{"10 minutes on", "#5 feat: x: ", 1, 0},
		{"21 minutes on", "#5 feat: x: asked cubic: ", 1, 1},
	} {
		if m, err := strconv.Atoi(strings.Fields(tt.name)[0]); err == nil { // the ask, moved back
			if data, _ := os.ReadFile(asks); !strings.HasPrefix(string(data), "https://github.com/o/r/pull/5\tcopilot\t") {
				t.Fatalf("the ask is not recorded: %q", data)
			}
			w.write("state/sdlc/asks.tsv", "https://github.com/o/r/pull/5\tcopilot\t"+time.Now().Add(-time.Duration(m)*time.Minute).UTC().Format(time.RFC3339)+"\n")
		}
		got, err := w.sdlc("", "sweep", "-t", "0")
		if err != nil || !strings.HasPrefix(got, tt.want) || strings.Contains(got, "asked copilot:") {
			t.Fatalf("%s: got %v\n%s\nwant %q", tt.name, err, got, tt.want)
		}
		c := w.calls()
		if a, b := strings.Count(c, "pr edit 5 --add-reviewer @copilot"), strings.Count(c, "pr comment 5 --body "+cubic.ask); a != tt.copilots || b != tt.cubic {
			t.Errorf("%s: copilot asked %d times, want %d; cubic %d, want %d; calls:\n%s", tt.name, a, tt.copilots, b, tt.cubic, c)
		}
	}
}

// A silent Copilot is passed over like the other bots: PR #5, Copilot's
// turn, requested three hours ago with no review, gets the turn of the bots
// left asked by the sweep, and nothing is benched; the ask's time is the
// timeline's review request (sdlc-sow.15, sdlc-sow.31).
func TestScenarioSweepPassesOverSilentCopilot(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	p := strings.TrimSuffix(pullMedium(5, ""), "}") + `,"reviewRequests":[{"login":"` + copilot.login + `"}]}`
	w.write("gh/pr-list-open", "["+p+"]")
	w.write("gh/pr-view-5", p)
	w.write("gh/requested", time.Now().Add(-3*time.Hour).UTC().Format(time.RFC3339)+"\n")
	got, err := w.sdlc("", "sweep", "-t", "0")
	if err != nil || !strings.HasPrefix(got, "#5 feat: x: asked cubic: ") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if c := w.calls(); !strings.Contains(c, "pr comment 5 --body "+cubic.ask) || strings.Contains(c, "--add-reviewer") {
		t.Errorf("the sweep did not ask cubic, or asked copilot again; calls:\n%s", c)
	}
	if _, err := os.Stat(w.dir + "/state/sdlc/benched.tsv"); err == nil {
		t.Error("copilot's silence wrote a bench")
	}
}

// One sweep merges two green PRs behind main: it brings each up to main,
// waits for its CI and merges it, though the first merge puts the second
// behind again (sdlc-pko). Head hN is PR N's; a merge puts every head behind
// main, and gh pr update-branch brings one up to it.
func TestScenarioSweepUpdatesBehind(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false},{"number":6,"isDraft":false}]`)
	for _, n := range []string{"5", "6"} {
		w.write("gh/pr-view-"+n, strings.Replace(pull(5, ""), `"number":5`, `"number":`+n+`,"headRefOid":"h`+n+`"`, 1))
	}
	w.write("gh/behind", "1\n")
	got, err := w.sdlc("", "sweep", "-t", "0")
	want := "#5 feat: x: bringing it up to main and waiting for its CI\n#5 feat: x: merged\n#6 feat: x: bringing it up to main and waiting for its CI\n#6 feat: x: merged\n"
	if err != nil || !strings.HasPrefix(got+"\n", want) {
		t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
	}
	c := w.calls()
	for _, call := range []string{"pr update-branch 5", "pr view 5 --json headRefOid", "pr checks 5 --json", "pr merge 5", "pr update-branch 6", "pr checks 6 --json", "pr merge 6"} {
		if !strings.Contains(c, call) {
			t.Errorf("gh was not asked %q; calls:\n%s", call, c)
		}
	}
}

// ciEndsOnBuild is gh, the fake, with CI on every PR that runs until a
// bead's builder has started, which touches $WORLD/built.
func ciEndsOnBuild(gh string) string {
	return strings.Replace(gh, `"pr comment")`, `"pr checks") if [ -e "$WORLD/built" ]; then echo '[{"name":"check","bucket":"pass"}]'; else echo '[{"name":"check","bucket":"pending"}]'; fi; exit 0;;
"pr comment")`, 1)
}

// A timed sweep builds while a PR it brought up to main waits for its CI,
// and comes back and merges it once that CI has run, as it does after a
// pushed fix (sdlc-neyr). #5's CI ends only once the bead's builder has
// started: a sweep that waits for it first builds nothing before its time
// is up.
func TestScenarioSweepBuildsWhileBringUpCIRuns(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	green5 := strings.Replace(pull(5, ""), `"number":5`, `"number":5,"headRefOid":"h5u","mergeable":"MERGEABLE"`, 1)
	w.write("gh/pr-view-5", strings.Replace(green5, "h5u", "h5", 1))
	w.write("gh/pr-view-5.updated", strings.Replace(green5, green, `[{"status":"IN_PROGRESS","conclusion":""}]`, 1))
	w.write("gh/pr-view-5-green", green5)
	w.write("gh/behind", "1\n")
	w.write("gh/behind-h5u", "0\n")
	w.script("gh", ciEndsOnBuild(fakes["gh"]))
	w.script("claude", noPlugins+`case "$(cat)" in *"Build bead"*) cp "$WORLD/gh/pr-view-5-green" "$WORLD/gh/pr-view-5"; touch "$WORLD/built";; esac`)
	got, _ := w.sdlc("", "sweep", "-t", "90s")
	building, merged := strings.Index(got, ": building, limit"), strings.Index(got, "#5 feat: x: merged\n")
	if !strings.HasPrefix(got, "#5 feat: x: bringing it up to main") || building < 0 || merged < building {
		t.Fatalf("want #5 brought up to main, then the bead built, then #5 merged:\n%s", got)
	}
}

// GitHub moves a PR's head a moment after gh pr update-branch returns. The
// sweep waits for the head to move before it watches checks, so the old
// head's green checks and its place behind main do not leave the PR waiting
// a sweep (sdlc-967p). Here the first read after the update still shows h5.
func TestScenarioSweepWaitsForNewHead(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", strings.Replace(pull(5, ""), `"number":5`, `"number":5,"headRefOid":"h5"`, 1))
	w.write("gh/behind", "1\n")
	// the update puts the moved head in pr-view-5.next, which the second view shows
	w.script("gh", strings.Replace(fakes["gh"], `f="$WORLD/gh/pr-view-$3"; sed "s/\"headRefOid\":\"h$3\"/\"headRefOid\":\"h$3u\"/" "$f" > "$f.u" && mv "$f.u" "$f";`,
		`sed 's/"h5"/"h5u"/' "$WORLD/gh/pr-view-5" > "$WORLD/gh/pr-view-5.next";`, 1))
	got, err := w.sdlc("", "sweep", "-t", "0")
	want := "#5 feat: x: bringing it up to main and waiting for its CI\n#5 feat: x: merged\n"
	if err != nil || !strings.HasPrefix(got+"\n", want) {
		t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
	}
}

// GitHub at times starts no CI on the head gh pr update-branch makes, so the
// required checks never report and the merge is refused. The sweep closes
// and reopens such a PR, which starts its CI, and merges it once CI is green
// (sdlc-x8n7). Here the new head h5u shows only sdlc's rating until reopened.
func TestScenarioSweepRestartsCI(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	green5 := strings.Replace(pull(5, ""), `"number":5`, `"number":5,"headRefOid":"h5u"`, 1)
	w.write("gh/pr-view-5", strings.Replace(green5, "h5u", "h5", 1))
	w.write("gh/pr-view-5.updated", strings.Replace(green5, green, `[{"context":"sdlc/review","state":"SUCCESS"}]`, 1))
	w.write("gh/pr-view-5.reopened", green5)
	w.write("gh/behind", "1\n")
	w.write("gh/behind-h5u", "0\n")
	w.env = append(w.env, "SDLC_CHECKS_WAIT=1s")
	got, err := w.sdlc("", "sweep", "-t", "0")
	want := "#5 feat: x: bringing it up to main and waiting for its CI\n#5 feat: x: no CI started on its new head: closed and reopened it to start it\n#5 feat: x: merged\n"
	if err != nil || !strings.HasPrefix(got+"\n", want) {
		t.Fatalf("got %v\n%s\nwant\n%s\ncalls:\n%s", err, got, want, w.calls())
	}
}

// A sweep that ran out of time after bringing a PR up to main restarted no
// CI, and the PR, no longer behind main, never took that path again: a head
// with no CI reads as running, so it waited forever (sdlc-o5na). A later
// sweep closes and reopens a PR level with main whose head is older than
// checksWait and shows no CI, when the repo's CI runs on every PR, and
// merges it once CI is green. A head first read less than that ago, or a
// repo whose CI does not run on PRs or runs only on some paths, is waited on
// as before.
func TestScenarioSweepRestartsStuckCI(t *testing.T) {
	old := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	onPRs := "on:\n  push:\n    branches: [main]\n  pull_request:\n"
	for name, c := range map[string]struct {
		at, workflow, wait string
		restarts, before   bool
	}{
		// a reopen that started no CI is not repeated: the PR goes to dk
		"a head restarted before": {at: old, workflow: onPRs, wait: "1s", before: true},
		"an old head":             {at: old, workflow: onPRs, wait: "1s", restarts: true},
		// a wait of a minute, so a slow machine does not age the head past it
		"a head first read a moment ago":              {at: time.Now().UTC().Format(time.RFC3339), workflow: onPRs, wait: "1m"},
		"a repo whose CI skips its PRs":               {at: old, workflow: "on:\n  push:\n    branches: [main]\n", wait: "1s"},
		"a repo whose CI runs on some paths":          {at: old, workflow: onPRs + "    paths: ['cmd/y/**']\n", wait: "1s"},
		"a repo that filters only its pushes by path": {at: old, workflow: "on:\n  push:\n    branches: [main]\n    paths: ['docs/**']\n  pull_request:\n", wait: "1s", restarts: true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			w.write("work/.github/workflows/check.yml", c.workflow)
			w.git("add", ".github")
			w.git("commit", "-q", "-m", "ci")
			w.git("push", "-q", "origin", "main")
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
			green5 := strings.Replace(pull(5, ""), `"number":5`, `"number":5,"headRefOid":"h5","mergeable":"MERGEABLE"`, 1)
			w.write("gh/pr-view-5", strings.Replace(green5, green, `[{"context":"sdlc/review","state":"SUCCESS"}]`, 1))
			w.write("gh/pr-view-5.reopened", green5)
			w.write("gh/first-status-h5", c.at+"\n")
			if c.before {
				w.write("state/sdlc/ci-restarted", "h4\nh5\n")
			}
			w.env = append(w.env, "SDLC_CHECKS_WAIT="+c.wait)
			// a sweep of -t 0 waits --replay for CI that runs (sdlc-5rqp)
			got, err := w.sdlc("", "sweep", "-t", "0", "--replay", "1s")
			want := "#5 feat: x: waiting for its CI, limit 1s\n#5 feat: x: skipped: CI is still running, and a sweep of -t 0 waits no longer: gh pr checks 5\n"
			switch {
			case c.restarts:
				want = "#5 feat: x: " + ciStuck + "\n#5 feat: x: merged\n"
			case c.before:
				want = "#5 feat: x: left for dk: no CI started on its head, though sdlc closed and reopened it: gh pr checks 5\n"
			}
			if err != nil || !strings.HasPrefix(got+"\n", want) {
				t.Fatalf("got %v\n%s\nwant\n%s\ncalls:\n%s", err, got, want, w.calls())
			}
			if closed := strings.Contains(w.calls(), "pr close 5"); closed != c.restarts {
				t.Errorf("closed #5: %v, want %v; calls:\n%s", closed, c.restarts, w.calls())
			}
		})
	}
}

// A PR whose CI fails once it is brought up to main goes to the builder to
// fix, and to dk, with why, only after fixRounds rounds of fixes fail.
func TestScenarioSweepUpdateFailsCI(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", pull(5, ""))
	w.write("gh/pr-view-5.next", strings.Replace(pull(5, ""), "SUCCESS", "FAILURE", 1))
	w.write("gh/behind", "1\n")
	w.script("gh", strings.Replace(fakes["gh"], `"pr update-branch") `, `"pr update-branch") rm "$WORLD/gh/behind"; `, 1))
	got, err := w.sdlc("", "sweep", "-t", "0")
	want := "#5 feat: x: bringing it up to main and waiting for its CI\n#5 feat: x: fixing its CI\n#5 feat: x: fixing its CI\n#5 feat: x: left for dk after 2 rounds of fixes: CI is failing: gh pr checks 5\n"
	if err != nil || !strings.HasPrefix(got+"\n", want) {
		t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
	}
	if strings.Contains(w.calls(), "pr merge") {
		t.Errorf("the sweep merged #5; calls:\n%s", w.calls())
	}
}

// A PR GitHub cannot bring up to main, for a conflict it had not yet
// marked, goes to the builder to bring up to main; once it has pushed, the
// sweep merges the PR as any other. One the builder cannot resolve is left
// open with the files in conflict named (sdlc-viza).
func TestScenarioSweepConflictGoesToBuilder(t *testing.T) {
	for name, c := range map[string]struct{ builder, want string }{
		"resolved": {
			builder: `rm "$WORLD/gh/update-fails" "$WORLD/gh/behind"`,
			want:    "#5 feat: x: bringing it up to main and waiting for its CI\n#5 feat: x: rebasing it onto main\n#5 feat: x: merged\n",
		},
		"not resolved": {
			builder: "exit 0",
			want:    "#5 feat: x: bringing it up to main and waiting for its CI\n#5 feat: x: rebasing it onto main\n#5 feat: x: bringing it up to main and waiting for its CI\n#5 feat: x: rebasing it onto main\n#5 feat: x: bringing it up to main and waiting for its CI\n#5 feat: x: left for dk after 2 rounds of fixes: conflicts with main: rebase feat onto main and push; files in conflict: cmd/x.go\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			// main changes the line feat changed, so the two conflict
			w.write("work/cmd/x.go", "package main\n// main\n")
			w.git("add", "-A")
			w.git("commit", "-q", "-m", "main")
			w.git("push", "-q", "origin", "main")
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
			w.write("gh/pr-view-5", pull(5, ""))
			w.write("gh/behind", "1\n")
			w.write("gh/update-fails", "")
			w.script("claude", noPlugins+"cat > /dev/null\n"+c.builder+"\n")
			got, err := w.sdlc("", "sweep", "-t", "0")
			if err != nil || !strings.HasPrefix(got+"\n", c.want) {
				t.Fatalf("got %v\n%s\nwant\n%s", err, got, c.want)
			}
			if merged := strings.Contains(w.calls(), "pr merge"); merged != (name == "resolved") {
				t.Errorf("merged #5: %v; calls:\n%s", merged, w.calls())
			}
		})
	}
}

// A PR whose rebase conflicts only in files marked sdlc-regen is rebased by
// the sweep, which runs their make target at each commit that conflicts, and
// merges once CI has run on the rebased commit, with no builder. Any other
// conflict, or a target that does not rebuild the file, goes to a builder in
// a clean worktree (sdlc-svc7).
func TestScenarioSweepRebuildsGeneratedFiles(t *testing.T) {
	const attrs, regen = "gen.lock sdlc-regen=lock\nnew.lock sdlc-regen=lock\n", "cat src/* > gen.lock; cp gen.lock new.lock"
	for name, c := range map[string]struct {
		attrs, target, ci string
		source            bool   // main changes a source feat changes too
		merge             string // feat holds a merge of main: clean, or edited by hand
		want              string
	}{
		"regenerated":      {attrs: attrs, target: regen, ci: "SUCCESS", want: "#5 feat: x: rebasing it onto main\n#5: rebased and pushed with no builder; rebuilt gen.lock\n#5 feat: x: merged\n"},
		"clean merge":      {attrs: attrs, target: regen, ci: "SUCCESS", merge: "clean", want: "#5 feat: x: rebasing it onto main\n#5: rebased and pushed with no builder; rebuilt gen.lock\n#5 feat: x: merged\n"},
		"edited merge":     {attrs: attrs, target: regen, merge: "edited"},
		"CI then fails":    {attrs: attrs, target: regen, ci: "FAILURE", want: "#5 feat: x: rebasing it onto main\n#5: rebased and pushed with no builder; rebuilt gen.lock\n#5 feat: x: fixing its CI\n"},
		"not marked":       {attrs: "gen.lock sdlc-regen\n", target: regen},
		"another file":     {attrs: attrs, target: regen, source: true},
		"target fails":     {attrs: attrs, target: "echo x > gen.lock; echo y > src/a; touch new; exit 1", want: "#5 feat: x: rebasing it onto main\n#5: its generated files are not rebuilt, so a builder rebases it: make lock failed"},
		"markers left":     {attrs: attrs, target: "true", want: "#5 feat: x: rebasing it onto main\n#5: its generated files are not rebuilt, so a builder rebases it: make lock left conflict markers in gen.lock\n"},
		"changes a source": {attrs: attrs, target: regen + "; echo y > src/a", want: "#5 feat: x: rebasing it onto main\n#5: its generated files are not rebuilt, so a builder rebases it: make lock changed src/a, which is not marked sdlc-regen\n"},
		"adds a file":      {attrs: attrs, target: regen + "; touch stray", want: "#5 feat: x: rebasing it onto main\n#5: its generated files are not rebuilt, so a builder rebases it: make lock changed stray, which is not marked sdlc-regen\n"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.env = append(w.env, "GIT_EDITOR=false") // dk's editor may be set where the sweep runs
			w.epic()
			commit := func(files ...string) {
				for i := 0; i < len(files); i += 2 {
					w.write("work/"+files[i], files[i+1])
				}
				w.git("add", "-A")
				w.git("commit", "-q", "-m", files[0])
			}
			commit("src/a", "a\n", "gen.lock", "a\n", ".gitattributes", c.attrs, "Makefile", "lock:\n\t"+c.target+"\n")
			w.git("push", "-q", "origin", "main")
			w.git("switch", "-q", "-c", "feat")
			commit("src/b", "b\n", "gen.lock", "a\nb\n") // each of the two conflicts
			commit("src/c", "c\n", "gen.lock", "a\nb\nc\n")
			if c.merge != "" {
				w.git("switch", "-q", "main")
				commit("notes", "main\n")
				w.git("switch", "-q", "feat")
				w.git("merge", "-q", "--no-ff", "--no-commit", "main")
				if c.merge == "edited" {
					w.write("work/src/kept", "k\n")
				}
				w.git("add", "-A")
				w.git("commit", "-q", "-m", "merge main")
			}
			w.git("push", "-q", "-u", "origin", "feat")
			old := w.git("rev-parse", "HEAD")
			w.git("switch", "-q", "main")
			if c.source {
				commit("src/b", "main\n", "gen.lock", "a\nmain\n")
			} else {
				commit("src/d", "d\n", "gen.lock", "a\nd\n")
			}
			w.git("push", "-q", "origin", "main")
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
			w.write("gh/ci", c.ci)
			// GitHub: green and in conflict at the old head; at a new one, no
			// conflict, and what CI said there once it was watched
			view := strings.Replace(pull(5, ""), "{", `{"headRefOid":"$at","mergeable":"$m",`, 1)
			view = strings.ReplaceAll(strings.Replace(view, "SUCCESS", "$ci", 1), `"`, `\"`)
			w.script("gh", `case "$1 $2" in
"pr view") at=$(git ls-remote origin refs/heads/feat | cut -f1); m=CONFLICTING ci=SUCCESS
  [ "$at" = `+old+` ] || { m=MERGEABLE; ci=FAILURE; [ -e "$WORLD/watched" ] && ci=$(cat "$WORLD/gh/ci"); }
  echo "`+view+`"; exit 0;;
"pr checks") echo watched >> "$WORLD/watched";;
esac
`+fakes["gh"])
			w.script("claude", noPlugins+"cat > /dev/null\n{ git status --porcelain; git rev-parse HEAD; } >> \"$WORLD/builder\"\n")
			got, err := w.sdlc("", "sweep", "-t", "0")
			if c.want == "" { // as for any conflict
				c.want = "#5 feat: x: rebasing it onto main\n#5 feat: x: rebasing it onto main\n"
			}
			if err != nil || !strings.HasPrefix(got+"\n", c.want) {
				t.Fatalf("got %v\n%s\nwant\n%s", err, got, c.want)
			}
			if strings.Contains(w.git("worktree", "list"), "sdlc-regen-") {
				t.Error("the rebase's own worktree is left")
			}
			builder, _ := os.ReadFile(w.dir + "/builder")
			if c.ci == "" {
				if !strings.HasPrefix(string(builder), old+"\n") {
					t.Errorf("the builder's worktree was not clean at the PR's head %s:\n%s", old, builder)
				}
				if at := w.git("ls-remote", "origin", "refs/heads/feat"); !strings.HasPrefix(at, old) {
					t.Errorf("the sweep pushed feat: %s", at)
				}
				return
			}
			if merged := c.ci == "SUCCESS"; strings.Contains(w.calls(), "pr merge") != merged || (len(builder) == 0) != merged {
				t.Errorf("want merged with no builder: %v; the builder saw %q; calls:\n%s", merged, builder, w.calls())
			}
			w.git("fetch", "-q", "origin")
			if lock := w.git("show", "origin/feat:gen.lock"); lock != "a\nb\nc\nd" {
				t.Errorf("gen.lock on the pushed branch is %q, want it built from every source", lock)
			}
			if lock := w.git("show", "origin/feat:new.lock"); lock != "a\nb\nc\nd" { // main never had it
				t.Errorf("new.lock on the pushed branch is %q, want it built from every source", lock)
			}
			if n := w.git("rev-list", "--count", "origin/main..origin/feat"); n != "2" || w.git("merge-base", "origin/main", "origin/feat") != w.git("rev-parse", "origin/main") {
				t.Errorf("feat is %s commits on main, want its 2 rebased", n)
			}
		})
	}
}

// A PR brought up to main may show no check at first: gh pr checks says so
// and exits, and the sweep waits for the check to show and finish, then
// merges the PR, not leaves it waiting (sdlc-bxi).
func TestScenarioSweepWaitsForChecksToShow(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", pull(5, ""))
	w.write("gh/pr-view-5.green", pull(5, ""))
	w.write("gh/behind", "1\n")
	// the update leaves the head with no check; the first ask finds none,
	// the second finishes and the head shows its green check
	g := strings.Replace(fakes["gh"], `"pr update-branch") `, `"pr update-branch") rm "$WORLD/gh/behind"; sed 's/"statusCheckRollup":[^]]*]/"statusCheckRollup":[]/' "$WORLD/gh/pr-view-5.green" > "$WORLD/gh/pr-view-5"; touch "$WORLD/gh/none"; `, 1)
	g = strings.Replace(g, `"pr comment")`, `"pr checks") [ -e "$WORLD/gh/none" ] && { rm "$WORLD/gh/none"; echo "no checks reported on the 'feat' branch" >&2; exit 1; }; cp "$WORLD/gh/pr-view-5.green" "$WORLD/gh/pr-view-5"; exit 0;;
"pr comment")`, 1)
	w.script("gh", g)
	got, err := w.sdlc("", "sweep", "-t", "0")
	want := "#5 feat: x: bringing it up to main and waiting for its CI\n#5 feat: x: merged\n"
	if err != nil || !strings.HasPrefix(got+"\n", want) {
		t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
	}
}

// A sweep passes over a silent bot: PR #3, cubic's turn, whose bot was
// asked three hours ago with no review, gets the turn of the bots left,
// copilot, asked, and benched.tsv gets no line; one asked ten minutes ago is
// waited on (sdlc-sow.4, sdlc-sow.31).
func TestScenarioSweepPassesOverSilentBot(t *testing.T) {
	for name, tt := range map[string]struct {
		ago  time.Duration
		want string
	}{
		"asked 3h ago":  {3 * time.Hour, "#3 feat: x: asked copilot: "},
		"asked 10m ago": {10 * time.Minute, "#3 feat: x: "},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			w.write("gh/pr-list-open", `[{"number":3,"isDraft":false}]`)
			w.write("gh/rating", "medium: it changes 60 lines of code")
			ask := fmt.Sprintf(`,"headRefOid":"abc","comments":[{"author":{"login":"dkoosis"},"body":%q,"createdAt":%q}]}`, cubic.ask, time.Now().Add(-tt.ago).UTC().Format(time.RFC3339))
			p := strings.Replace(pullMedium(3, ""), green, green[:len(green)-1]+`,{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
			w.write("gh/pr-view-3", strings.TrimSuffix(p, "}")+ask)
			got, err := w.sdlc("", "sweep", "-t", "0")
			if err != nil || !strings.HasPrefix(got, tt.want) {
				t.Fatalf("got %v\n%s\nwant %q", err, got, tt.want)
			}
			if asked := strings.Contains(w.calls(), "pr edit 3 --add-reviewer @copilot"); asked != (tt.ago > overdue) {
				t.Errorf("copilot asked: %v; calls:\n%s", asked, w.calls())
			}
			if _, err := os.Stat(w.dir + "/state/sdlc/benched.tsv"); err == nil {
				t.Error("cubic's silence wrote a bench")
			}
		})
	}
}

// With every bot benched, the sweep posts the Claude review itself, read in
// a worktree of the PR's head that it removes after, and leaves the sweep's
// checkout where it was; the read's cost goes to the sweep's spend. sdlc
// review --pr, the banner's step, posts it the same way, and on a PR rated
// none says so and reads nothing.
func TestScenarioSweepPostsClaudeReview(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	head := strings.TrimSpace(w.git("rev-parse", "feat"))
	w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncopilot\t2999-10-21\n")
	w.write("gh/pr-list-open", `[{"number":6,"isDraft":false}]`)
	w.write("gh/rating", "medium: it changes 60 lines of code")
	p := strings.Replace(pullMedium(6, ""), green, green[:len(green)-1]+`,{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
	w.write("gh/pr-view-6", strings.TrimSuffix(p, "}")+`,"headRefOid":"`+head+`"}`)
	e := marshalOrPanic(map[string]any{"type": "result", "duration_ms": 12000, "total_cost_usd": 0.03, "result": `{"findings":0}`})
	w.write("answer", string(e)+"\n")
	w.script("claude", noPlugins+`pwd > "$WORLD/cwd"
git worktree list --porcelain > "$WORLD/wt"
cat > /dev/null
[ -e "$WORLD/fail" ] && exit 1
cat "$WORLD/answer"`)
	got, err := w.sdlc("", "sweep", "-t", "0")
	if want := "#6 feat: x: review: $0.03 "; err != nil || !strings.HasPrefix(got, want) || !strings.Contains(got, "posted on #6") {
		t.Fatalf("got %v\n%s\nwant %q", err, got, want)
	}
	if posted, _ := os.ReadFile(w.dir + "/gh/posted"); !strings.Contains(string(posted), `"commit_id":"`+head+`"`) || !strings.Contains(string(posted), "Review: claude/opus") {
		t.Errorf("not claude's review on the PR's head: %s", posted)
	}
	cwd, _ := os.ReadFile(w.dir + "/cwd")
	if dir := strings.TrimSpace(string(cwd)); !strings.Contains(dir, "sdlc-review-") {
		t.Errorf("claude read %s, not a worktree of its own", dir)
	} else if _, err := os.Stat(dir); err == nil || strings.Contains(w.git("worktree", "list"), "sdlc-review-") {
		t.Errorf("the worktree %s is left behind", dir)
	}
	if list, _ := os.ReadFile(w.dir + "/wt"); !lockedTemp(string(list), "sdlc-review-") {
		t.Errorf("claude read a worktree tidy may remove, not a locked one:\n%s", list)
	}
	if b := strings.TrimSpace(w.git("branch", "--show-current")); b != "main" {
		t.Errorf("the sweep's checkout moved to %q", b)
	}
	if strings.Contains(w.calls(), "pr comment 6") {
		t.Errorf("a bot was asked; calls:\n%s", w.calls())
	}
	// each rewrites the gate after it posts: once as the PR is read, once after
	gates := func() int {
		return strings.Count(w.calls(), "statuses/"+head+" -f state=") - strings.Count(w.calls(), "context=sdlc/review")
	}
	if gates() < 2 {
		t.Errorf("the sweep did not rewrite the gate after it posted; calls:\n%s", w.calls())
	}
	was := gates()
	// The banner's step does the same by hand.
	if got, err := w.sdlc("", "review", "--pr", "6"); err != nil || !strings.Contains(got, "posted on #6") {
		t.Errorf("sdlc review --pr: got %v\n%s", err, got)
	}
	if gates() < was+2 {
		t.Errorf("sdlc review --pr did not rewrite the gate after it posted; calls:\n%s", w.calls())
	}
	// a review that fails removes its worktree too
	w.write("fail", "")
	if got, _ := w.sdlc("", "review", "--pr", "6"); strings.Contains(w.git("worktree", "list"), "sdlc-review-") {
		t.Errorf("a failed review left its worktree:\n%s\n%s", w.git("worktree", "list"), got)
	}
	must(t, os.Remove(w.dir+"/fail"))
	// on a PR rated none it says so, and claude does not run
	must(t, os.Remove(w.dir+"/cwd"))
	w.write("gh/rating", "none: it changes no code")
	if got, err := w.sdlc("", "review", "--pr", "6"); err != nil || strings.TrimSpace(got) != "#6 is rated none: no review" {
		t.Errorf("sdlc review --pr, rated none: got %v\n%s", err, got)
	}
	if exists(w.dir + "/cwd") {
		t.Error("claude ran on a PR rated none")
	}
	// a PR whose gate fails says what it waits for, as the gate does (sdlc-wzig)
	w.write("gh/pr-view-6", strings.TrimSuffix(strings.Replace(p, `"body":""`, `"body":"Do not merge: dk decides"`, 1), "}")+`,"headRefOid":"`+head+`"}`)
	want := "#6 sdlc/gate fails: ask dk in one line, then sdlc merge 6 --dk '<his words>': Do not merge: dk decides"
	if got, err := w.sdlc("", "review", "--pr", "6"); err != nil || !strings.Contains(got, want) {
		t.Errorf("sdlc review --pr with a failing gate: got %v\n%s\nwant %s", err, got, want)
	}
	// with the rating unread the gate is not rewritten: it says what GitHub holds
	w.write("gh/pr-view-6", strings.TrimSuffix(strings.Replace(p, `"context":"sdlc/review","state":"SUCCESS"}`, `"context":"sdlc/review","state":"SUCCESS"},{"context":"sdlc/gate","state":"FAILURE"}`, 1), "}")+`,"headRefOid":"`+head+`"}`)
	w.write("gh/gate", "waits for what GitHub holds")
	w.write("gh/rating-fails", "")
	if got, _ := w.sdlc("", "review", "--pr", "6"); !strings.Contains(got, "#6 sdlc/gate fails: waits for what GitHub holds") {
		t.Errorf("sdlc review --pr, rating unread: got\n%s", got)
	}
}

// cubic's limit notice on its turn's PR benches it, with its day and the
// notice's first line, and the PR goes to the next bot in turn, which is
// asked.
func TestScenarioSweepBenchesOnLimitNotice(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":6,"isDraft":false}]`)
	w.write("gh/rating", "medium: it changes 60 lines of code")
	at := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	notice := "cubic can't start this review because your workspace has reached its monthly review limit.\n\nReviews resume on 23 October 2999."
	comments := fmt.Sprintf(`,"headRefOid":"abc","comments":[{"author":{"login":"dkoosis"},"body":%q,"createdAt":%q},{"author":{"login":"cubic-dev-ai"},"body":%q,"createdAt":%q}]}`, cubic.ask, at, notice, at)
	p := strings.Replace(pull(6, ""), green, green[:len(green)-1]+`,{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
	w.write("gh/pr-view-6", strings.TrimSuffix(p, "}")+comments)
	got, err := w.sdlc("", "sweep", "-t", "0")
	if want := "#6 feat: x: cubic benched until 2999-10-23; asked copilot: "; err != nil || !strings.HasPrefix(got, want) {
		t.Fatalf("got %v\n%s\nwant %q", err, got, want)
	}
	if data, _ := os.ReadFile(w.dir + "/state/sdlc/benched.tsv"); string(data) != "cubic\t2999-10-23\tcubic can't start this review because your workspace has reached its monthly review limit.\n" {
		t.Errorf("bench file: %q", data)
	}
	if c := w.calls(); !strings.Contains(c, "pr edit 6 --add-reviewer @copilot") {
		t.Errorf("copilot was not asked; calls:\n%s", c)
	}
}

// A green PR refused for a finding with no reply is given to the builder to
// answer, then read again: merged once the finding is answered, and left for
// dk, with merge's reason, after two rounds that leave it refused.
func TestScenarioSweepAnswersFindings(t *testing.T) {
	open := `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`
	for name, tt := range map[string]struct{ answers, want string }{
		"answered":     {"echo '{}' > \"$WORLD/gh/threads\"\n", "#5 feat: x: answering its review\n#5 feat: x: merged\n"},
		"not answered": {"", "#5 feat: x: answering its review\n#5 feat: x: answering its review\n#5 feat: x: left for dk after 2 rounds of fixes: the finding on cmd/x.go by cubic-dev-ai has no reply and is not resolved\n"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
			w.write("gh/pr-view-5", pull(5, ""))
			w.write("gh/threads", open)
			w.script("claude", noPlugins+"cat >> \"$WORLD/prompt\"\ngit branch --show-current >> \"$WORLD/prompt\"\n"+tt.answers)
			got, err := w.sdlc("", "sweep", "-t", "0")
			if err != nil || !strings.HasPrefix(got+"\n", tt.want) {
				t.Fatalf("got %v\n%s\nwant\n%s", err, got, tt.want)
			}
			p, _ := os.ReadFile(w.dir + "/prompt")
			if rounds := strings.Count(tt.want, "answering"); strings.Count(string(p), "/sdlc:findings") != rounds || strings.Count(string(p), "changes.feat\n") != rounds {
				t.Errorf("the builder was not run %d times on the PR's branch with the findings prompt: %s", rounds, p)
			}
			if !strings.Contains(string(p), "stops at 90 minutes or $5,") {
				t.Errorf("the builder was not told the limits it runs under: %s", p)
			}
		})
	}
}

// A fix round's wait for CI ends: sdlc/gate left pending is not CI, so a PR
// whose CI passed is read again at once; CI that runs on is waited on for
// --replay at most. The fake gh's --watch, as the real one does, waits on
// the gate too (sdlc-1w03).
func TestScenarioSweepFixRoundStopsWaitingOnCI(t *testing.T) {
	open := `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`
	for name, checks := range map[string]string{
		"the gate stays pending": `[{"name":"check","bucket":"pass"},{"name":"sdlc/gate","bucket":"pending"}]`,
		"CI runs past --replay":  `[{"name":"check","bucket":"pending"},{"name":"sdlc/gate","bucket":"pending"}]`,
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
			w.write("gh/pr-view-5", pull(5, ""))
			w.write("gh/threads", open)
			w.write("gh/checks", checks)
			w.script("gh", strings.Replace(fakes["gh"], `"pr comment")`, `"pr checks") case "$*" in *--watch*) sleep 30;; *) cat "$WORLD/gh/checks";; esac; exit 0;;
"pr comment")`, 1))
			w.script("claude", noPlugins+"cat > /dev/null\necho '{}' > \"$WORLD/gh/threads\"\n")
			began := time.Now()
			got, err := w.sdlc("", "sweep", "-t", "0", "--replay", "2s")
			if want := "#5 feat: x: answering its review\n#5 feat: x: merged\n"; err != nil || !strings.HasPrefix(got+"\n", want) {
				t.Fatalf("got %v\n%s\nwant\n%s", err, got, want)
			}
			if took := time.Since(began); took > 20*time.Second {
				t.Errorf("the sweep waited %s on CI, want it to move on", took.Round(time.Second))
			}
		})
	}
}

// A PR's fix builder waits for one of the machine's builder slots, as
// build's do: it runs once one frees, and with none free by the sweep's
// end the PR waits for the next pass, not for dk (sdlc-vcgj).
func TestScenarioSweepFixWaitsForSlot(t *testing.T) {
	for name, tt := range map[string]struct {
		free  time.Duration // when one slot frees; 0, never
		t     string
		built bool
		want  string
	}{
		"a slot frees":    {free: 3 * time.Second, t: "30s", built: true, want: "#5 feat: x: answering its review\n#5 feat: x: waiting: its fix is pushed"},
		"no slot by then": {t: "3s", want: "#5 feat: x: waiting: all 5 builder slots on this machine are held, by other sweeps or sdlc health, until the sweep's time was up; its next pass answers it\n"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
			w.write("gh/pr-view-5", pull(5, ""))
			w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
			// only the fix's builder, not the epic's bead's, marks it built
			w.script("claude", noPlugins+"grep -q /sdlc:findings || exit 0\ntouch \"$WORLD/built\"\necho '{}' > \"$WORLD/gh/threads\"\n")
			dir := filepath.Join(w.dir, "state", "sdlc", "builders")
			must(t, os.MkdirAll(dir, 0o755))
			var held []*os.File
			for k := 1; k <= machineBuilders; k++ {
				f, err := os.OpenFile(filepath.Join(dir, "slot-"+strconv.Itoa(k)+".lock"), os.O_CREATE|os.O_RDWR, 0o644)
				must(t, err)
				must(t, syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB))
				held = append(held, f)
			}
			t.Cleanup(func() {
				for _, f := range held {
					_ = f.Close()
				}
			})
			if tt.free > 0 {
				time.AfterFunc(tt.free, func() { _ = held[0].Close() })
			}
			got, _ := w.sdlc("", "sweep", "-t", tt.t)
			if !strings.HasPrefix(got+"\n", tt.want) || strings.Contains(got, "left for dk") {
				t.Errorf("got\n%s\nwant it to begin\n%s", got, tt.want)
			}
			if _, err := os.Stat(w.dir + "/built"); (err == nil) != tt.built {
				t.Errorf("the fix builder ran: %v, want %v", err == nil, tt.built)
			}
		})
	}
}

// A fix waiting for a slot holds up no other PR's step: the PRs after it
// in the pass are stepped first (sdlc-vcgj).
func TestScenarioSweepFixWaitsAfterOtherPRs(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false},{"number":6,"isDraft":false}]`)
	w.write("gh/pr-view-5", strings.Replace(pull(5, ""), "SUCCESS", "FAILURE", 1))
	w.write("gh/pr-view-6", pull(6, ""))
	w.script("claude", noPlugins+"cat > /dev/null\n")
	holdSlots(t, w, machineBuilders)
	got, _ := w.sdlc("", "sweep", "-t", "3s")
	merged, waiting := strings.Index(got, "#6 feat: x: merged"), strings.Index(got, "#5 feat: x: waiting: all 5 builder slots")
	if merged < 0 || waiting < merged {
		t.Errorf("want #6 merged, then #5 waiting for a slot:\n%s", got)
	}
}

// A PR whose CI keeps failing holds up neither the green PRs after it nor
// the beads: its fix waits until every other PR has had its step, and a
// timed sweep gives it one round before it builds, then comes back to it,
// even when main's red builds nothing (sdlc-vejz).
func TestScenarioSweepFailingCIHoldsUpNothing(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false},{"number":6,"isDraft":false}]`)
	w.write("gh/pr-view-5", strings.Replace(pull(5, ""), "SUCCESS", "FAILURE", 1))
	w.write("gh/pr-view-6", pull(6, ""))
	w.script("claude", noPlugins+"cat > /dev/null\n") // its fixes never turn #5 green
	got, _ := w.sdlc("", "sweep", "-t", "60s")
	merged, fixing, building := strings.Index(got, "#6 feat: x: merged"), strings.Index(got, "#5 feat: x: fixing its CI"), strings.Index(got, ": building, limit")
	if merged < 0 || fixing < merged || building < fixing {
		t.Fatalf("want #6 merged, then #5's fix, then a bead built:\n%s", got)
	}
	if n := strings.Count(got[:building], "#5 feat: x: fixing its CI"); n != 1 {
		t.Errorf("#5 had %d rounds of fixes before the bead built, want 1:\n%s", n, got)
	}

	t.Run("main is red", func(t *testing.T) {
		w := newWorld(t)
		w.epic()
		w.branch()
		w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
		w.write("gh/pr-view-5", strings.Replace(pull(5, ""), "SUCCESS", "FAILURE", 1))
		w.write("gh/run-list", `[{"databaseId":41,"conclusion":"failure"}]`)
		w.write("gh/run-view-41", `{"jobs":[{"name":"test","conclusion":"failure"}]}`)
		// the fix's CI is still running when the build halts, and passes
		// on the sweep's second read of its checks
		w.write("gh/pr-view-5-green", pull(5, ""))
		w.script("claude", noPlugins+"cat > /dev/null\n"+`printf '%s' '`+strings.Replace(pull(5, ""), green, `[{"status":"IN_PROGRESS","conclusion":""}]`, 1)+`' > "$WORLD/gh/pr-view-5"`+"\n")
		w.script("gh", strings.Replace(fakes["gh"], `"pr comment")`, `"pr checks") if [ -e "$WORLD/ci-read" ]; then cp "$WORLD/gh/pr-view-5-green" "$WORLD/gh/pr-view-5"; echo '[{"name":"check","bucket":"pass"}]'; else touch "$WORLD/ci-read"; echo '[{"name":"check","bucket":"pending"}]'; fi; exit 0;;
"pr comment")`, 1))
		got, _ := w.sdlc("", "sweep", "-t", "60s")
		if !strings.Contains(got, "#5 feat: x: merged\n") || !strings.HasSuffix(got, "no bead built: main is red: test fails") {
			t.Fatalf("want #5 merged once its fix is green, though main's red builds nothing:\n%s", got)
		}
	})
}

// The builder works on the PR's branch as GitHub holds it: a commit pushed
// there since, as update-branch's merge, is on the checkout it is given.
func TestScenarioSweepFixesTheBranchAsPushed(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.git("switch", "-q", "feat")
	w.write("work/cmd/y.go", "package main\n")
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "pushed since")
	w.git("push", "-q", "origin", "feat")
	w.git("reset", "-q", "--hard", "HEAD~1")
	w.git("switch", "-q", "main")
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", pull(5, ""))
	w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
	w.script("claude", noPlugins+"cat > /dev/null\ngit log -1 --format=%s >> \"$WORLD/seen\"\n")
	if _, err := w.sdlc("", "sweep", "-t", "0"); err != nil {
		t.Fatal(err)
	}
	if seen, _ := os.ReadFile(w.dir + "/seen"); !strings.HasPrefix(string(seen), "pushed since\n") {
		t.Errorf("the builder saw the branch at %q, want the commit pushed since", seen)
	}
}

// A builder stopped mid-rebase, on a conflict, leaves the sweep back on main
// with no rebase in progress, so the PRs and beads after it go on; so does a
// sweep stopped by SIGTERM while the builder is mid-rebase.
func TestScenarioSweepAbortsAStuckRebase(t *testing.T) {
	for name, stop := range map[string]string{"the builder fails": "exit 1", "the sweep is stopped": "kill -TERM $PPID; sleep 10"} {
		t.Run(name, func(t *testing.T) { sweepStuckRebase(t, stop) })
	}
}

func sweepStuckRebase(t *testing.T, stop string) {
	t.Helper()
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", pull(5, ""))
	w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
	w.script("claude", noPlugins+`cat > /dev/null
git switch -q -c side main && echo a > c.txt && git add c.txt && git commit -qm a
git switch -q feat && echo b > c.txt && git add c.txt && git commit -qm b
git rebase -q side 2> /dev/null
`+stop+"\n")
	_, _ = w.sdlc("", "sweep", "-t", "0") // a stopped sweep ends in error
	if b := w.git("branch", "--show-current"); b != "main" {
		t.Errorf("the sweep ended on %q, want main", b)
	}
	if _, err := os.Stat(w.work + "/.git/rebase-merge"); err == nil {
		t.Error("a rebase is still in progress")
	}
}

// A branch switch that git refuses halfway, as loto's reference-transaction
// hook does while a peer shares the checkout, leaves main as it was: the
// sweep switches in the PR's worktree, not the main checkout (sdlc-lfq,
// sdlc-i5kk.1).
func TestScenarioSweepRestoresMainWhenSwitchRefused(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", pull(5, ""))
	w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
	// origin's feat is a commit ahead of the local branch, so the switch
	// writes the local branch's older tree before the hook refuses it
	w.git("switch", "-q", "feat")
	w.write("work/cmd/x.go", "package main\n// newer\n")
	w.git("commit", "-q", "-am", "newer")
	w.git("push", "-q", "origin", "feat")
	w.git("reset", "-q", "--hard", "HEAD~1")
	w.git("switch", "-q", "main")
	w.script("hooks/reference-transaction", `[ "$1" = prepared ] && grep -q 'ref:refs/heads/feat HEAD' && { echo '✗ ref-refused' >&2; exit 1; }
exit 0`)
	w.git("config", "core.hooksPath", w.dir+"/bin/hooks")
	head := w.git("rev-parse", "HEAD")
	got, err := w.sdlc("", "sweep", "-t", "0")
	if err != nil || !strings.Contains(got, "switch -q feat: exit status 128") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if st, now, on := w.git("status", "--porcelain", "--untracked-files=no"), w.git("rev-parse", "HEAD"), w.git("branch", "--show-current"); st != "" || now != head || on != "main" {
		t.Errorf("main was not left as it was: on %s at %s, want %s; status:\n%s\nsweep:\n%s", on, now, head, st, got)
	}
	if st := w.must(w.work+"/.claude/worktrees/feat", "git", "status", "--porcelain", "--untracked-files=no"); st != "" {
		t.Errorf("the refused switch left the PR's worktree changed:\n%s", st)
	}
}

// A sweep leaves a PR whose branch another session has checked out in a
// worktree of its own, as git switch in the main checkout did, and runs no
// builder there (sdlc-i5kk.1).
func TestScenarioSweepLeavesBranchCheckedOutElsewhere(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", pull(5, ""))
	w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
	w.git("worktree", "add", "-q", w.dir+"/session", "feat")
	w.script("claude", noPlugins+`pwd >> "$WORLD/ran"`)
	got, err := w.sdlc("", "sweep", "-t", "0")
	if err != nil || !strings.Contains(got, "its branch is checked out in "+w.dir+"/session") {
		t.Fatalf("got %v\n%s", err, got)
	}
	if b, _ := os.ReadFile(w.dir + "/ran"); len(b) > 0 {
		t.Errorf("a builder ran in %s", b)
	}
	// an agent's worktree outside .claude/worktrees, clean and quiet an
	// hour, is taken over as one inside it is: #1348 and #1359 were left
	// for dk until it was removed by hand (sdlc-10su)
	outside := w.dir + "/session"
	outGit := w.must(outside, "git", "rev-parse", "--absolute-git-dir")
	aged := time.Now().Add(-2 * time.Hour)
	for _, f := range []string{outside, outGit + "/HEAD", outGit + "/index", outGit + "/logs/HEAD"} {
		if err := os.Chtimes(f, aged, aged); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	if got, _ = w.sdlc("", "sweep", "-t", "0"); !strings.Contains(got, "#5 feat: x: answering its review") {
		t.Errorf("a sweep did not take over a worktree outside .claude/worktrees quiet two hours:\n%s", got)
	}
	if b, _ := os.ReadFile(w.dir + "/ran"); !strings.Contains(string(b), outside) {
		t.Errorf("the builder ran in %q, want %s\n%s", b, outside, got)
	}
	if err := os.Remove(w.dir + "/ran"); err != nil {
		t.Fatal(err)
	}

	// the main checkout is never taken, however quiet
	w.git("worktree", "remove", outside)
	w.git("switch", "-q", "feat")
	mainGit := w.must(w.work, "git", "rev-parse", "--absolute-git-dir")
	for _, f := range []string{w.work, mainGit + "/HEAD", mainGit + "/index", mainGit + "/logs/HEAD"} {
		if err := os.Chtimes(f, aged, aged); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	got, _ = w.sdlc("", "sweep", "-t", "0")
	if !strings.Contains(got, "its branch is checked out in "+w.work+", the main checkout") {
		t.Errorf("a sweep did not name the main checkout as never taken:\n%s", got)
	}
	if b, _ := os.ReadFile(w.dir + "/ran"); len(b) > 0 {
		t.Errorf("a builder ran in the main checkout, %s\n%s", b, got)
	}
	w.git("switch", "-q", "main")
	w.git("worktree", "add", "-q", outside, "feat")

	// a session's worktree among .claude/worktrees is left while the
	// session may work in it, and taken over once it has been quiet an
	// hour: a PR another session opened sat open until its findings were
	// answered by hand (sdlc-ldcv)
	w.git("worktree", "remove", w.dir+"/session")
	tree := w.work + "/.claude/worktrees/session"
	w.git("worktree", "add", "-q", tree, "feat")
	got, err = w.sdlc("", "sweep", "-t", "0")
	if err != nil || !strings.Contains(got, "its branch is checked out in "+tree+", where a session worked ") {
		t.Fatalf("a sweep did not leave a session's worktree it worked in just now: %v\n%s", err, got)
	}
	gitDir := w.must(tree, "git", "rev-parse", "--absolute-git-dir")
	old := time.Now().Add(-2 * time.Hour)
	for _, f := range []string{tree, gitDir + "/HEAD", gitDir + "/index", gitDir + "/logs/HEAD"} {
		if err := os.Chtimes(f, old, old); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	// a file the session writes and has not added keeps it the session's
	w.write("work/.claude/worktrees/session/sub/new.go", "package sub\n")
	if got, _ = w.sdlc("", "sweep", "-t", "0"); !strings.Contains(got, "which holds changes not committed") {
		t.Errorf("a sweep took over a session's worktree with a file not added:\n%s", got)
	}
	if err := os.RemoveAll(tree + "/sub"); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(tree, old, old); err != nil {
		t.Fatal(err)
	}
	if got, _ = w.sdlc("", "sweep", "-t", "0"); !strings.Contains(got, "#5 feat: x: answering its review") {
		t.Errorf("a sweep did not take over a session's worktree quiet two hours:\n%s", got)
	}
	if b, _ := os.ReadFile(w.dir + "/ran"); !strings.Contains(string(b), "/.claude/worktrees/session") {
		t.Errorf("the builder ran in %q, want the session's worktree\n%s", b, got)
	}
	// the session back at work there once the sweep's builder has exited
	// holds it again (sdlc-g9xe)
	now := time.Now()
	if err := os.Chtimes(tree, now, now); err != nil {
		t.Fatal(err)
	}
	if got, _ = w.sdlc("", "sweep", "-t", "0"); !strings.Contains(got, "its branch is checked out in "+tree+", where a session worked ") {
		t.Errorf("a sweep took over a worktree a session worked in after its builder left:\n%s", got)
	}
}

// A sweep stopped by SIGTERM, or by SIGHUP as its session quits, while its
// builder has left changes stops on them, kept on the builder's branch in
// its worktree: a cancelled git status is not read as a clean tree
// (sdlc-8okz.4). The next sweep commits them there, notes the bead and
// builds on from them (sdlc-5290).
func TestScenarioSweepStopsOnChangesAfterCancel(t *testing.T) {
	for _, sig := range []string{"TERM", "HUP"} {
		t.Run(sig, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			w.script("claude", noPlugins+`[ -e "$WORLD/second" ] && { cat > "$WORLD/prompt"; exit 0; }
touch "$WORLD/second"; cat > /dev/null
git switch -q -c `+bead+`-it
echo '// unsaved' >> main.go
printf '%s\n' '{"type":"assistant","message":{"content":[{"type":"text","text":"Step 1 of 2: writing the test."}]}}'
kill -`+sig+` $PPID; sleep 10
`)
			got, _ := w.sdlc("", "sweep") // a stopped sweep ends in error
			if !strings.Contains(got, "stopped: the builder left uncommitted changes") {
				t.Fatalf("the sweep did not stop on the builder's changes:\n%s", got)
			}
			tree := w.work + "/.claude/worktrees/" + bead + "-build-it"
			if b := w.must(tree, "git", "branch", "--show-current"); b != bead+"-it" {
				t.Errorf("the builder's worktree is on %q, want the builder's branch", b)
			}
			got, err := w.sdlc("", "sweep", bead)
			if err != nil || strings.Contains(got, "has uncommitted changes") {
				t.Fatalf("the next sweep did not take the bead up: %v\n%s", err, got)
			}
			if msg := w.must(tree, "git", "log", "-1", "--format=%s", "--", "main.go"); msg != "wip: "+bead+" "+sweepEnded {
				t.Errorf("the builder's change is in %q, want the wip commit", msg)
			}
			// what the builder last said holds " of 2: ", which a note that
			// starts with the stop and a comma would count toward stopped twice
			if notes := w.bd("comments", bead, "--json"); !strings.Contains(notes, sweepEnded+" before its builder finished, so not counted: it changed main.go, kept on "+bead+"-it. It last said: Step 1 of 2: writing the test.") {
				t.Errorf("no note on %s says its work was kept, uncounted:\n%s", bead, notes)
			}
			if p, _ := os.ReadFile(w.dir + "/prompt"); !strings.Contains(string(p), "An earlier builder was stopped") {
				t.Errorf("the next builder was not told to go on from the kept work:\n%s", p)
			}
		})
	}
	// a worktree a session made is left to it, though an ended sweep holds the bead
	t.Run("not a sweep's worktree", func(t *testing.T) {
		w := newWorld(t)
		_, bead := w.epic()
		tree := w.work + "/.claude/worktrees/" + bead + "-build-it"
		w.git("worktree", "add", "-q", "-b", bead+"-it", tree)
		w.write("work/.claude/worktrees/"+bead+"-build-it/main.go", "// a session's\n")
		w.must(w.work, "env", "BEADS_ACTOR=sweep-999999", "bd", "update", bead, "--claim")
		got, _ := w.sdlc("", "sweep", bead)
		if !strings.Contains(got, "not built: "+tree+" has uncommitted changes") {
			t.Errorf("the sweep did not leave the session's worktree:\n%s", got)
		}
		if st := w.must(tree, "git", "status", "--porcelain", "--untracked-files=no"); st == "" {
			t.Error("the session's changes were committed")
		}
	})
}

// A fix whose builder leaves changes stops the sweep there, with the
// changes kept in the PR's worktree, before any PR or bead after it; one
// that leaves a clean tree goes on as before (sdlc-8okz.4). Either way the
// main checkout stays on main (sdlc-i5kk.1).
func TestScenarioSweepStopsOnChangesAfterFix(t *testing.T) {
	for name, tt := range map[string]struct{ builder, want, on string }{
		"changes left": {"echo '// unsaved' >> main.go\n", "#5 feat: x: stopped: the builder left uncommitted changes\n", "feat"},
		"clean":        {"echo '{}' > \"$WORLD/gh/threads\"\n", "#5 feat: x: merged\n", "main"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			w.branch()
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
			w.write("gh/pr-view-5", pull(5, ""))
			w.write("gh/threads", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
			w.script("claude", noPlugins+"grep -q 'Build bead' && exit\n"+tt.builder)
			got, _ := w.sdlc("", "sweep")
			if !strings.Contains(got, tt.want) {
				t.Fatalf("got\n%s\nwant\n%s", got, tt.want)
			}
			if built := strings.Contains(got, bead+" Build it: building"); built != (tt.on == "main") {
				t.Errorf("a bead was built: %v, want %v\n%s", built, tt.on == "main", got)
			}
			if b := w.git("branch", "--show-current"); b != "main" {
				t.Errorf("the main checkout ended on %q, want main", b)
			}
			if b, _ := os.ReadFile(w.work + "/.claude/worktrees/feat/main.go"); strings.Contains(string(b), "// unsaved") != (tt.on == "feat") {
				t.Errorf("the builder's change was lost or made: %q", b)
			}
		})
	}
}

// A finding a bot leaves on a PR the sweep shipped is answered before the
// sweep ends: the builder ships #8, cubic leaves a finding on it, and the
// sweep has the builder answer it on #8's branch, then merges #8
// (sdlc-sow.22). It does so at once in a quiet worktree the sweep did not
// make, as its own builder, which has exited, was the last to work there; one
// a session worked in just before the build is still held (sdlc-g9xe).
func TestScenarioSweepAnswersFindingsOnWhatItShips(t *testing.T) {
	for name, tt := range map[string]struct {
		tree         string // where a session left a worktree, "" for none
		busy, failed bool   // the session worked there just now; the builder fails once its PR is open
		person       bool   // a person runs sdlc start there during the fix, which leaves the finding open
	}{
		"the sweep's worktree":                 {},
		"a session's, at the bead's path":      {tree: "work/.claude/worktrees/"},
		"a session's, with the bead's branch":  {tree: "session/"},
		"a session's, and the builder fails":   {tree: "session/", failed: true},
		"a session's, then a person's":         {tree: "session/", person: true},
		"a session's, in use at its path":      {tree: "work/.claude/worktrees/", busy: true},
		"a session's, in use, with the branch": {tree: "session/", busy: true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			branch := bead + "-build-it"
			tree := w.dir + "/" + tt.tree + branch
			switch tt.tree {
			case "session/":
				w.git("worktree", "add", "-q", "-b", branch, tree)
			case "":
			default:
				w.git("worktree", "add", "-q", "--detach", tree)
			}
			if tt.tree != "" && !tt.busy {
				gitDir, old := w.must(tree, "git", "rev-parse", "--absolute-git-dir"), time.Now().Add(-2*time.Hour)
				for _, f := range []string{tree, gitDir + "/HEAD", gitDir + "/index", gitDir + "/logs/HEAD"} {
					if err := os.Chtimes(f, old, old); err != nil && !os.IsNotExist(err) {
						t.Fatal(err)
					}
				}
			}
			fix, end := `echo '{}' > "$WORLD/gh/threads"`, ""
			if tt.person {
				fix = "SDLC_HEADLESS= " + sdlcBin + " start " + bead
			}
			if tt.failed {
				end = "exit 1\n"
			}
			w.write("gh/pr-list-open", `[]`)
			w.write("gh/pr-list-built", `[{"number":8,"headRefName":"`+branch+`"}]`)
			w.write("gh/pr-view-built", strings.Replace(pull(8, ""), `"feat"`, `"`+branch+`"`, 1))
			w.write("gh/threads-built", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
			w.script("claude", noPlugins+`if grep -q /sdlc:findings; then git branch --show-current > "$WORLD/fixed-on"; `+fix+`; exit; fi
touch scratch; rm scratch
cd "$(SDLC_HEADLESS=1 `+sdlcBin+` start `+bead+` | sed -n 's/^Move in: EnterWorktree path=//p')" || exit 1
git commit -q --allow-empty -m built
SDLC_HEADLESS=1 `+sdlcBin+` start `+bead+` > /dev/null || exit 1
git push -q -u origin `+branch+`
cd "$WORLD/gh" && cp pr-list-built pr-list-open && cp pr-view-built pr-view-8 && cp threads-built threads
`+end)
			got, err := w.sdlc("", "sweep")
			if tt.failed { // the sweep after it takes the PR up
				// a file rewritten as it was has git status write the index,
				// which sdlc's own status must not
				main, rerr := os.ReadFile(tree + "/main.go")
				if rerr != nil || os.WriteFile(tree+"/main.go", main, 0o600) != nil {
					t.Fatalf("main.go not rewritten: %v", rerr)
				}
				if out, serr := w.sdlc(""); serr != nil {
					t.Fatalf("%v\n%s", serr, out)
				}
				var again string
				again, err = w.sdlc("", "sweep")
				got += "\n" + again
			}
			on, _ := os.ReadFile(w.dir + "/fixed-on")
			switch want := bead + " Build it: building, limit 1h30m0s\n" + bead + " Build it: opus: shipped as #8\n#8 feat: x: answering its review\n#8 feat: x: merged\nno bead left to build"; {
			case err != nil:
				t.Fatalf("%v\n%s", err, got)
			case tt.busy:
				if !strings.Contains(got, ", where a session worked ") || len(on) > 0 {
					t.Errorf("a fix ran on %q in a worktree a session worked in just before the build:\n%s", on, got)
				}
				return
			case tt.person:
				if strings.Count(got, "where a session worked") == 0 || strings.Contains(got, "rounds of fixes") {
					t.Errorf("a fix ran in a worktree a person had started in:\n%s", got)
				}
			case tt.failed:
				if strings.Contains(got, "where a session worked") || !strings.Contains(got, "#8 feat: x: merged\n") {
					t.Errorf("#8 was held, or not merged, once its builder failed:\n%s", got)
				}
			case got != want:
				t.Errorf("got\n%s\nwant\n%s", got, want)
			}
			if string(on) != branch+"\n" {
				t.Errorf("the finding was not answered on #8's branch: %q", on)
			}
		})
	}
}

// A backlog sweep waits on the CI of a PR it shipped, has the builder fix it
// when it fails, then merges it, before it ends, so no second sweep is run
// by hand to merge it (sdlc-jm9n).
func TestScenarioSweepMergesWhatItShipsOnceGreen(t *testing.T) {
	for name, tc := range map[string]struct {
		failed bool
		want   string
	}{
		"its CI passes": {want: "#8 feat: x: waiting for its CI, limit 1h0m0s\n#8 feat: x: merged\nno bead left to build"},
		"its CI fails":  {failed: true, want: "#8 feat: x: waiting for its CI, limit 1h0m0s\n#8 feat: x: fixing its CI\n#8 feat: x: merged\nno bead left to build"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			w.write("gh/pr-list-open", `[]`)
			w.write("gh/pr-list-built", `[{"number":8,"headRefName":"`+bead+`-it"}]`)
			green := strings.Replace(pull(8, ""), `"feat"`, `"`+bead+`-it"`, 1)
			w.write("gh/pr-view-green", green)
			w.write("gh/pr-view-failing", strings.Replace(green, `"conclusion":"SUCCESS"`, `"conclusion":"FAILURE"`, 1))
			w.write("gh/pr-view-built", strings.Replace(green, `{"status":"COMPLETED","conclusion":"SUCCESS"}`, `{"name":"check","status":"IN_PROGRESS","startedAt":"`+time.Now().UTC().Format(time.RFC3339)+`"}`, 1))
			w.script("claude", noPlugins+`case "$(cat)" in "Fix the failing CI"*) cp "$WORLD/gh/pr-view-green" "$WORLD/gh/pr-view-8"; exit;; esac
git switch -q -c `+bead+`-it
git commit -q --allow-empty -m built
git push -q -u origin `+bead+`-it
cd "$WORLD/gh" && cp pr-list-built pr-list-open && cp pr-view-built pr-view-8
`)
			// CI ends green, or failing the first time it is watched
			ends := `cp "$WORLD/gh/pr-view-green" "$WORLD/gh/pr-view-8"`
			if tc.failed {
				ends = `[ -f "$WORLD/failed" ] || { touch "$WORLD/failed"; cp "$WORLD/gh/pr-view-failing" "$WORLD/gh/pr-view-8"; }`
			}
			w.script("gh", `case "$*" in "pr checks 8 --json name,bucket") `+ends+`;;
"pr merge 8"*) echo '[]' > "$WORLD/gh/pr-list-open";; esac
`+fakes["gh"])
			got, err := w.sdlc("", "sweep")
			if err != nil || !strings.Contains(got, tc.want) {
				t.Fatalf("want #8's CI seen to and #8 merged before the sweep ends; got %v\n%s", err, got)
			}
		})
	}
}

// A sweep with no id whose shipped PR is still open as it ends names that PR
// and why on its last line: its CI outlasts the wait, or its fixes are used
// up; one merged by hand since its last step it does not name. A sweep of
// one id names it once (sdlc-cnj4).
func TestScenarioSweepNamesWhatItShippedAndLeftOpen(t *testing.T) {
	running := "#8 feat: x: waiting: CI is running"
	for name, tc := range map[string]struct {
		args                  []string
		failed, late, outside bool
		spec                  bool   // #8 is the Spec PR of an epic's check
		fails                 bool   // its builder fails once #8 is open
		dirty                 bool   // the builder fixing #8 leaves changes, an error the sweep stops on
		want                  string // how its last line starts
	}{
		"its CI runs on":                   {want: "no bead left to build: " + running},
		"its CI runs on past -t":           {args: []string{"-t", "5s"}, late: true, want: "time's up, nothing merged in 5s: " + running},
		"a sweep of one id":                {args: []string{"@BEAD@"}, want: "no bead left to build: " + running},
		"an epic check's Spec PR":          {spec: true, want: "no bead left to build: " + running},
		"a failed check's Spec PR":         {spec: true, fails: true, want: "no bead left to build: #8: open when the builder of "},
		"the sweep stops on an error":      {failed: true, dirty: true, want: "stopped: the builder left uncommitted changes; #8 feat: x: "},
		"its fixes are used up":            {failed: true, want: "no bead left to build: #8 feat: x: left for dk after 2 rounds of fixes: CI is failing"},
		"it is merged outside, by the end": {outside: true, want: "no bead left to build"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			epic, bead := w.epic()
			prompt, keeps := "Build bead", ""
			if tc.spec {
				w.bd("close", bead)
				bead, prompt = epic, ""
				keeps = "bd comments add " + epic + " 'kept open until 2999-01-01: its learn pass has not run.' > /dev/null\n"
			}
			w.write("gh/pr-list-open", `[]`)
			w.write("gh/pr-list-built", `[{"number":8,"isDraft":false,"headRefName":"`+bead+`-it"}]`)
			view := strings.Replace(pull(8, ""), `"feat"`, `"`+bead+`-it"`, 1)
			check, bucket := `{"name":"check","status":"IN_PROGRESS","startedAt":"`+time.Now().UTC().Format(time.RFC3339)+`"}`, "pending"
			if tc.failed {
				check, bucket = `{"status":"COMPLETED","conclusion":"FAILURE"}`, "fail"
			}
			w.write("gh/pr-view-built", strings.Replace(view, `{"status":"COMPLETED","conclusion":"SUCCESS"}`, check, 1))
			nap, end, fix := "", "", ""
			if tc.dirty {
				fix = "echo '// unsaved' >> main.go; "
			}
			if tc.fails {
				end = "exit 1\n"
			}
			if tc.late {
				nap = "sleep 5\n"
			}
			w.script("claude", noPlugins+`case "$(cat)" in "`+prompt+`"*) ;; *) `+fix+`exit;; esac
`+nap+keeps+`git switch -q -c `+bead+`-it
git commit -q --allow-empty -m built
git push -q -u origin `+bead+`-it
cd "$WORLD/gh" && cp pr-list-built pr-list-open && cp pr-view-built pr-view-8
`+end)
			state := ""
			if tc.outside {
				state = `"pr view 8 --json state") echo '{"state":"MERGED"}'; exit 0;;
`
			}
			w.script("gh", `case "$*" in `+state+`"pr checks 8 --json name,bucket") echo '[{"name":"check","bucket":"`+bucket+`"}]'; exit 0;; esac
`+fakes["gh"])
			args := []string{"sweep", "--replay", "1s"}
			for _, a := range tc.args {
				args = append(args, strings.Replace(a, "@BEAD@", bead, 1))
			}
			got, err := w.sdlc("", args...)
			all := strings.Split(strings.TrimSpace(got), "\n")
			if tc.dirty && err != nil { // the error prints last, after the closing line
				all, err = all[:len(all)-1], nil
			}
			last := all[len(all)-1]
			if err != nil || !strings.HasPrefix(last, tc.want) || tc.outside && last != tc.want || strings.Count(last, "#8 feat") > 1 {
				t.Fatalf("want a last line that starts %q; got %v\n%s", tc.want, err, got)
			}
		})
	}
}

// A sweep that waited for the CI of a PR it shipped, then asked a bot for a
// review, waits for that bot too: past its limit unanswered, the same run
// asks the next bot free, or merges the PR when none is left (sdlc-9uri).
func TestScenarioSweepWaitsOutSilentBotAfterCI(t *testing.T) {
	for name, tc := range map[string]struct{ benched, want string }{
		"no other bot is free": {"copilot\t2999-10-21\n", "^cubic\n$"},
		"the next bot is free": {"", "^(cubic\ncopilot|copilot\ncubic)\n$"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			w.write("state/sdlc/benched.tsv", tc.benched)
			w.write("gh/rating", "medium: it changes 1160 lines of code\n")
			w.write("gh/pr-list-open", `[]`)
			w.write("gh/pr-list-built", `[{"number":8,"headRefName":"`+bead+`-it"}]`)
			passed := strings.Replace(pullMedium(8, "Did it.\n\n## Pre-push review\n\nsonnet, $0.24: 0 findings, 0 fixed, 0 declined\n"), `"feat"`, `"`+bead+`-it"`, 1)
			passed = strings.Replace(passed, green, green[:len(green)-1]+`,{"context":"sdlc/review","state":"SUCCESS"}]`, 1)
			w.write("gh/pr-view-green", passed)
			w.write("gh/pr-view-built", strings.Replace(passed, `{"status":"COMPLETED","conclusion":"SUCCESS"}`, `{"name":"check","status":"IN_PROGRESS","startedAt":"`+time.Now().UTC().Format(time.RFC3339)+`"}`, 1))
			w.script("claude", noPlugins+`git switch -q -c `+bead+`-it
git commit -q --allow-empty -m built
git push -q -u origin `+bead+`-it
cd "$WORLD/gh" && cp pr-list-built pr-list-open && cp pr-view-built pr-view-8
`)
			// each ask is dated 15s short of overdue, so the wait for the bot is short
			w.script("gh", fmt.Sprintf(`v="$WORLD/gh/pr-view-8"; at() { jq -rn 'now - %d | floor | todate'; }
case "$*" in "pr checks 8 --json name,bucket") cp "$WORLD/gh/pr-view-green" "$v";;
"pr comment 8 --body %s"*) echo cubic >> "$WORLD/asked"; jq -c --arg at "$(at)" '.comments=[{body:"%[2]s",createdAt:$at}]' "$v" > "$v.n" && mv "$v.n" "$v";;
"pr edit 8 --add-reviewer"*) echo copilot >> "$WORLD/asked"; at > "$WORLD/gh/requested"; jq -c '.reviewRequests=[{login:"%s"}]' "$v" > "$v.n" && mv "$v.n" "$v";;
"pr merge 8"*) echo '[]' > "$WORLD/gh/pr-list-open";; esac
`, int((overdue-15*time.Second).Seconds()), cubic.ask, copilot.login)+fakes["gh"])
			got, err := w.sdlc("", "sweep")
			raw, _ := os.ReadFile(w.dir + "/asked")
			if err != nil || !regexp.MustCompile(tc.want).Match(raw) {
				t.Fatalf("asked %q, want %s; got %v\n%s", raw, tc.want, err, got)
			}
			asks := regexp.MustCompile(`(\w+)\n`).ReplaceAllString(string(raw), `#8 feat: x: asked $1: [^\n]*\n#8 feat: x: waiting for $1's review, limit [\d.]+m?s\n`)
			want := `#8 feat: x: waiting for its CI, limit 1h0m0s\n` + asks + `#8 feat: x: merged\nno bead left to build`
			if !regexp.MustCompile(want).MatchString(got) {
				t.Errorf("got\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// A finding on a PR the sweep shipped that two rounds leave unanswered is
// left for dk for the rest of the sweep: the next bead built does not give
// the builder two more rounds on it.
func TestScenarioSweepKeepsRoundsAcrossBeads(t *testing.T) {
	w := newWorld(t)
	_, bead := w.epic()
	w.bd("create", "Build more", "--silent")
	w.write("gh/pr-list-open", `[]`)
	w.write("gh/pr-list-built", `[{"number":8,"headRefName":"`+bead+`-it"}]`)
	w.write("gh/pr-view-built", strings.Replace(pull(8, ""), `"feat"`, `"`+bead+`-it"`, 1))
	w.write("gh/threads-built", `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[{"author":{"login":"cubic-dev-ai"}}]}}]}}}}}`)
	w.script("claude", noPlugins+`if grep -q /sdlc:findings; then echo >> "$WORLD/answered"; exit; fi
[ -e "$WORLD/shipped" ] && exit
touch "$WORLD/shipped"
git switch -q -c `+bead+`-it
git commit -q --allow-empty -m built
git push -q -u origin `+bead+`-it
cd "$WORLD/gh" && cp pr-list-built pr-list-open && cp pr-view-built pr-view-8 && cp threads-built threads
`)
	got, err := w.sdlc("", "sweep")
	if left := strings.Count(got, "\n#8 feat: x: left for dk after 2 rounds"); err != nil || left != 2 {
		t.Fatalf("got %v\n%s", err, got)
	}
	if a, _ := os.ReadFile(w.dir + "/answered"); len(a) != 2 {
		t.Errorf("the builder answered #8 %d times, want 2:\n%s", len(a), got)
	}
}

// A bead whose PR merged on GitHub while its builder ran, as dk merging it
// by hand, is reported merged, whether the limit stopped its builder or it
// ended with no PR open: no wip commit, no note, and the bead not reopened,
// so no session pushes the branch again (sdlc-a4pe). A PR on its branch
// that merged before the build began is an earlier round's: the PR the
// builder opens is the one shipped. A read of GitHub that fails after the
// build is reported as failed, not as no PR opened (sdlc-vzfy).
func TestScenarioSweepSeesPRMergedOutside(t *testing.T) {
	merged := func(n int, at, bead string) string {
		return fmt.Sprintf(`{"number":%d,"state":"MERGED","mergedAt":"%s","headRefName":"%s-it","title":"feat: x","body":"Closes: %s\n"}`, n, at, bead, bead)
	}
	for name, tt := range map[string]struct{ earlier, ends, want string }{
		"stopped":           {"", "exec sleep 1000", "merged as #747; its builder stopped at the time limit"},
		"ended":             {"", "exit 0", "merged as #747"},
		"an earlier merge":  {"2020-01-02T03:04:05Z", "exit 0", "shipped as #8"},
		"GitHub unread":     {"", `echo '[]' > "$WORLD/gh/pr-list-all"; touch "$WORLD/gh/open-list-fails"; exit 0`, "not known if a PR opened: GitHub unavailable: HTTP 502"},
		"both lookups fail": {"", `touch "$WORLD/gh/lookups-fail"; exit 0`, "not known if a PR opened: its PR on GitHub not read: HTTP 502; HTTP 504;"},
		// GitHub lists its PR only after the build's reads, so the closing line names it (sdlc-cnj4)
		"found by the end": {"", `echo '[]' > "$WORLD/gh/pr-list-all"; touch "$WORLD/gh/lookups-fail" "$WORLD/gh/late"; exit 0`, "not known if a PR opened: "},
		// #503 dropped this search's error and said no PR opened (sdlc-v2y3.42)
		"other repos unread": {"", `echo '[]' > "$WORLD/gh/pr-list-all"; touch "$WORLD/gh/elsewhere-fails"; exit 0`, "not known if a PR opened: PRs in other repos unavailable: HTTP 502"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			ship := `printf '[%s]' "$(sed "s/@AT@/$(date -u +%Y-%m-%dT%H:%M:%SZ)/" "$WORLD/gh/pr-built")" > "$WORLD/gh/pr-list-all"`
			w.write("gh/pr-built", merged(747, "@AT@", bead))
			if tt.earlier != "" {
				w.write("gh/pr-list-all", "["+merged(5, tt.earlier, bead)+"]")
				w.write("gh/pr-view-8", pull(8, ""))
				ship = `printf '[{"number":8,"state":"OPEN","headRefName":"%s-it"}]' ` + bead + ` > "$WORLD/gh/pr-list-open"`
			}
			w.script("claude", noPlugins+"git switch -q -c "+bead+"-it\ngit commit -q --allow-empty -m built\n"+ship+"\n"+tt.ends)
			// the list of open PRs fails once the builder has ended, as a read past its 3s does
			// the two lookups of the bead's PR fail each its own way, and the search
			// of other repos fails
			w.script("gh", `[ -e "$WORLD/gh/open-list-fails" ] && case "$*" in "pr list --state open"*) echo 'HTTP 502' >&2; exit 1;; esac
[ -e "$WORLD/gh/lookups-fail" ] && case "$*" in "pr list --state all --head"*) echo 'HTTP 502' >&2; exit 1;; "pr list --state all --search"*) echo 'HTTP 504' >&2; exit 1;; esac
[ -e "$WORLD/gh/late" ] && case "$*" in "api graphql"*is:open*-repo:*) rm "$WORLD/gh/late"; echo '[{"number":8,"state":"OPEN","headRefName":"`+bead+`-it"}]' > "$WORLD/gh/pr-list-open";; esac
[ -e "$WORLD/gh/elsewhere-fails" ] && case "$*" in "api graphql"*is:open*-repo:*) echo 'HTTP 502' >&2; exit 1;; esac
`+fakes["gh"])
			got, err := w.sdlc("", "sweep", "--minutes", "0.01")
			if err != nil || !strings.Contains(got, bead+" Build it: opus: "+tt.want) || strings.Contains(got, "kept on") || strings.Contains(got, "no PR opened") {
				t.Errorf("got %v\n%s\nwant %q", err, got, tt.want)
			}
			if last := got[strings.LastIndex(got, "\n")+1:]; name == "found by the end" && !strings.HasPrefix(last, "no bead left to build: #8") {
				t.Errorf("the closing line does not name #8:\n%s", got)
			}
			if subject := w.git("log", "-1", "--format=%s", bead+"-it"); subject != "built" {
				t.Errorf("the branch's last commit is %q, want the builder's", subject)
			}
			if notes := w.bd("comments", bead, "--json"); strings.Contains(notes, "time limit") {
				t.Errorf("the bead's notes: %s", notes)
			}
		})
	}
}

// The sweep reruns a required check's Actions run that has sat pending past
// an hour, as sdlc merge does, and leaves the PR to dk by the check's name
// once the rerun stalls too (sdlc-atx4).
func TestScenarioSweepRerunsStalledRun(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	started := time.Now().Add(-3 * time.Hour).UTC().Format(time.RFC3339)
	w.write("gh/pr-view-5", strings.Replace(pull(5, ""), green, `[{"name":"skill-tiers","status":"IN_PROGRESS","startedAt":"`+started+`","detailsUrl":"https://github.com/o/r/actions/runs/55/job/9"}]`, 1))
	got, err := w.sdlc("", "sweep", "-t", "0")
	if want := "#5 feat: x: CI check skill-tiers sat queued or pending for 3h: cancelled run 55 and ran it again\n"; err != nil || !strings.HasPrefix(got+"\n", want) {
		t.Fatalf("got %v\n%s\nwant\n%s\ncalls:\n%s", err, got, want, w.calls())
	}
	got, err = w.sdlc("", "sweep", "-t", "0")
	if want := "#5 feat: x: left for dk: blocked by CI check skill-tiers: its run 55 stalled again"; err != nil || !strings.HasPrefix(got, want) {
		t.Fatalf("got %v\n%s\nwant %s", err, got, want)
	}
}

// A PR whose CI finishes after the sweep's time is up merges in that sweep:
// a timed sweep whose builder ships as time runs out waits for its CI, up to
// --replay, before it prints time's up, and so does a sweep of -t 0
// (sdlc-btnl). So does a PR open before the sweep began, whose CI still ran
// in its opening pass: time's up leaves no green PR open (sdlc-xckw).
func TestScenarioSweepMergesAfterTimeIsUp(t *testing.T) {
	for name, args := range map[string][]string{
		"time runs out while it builds": {"sweep", "-t", "5s"},
		"a sweep of -t 0":               {"sweep", "-t", "0"},
		"its checks not yet posted":     {"sweep", "-t", "5s", "--builders", "1"},
		"a PR it did not ship":          {"sweep", "-t", "5s"},
		"a PR it did not ship goes red": {"sweep", "-t", "5s"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			_, bead := w.epic()
			w.write("gh/pr-list-open", `[]`)
			w.write("gh/pr-list-built", `[{"number":8,"isDraft":false,"headRefName":"`+bead+`-it"}]`)
			running := func(branch string) (green, run string) {
				green = strings.Replace(pull(8, ""), `"feat"`, `"`+branch+`"`, 1)
				return green, strings.Replace(green, `{"status":"COMPLETED","conclusion":"SUCCESS"}`, `{"name":"check","status":"IN_PROGRESS","startedAt":"`+time.Now().UTC().Format(time.RFC3339)+`"}`, 1)
			}
			green, built := running(bead + "-it")
			if name == "its checks not yet posted" { // GitHub shows no check on the head it pushed
				built = strings.Replace(green, `[{"status":"COMPLETED","conclusion":"SUCCESS"}]`, `[]`, 1)
			}
			want := "#8 feat: x: waiting for its CI, limit 1h0m0s\n#8 feat: x: merged\ntime's up"
			if args[2] == "0" { // shipped by an earlier sweep, its CI still running
				w.branch()
				w.write("gh/pr-list-open", `[{"number":8,"isDraft":false}]`)
				green, built = running("feat")
				w.write("gh/pr-view-8", built)
				want = "#8 feat: x: waiting for its CI, limit 1h0m0s\n#8 feat: x: merged\n"
			}
			ships := `
git switch -q -c ` + bead + `-it
git commit -q --allow-empty -m built
git push -q -u origin ` + bead + `-it
cd "$WORLD/gh" && cp pr-list-built pr-list-open && cp pr-view-built pr-view-8
`
			if strings.HasPrefix(name, "a PR it did not ship") { // open before the sweep, its CI running; the builder ships nothing
				w.branch()
				w.write("gh/pr-list-open", `[{"number":8,"isDraft":false}]`)
				green, built = running("feat")
				w.write("gh/pr-view-8", built)
				ships = "\n"
			}
			if name == "a PR it did not ship goes red" { // -t has passed: no builder fixes it
				green = strings.Replace(green, `"conclusion":"SUCCESS"`, `"conclusion":"FAILURE"`, 1)
				want = "#8 feat: x: waiting for its CI, limit 1h0m0s\n#8 feat: x: waiting: "
			}
			w.write("gh/pr-view-green", green)
			w.write("gh/pr-view-built", built)
			// the builder ends as the sweep's time runs out
			w.script("claude", noPlugins+`sleep 5`+ships)
			// CI finishes once watched, after the time limit
			w.script("gh", `case "$*" in "pr checks 8 --json name,bucket") cp "$WORLD/gh/pr-view-green" "$WORLD/gh/pr-view-8"; echo '[{"name":"check","bucket":"pass"}]'; exit 0;;
"pr merge 8"*) echo '[]' > "$WORLD/gh/pr-list-open";; esac
`+fakes["gh"])
			got, err := w.sdlc("", args...)
			if name == "a PR it did not ship goes red" {
				if err != nil || !strings.Contains(got, want) || !strings.Contains(got, "the sweep's time is up, so no builder fixes it\ntime's up") || strings.Contains(w.calls(), "pr merge 8") {
					t.Fatalf("want #8 left to its next pass, unfixed and unmerged; got %v\n%s", err, got)
				}
				return
			}
			if err != nil || !strings.Contains(got+"\n", want) || !strings.Contains(w.calls(), "pr merge 8") {
				t.Fatalf("want #8 merged once its CI passed after the time limit; got %v\n%s\nwant\n%s", err, got, want)
			}
		})
	}
}

// A sweep of -t 0 merged nothing whose CI still ran: it said 'waiting: CI is
// running' and exited, so Claude watched each PR's checks and swept again
// (sdlc-5rqp). It now gives every other PR its step first, then waits, up to
// --replay in all, for the CI of the PRs it passed over and gives each its
// step; one whose CI outlasts the wait it says it skipped. A PR its step
// already waited on, as one brought up to main, is not waited on again.
func TestScenarioSweepZeroWaitsForCI(t *testing.T) {
	running := `[{"name":"check","status":"IN_PROGRESS","conclusion":"","startedAt":"` + time.Now().UTC().Format(time.RFC3339) + `"}]`
	passes := `cp "$WORLD/gh/pr-view-5.green" "$WORLD/gh/pr-view-5"; echo '[{"name":"check","bucket":"pass"}]'`
	pending := `echo '[{"name":"check","bucket":"pending"}]'`
	skipped5 := "#5 feat: x: skipped: CI is still running, and a sweep of -t 0 waits no longer: gh pr checks 5\n"
	for name, c := range map[string]struct {
		checks, replay, want   string
		unknown, seven, behind bool
	}{
		"its CI passes":  {checks: passes, replay: "1h", want: "#5 feat: x: waiting for its CI, limit 1h0m0s\n#5 feat: x: merged\n"},
		"its CI runs on": {checks: pending, replay: "1s", want: "#5 feat: x: waiting for its CI, limit 1s\n" + skipped5},
		// GitHub has not said whether it conflicts while its CI runs
		"its mergeability is unknown": {checks: passes, replay: "1h", unknown: true, want: "#5 feat: x: waiting for its CI, limit 1h0m0s\n#5 feat: x: merged\n"},
		// a second running PR shares the one wait, not a wait of its own
		"two PRs' CI runs on": {checks: pending, replay: "1s", seven: true, want: "#5 feat: x: waiting for its CI, limit 1s\n" + skipped5 + "#7 feat: x: skipped: CI is still running, and a sweep of -t 0 waits no longer: gh pr checks 7\n"},
		"its update waited":   {checks: pending, replay: "1s", behind: true, want: "#5 feat: x: bringing it up to main and waiting for its CI\n" + skipped5},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			w.branch()
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false},{"number":6,"isDraft":false}]`)
			p5 := strings.Replace(pull(5, ""), green, running, 1)
			if c.unknown {
				p5 = strings.Replace(p5, `"number":5`, `"number":5,"mergeable":"UNKNOWN"`, 1)
			}
			w.write("gh/pr-view-5", p5)
			if c.behind { // green, but behind main; brought up to it, its CI runs
				w.write("gh/pr-view-5", strings.Replace(pull(5, ""), `"number":5`, `"number":5,"headRefOid":"h5"`, 1))
				w.write("gh/pr-view-5.updated", strings.Replace(p5, `"number":5`, `"number":5,"headRefOid":"h5u"`, 1))
				w.write("gh/behind-h5", "1\n")
			}
			w.write("gh/pr-view-5.green", pull(5, ""))
			w.write("gh/pr-view-6", pull(6, ""))
			if c.seven {
				w.write("gh/pr-list-open", `[{"number":5,"isDraft":false},{"number":6,"isDraft":false},{"number":7,"isDraft":false}]`)
				w.write("gh/pr-view-7", strings.Replace(pull(7, ""), green, running, 1))
			}
			w.script("gh", strings.Replace(fakes["gh"], `"pr comment")`, `"pr checks") `+c.checks+`; exit 0;;
"pr comment")`, 1))
			w.env = append(w.env, "SDLC_CHECKS_WAIT=1s")
			got, err := w.sdlc("", "sweep", "-t", "0", "--replay", c.replay)
			want := "#6 feat: x: merged\n" + c.want
			if c.behind { // #5 is put off only while its CI runs; its update comes first
				want = c.want + "#6 feat: x: merged\n"
			}
			if err != nil || !strings.HasPrefix(got+"\n", want) {
				t.Fatalf("got %v\n%s\nwant\n%s\ncalls:\n%s", err, got, want, w.calls())
			}
		})
	}
}

// Time's up waits for the CI of every open PR in its scope, but all those
// waits keep to one --replay from time's up, not one --replay a PR: two PRs
// it did not ship, whose CI never ends, hold the sweep about one --replay
// past -t, not two: the first PR's wait uses it all (sdlc-xckw). Time's up
// is timed from the later of -t and the end of a builder begun before -t,
// which runs to its end: a loaded runner can begin it near -t (sdlc-jabo).
func TestScenarioSweepTimesUpWaitsOneReplay(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.write("gh/pr-list-open", `[{"number":8,"isDraft":false},{"number":9,"isDraft":false}]`)
	for _, n := range []int{8, 9} {
		w.write(fmt.Sprintf("gh/pr-view-%d", n), strings.Replace(pull(n, ""), `{"status":"COMPLETED","conclusion":"SUCCESS"}`, `{"name":"check","status":"IN_PROGRESS","startedAt":"`+time.Now().UTC().Format(time.RFC3339)+`"}`, 1))
	}
	w.script("claude", noPlugins+"sleep 2; touch \"$WORLD/built\"\n")
	w.script("gh", `case "$*" in "pr checks "*" --json name,bucket") echo '[{"name":"check","bucket":"pending"}]'; exit 0;; esac
`+fakes["gh"])
	up := time.Now().Add(2 * time.Second)
	got, err := w.sdlc("", "sweep", "-t", "2s", "--replay", "6s")
	if built, err := os.Stat(filepath.Join(w.dir, "built")); err == nil && built.ModTime().After(up) {
		up = built.ModTime()
	}
	// one --replay is 6s from time's up, two are 12s
	if took := time.Since(up); err != nil || !strings.Contains(got, "#8 feat: x: waiting for its CI, limit 6s") || took > 9*time.Second {
		t.Fatalf("want both PRs' CI waited on within one 6s --replay of time's up; took %s from it, got %v\n%s", took, err, got)
	}
}

// A PR that waits on dk does not hold its epic: one the sweep left for him,
// or one whose bead waits on an open needs-dk question. Nor does a draft,
// which waits on its lead (sdlc-xcro). The epic's ready sibling builds meanwhile. A PR that only waits on its CI still
// holds the epic, since a bead built beside it would conflict on main
// (sdlc-3lyd, sdlc-i5kk.2).
func TestScenarioSweepBuildsBesideAPRForDK(t *testing.T) {
	running := `[{"status":"IN_PROGRESS","conclusion":""}]`
	for _, tc := range []struct {
		name, body, checks string
		question, build    bool
		ends, draft        bool
	}{
		{name: "left for dk", body: "Do not merge: dk picks the note's name.\n", checks: green, build: true},
		{name: "a question for dk", checks: running, question: true, build: true},
		{name: "waits on CI", checks: running},
		// its CI ends after the opening pass reads it, and then it waits on dk
		{name: "left for dk after its CI", body: "Do not merge: dk picks the note's name.\n", checks: running, ends: true, build: true},
		{name: "a draft its lead reads", checks: green, draft: true, build: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			epic := w.bd("create", "Notes", "-t", "epic", "--description", "Goal: y.\nNorth Star measure: m", "--silent")
			a := w.bd("create", "Note lists", "--parent", epic, "--silent")
			b := w.bd("create", "Note saves", "--parent", epic, "--silent")
			if tc.question {
				w.bd("create", "Which order does dk want?", "--parent", a, "--labels", "needs-dk", "--silent")
			}
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false,"title":"feat: x","headRefName":"`+a+`-lists"}]`)
			p := strings.Replace(pull(5, tc.body), `"feat"`, `"`+a+`-lists"`, 1)
			if tc.draft {
				w.write("gh/pr-list-open", `[{"number":5,"isDraft":true,"title":"feat: x","headRefName":"`+a+`-lists"}]`)
				p = strings.Replace(p, "{", `{"isDraft":true,`, 1)
				if got, _ := w.sdlc("", "status"); !strings.Contains(got, "to build: "+b+" Note saves") || !strings.Contains(w.calls(), "--json number,isDraft,title,") {
					t.Errorf("sdlc status does not list %s to build beside a draft:\n%s", b, got)
				}
			}
			w.write("gh/pr-view-5", strings.Replace(p, green, tc.checks, 1))
			if tc.ends { // the opening pass reads it running, the next read green
				w.write("gh/pr-view-5.next", p)
			}
			w.script("claude", noPlugins+`p=$(cat); id=$(echo "$p" | sed -n 's/^Build bead \([^ ]*\).*/\1/p' | head -1)
[ -n "$id" ] && echo "$id" >> "$WORLD/built" && bd close "$id" >/dev/null; exit 0
`)
			got, _ := w.sdlc("", "sweep", epic, "-t", "20s", "--replay", "1s")
			// the line that leaves it for dk, at the opening pass or a later
			// one, ends with the command sdlc merge prints (sdlc-f2km)
			if tc.body != "" {
				refused, _ := w.sdlc("", "merge", "5")
				_, release, ok := strings.Cut(strings.TrimSpace(refused), "; ask dk in one line, and once he says go: ")
				if !ok || !strings.HasPrefix(release, "sdlc merge 5 --dk '<his words>' --on ") {
					t.Fatalf("sdlc merge names no release command:\n%s", refused)
				}
				if line := "#5 feat: x: left for dk: it waits for dk: Do not merge: dk picks the note's name.; ask dk in one line, and once he says go: " + release + "\n"; !strings.Contains(got, line) {
					t.Errorf("no sweep line ends with the release command, want %q in\n%s", line, got)
				}
			}
			if tc.draft && strings.Contains(w.calls(), "pr merge 5") {
				t.Errorf("the sweep merged a draft:\n%s", got)
			}
			built, _ := os.ReadFile(w.dir + "/built")
			if tc.build && string(built) != b+"\n" {
				t.Fatalf("built %q, want %s beside %s's PR #5, which waits on its reader:\n%s", built, b, a, got)
			}
			if !tc.build && (len(built) > 0 || !strings.Contains(got, b+" Note saves: skipped, its epic has "+a+" in PR #5")) {
				t.Fatalf("built %q, want nothing beside #5, which waits only on its CI:\n%s", built, got)
			}
		})
	}
}
