package main

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The gate is a commit status on a PR's head that fails while its Claude
// review or an answer to a finding is due, so GitHub's merge button waits for
// both (sdlc-yvq5). It is never pending: nothing but sdlc's next read turns
// it, so a pending gate held every watch on the PR's checks forever
// (sdlc-i7um). Its words are the golden file's, in order.
func TestScenarioGate(t *testing.T) {
	raw, err := os.ReadFile("testdata/gate.golden")
	if err != nil {
		t.Fatal(err)
	}
	golden := strings.Split(strings.TrimSpace(string(raw)), "\n")
	const due, finding, open = 0, 1, 2
	const medium = `{"number":7,"title":"feat: x","headRefName":"feat","statusCheckRollup":[{"status":"COMPLETED","conclusion":"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"}],"files":[{"path":"cmd/x.go","additions":10}],"body":"","headRefOid":"%s"%s}`
	const reviewed = `,"reviews":[{"author":{"login":"dkoosis"},"body":"Review: claude/sonnet\n\n1 findings, each on its line"}]`
	const thread = `{"data":{"repository":{"pullRequest":{"reviewThreads":{"nodes":[{"isResolved":false,"path":"cmd/x.go","comments":{"nodes":[%s]},"opener":{"nodes":[{"body":"Review: claude/sonnet · P2 · a wrong sum\n\nx"}]}}]}}}}}`
	const finder, replier = `{"author":{"login":"dkoosis"}}`, `{"author":{"login":"dkoosis"}},{"author":{"login":"dkoosis"}}`
	fresh := func(t *testing.T) *world {
		t.Helper()
		w := newWorld(t)
		w.epic()
		w.branch()
		w.git("push", "-q", "origin", "feat:main")
		w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncopilot\t2999-10-21\n")
		w.write("gh/rating", "medium: it changes 10 lines of code\n")
		return w
	}
	// writes are the gate's status writes on head, in order, as "<state> <description>".
	writes := func(w *world, head string) []string {
		var got []string
		for line := range strings.SplitSeq(w.calls(), "\n") {
			if m := regexp.MustCompile(`^api repos/\S+/statuses/` + head + ` -f state=(\w+) -f context=sdlc/gate -f description=(.*)$`).FindStringSubmatch(line); m != nil {
				got = append(got, m[1]+" "+m[2])
			}
		}
		return got
	}
	last := func(t *testing.T, w *world, head, want string) {
		t.Helper()
		if got := writes(w, head); len(got) == 0 || got[len(got)-1] != want {
			t.Errorf("the gate on %s: got %q, want the last write %q", head, got, want)
		}
	}
	merge := func(w *world) (string, error) { return w.sdlc("", "merge", "7") }

	t.Run("review due, then a finding unanswered, then answered", func(t *testing.T) {
		w := fresh(t)
		w.write("gh/pr-view-7", fmt.Sprintf(medium, "aaa", ""))
		if got, err := merge(w); err == nil || !strings.Contains(got, "post the Claude review on #7: sdlc review --pr 7") {
			t.Fatalf("merged with the review due, or the refusal is wrong: %v\n%s", err, got)
		}
		last(t, w, "aaa", "failure "+golden[due])
		w.write("gh/pr-view-7", fmt.Sprintf(medium, "aaa", reviewed))
		w.write("gh/threads", fmt.Sprintf(thread, finder))
		if got, err := merge(w); err == nil || !strings.Contains(got, "the finding on cmd/x.go by dkoosis has no reply") {
			t.Fatalf("merged with a finding unanswered, or the refusal is wrong: %v\n%s", err, got)
		}
		last(t, w, "aaa", "failure "+golden[finding])
		w.write("gh/threads", fmt.Sprintf(thread, replier))
		if got, err := merge(w); err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		last(t, w, "aaa", "success "+golden[open])
		if c := w.calls(); strings.Index(c, "state=success -f context=sdlc/gate") > strings.Index(c, "pr merge 7") || strings.Contains(c, "pr comment 7") {
			t.Errorf("the merge came before the gate turned success, or merge asked a bot:\n%s", c)
		}
	})
	// when a paid bot's review is due, the gate does not send anyone to a
	// Claude review that sdlc review --pr would refuse
	t.Run("a bot's turn", func(t *testing.T) {
		w := fresh(t)
		must(t, os.Remove(w.dir+"/state/sdlc/benched.tsv"))
		w.write("gh/pr-view-7", fmt.Sprintf(medium, "aaa", ""))
		_, _ = merge(w)
		last(t, w, "aaa", "failure "+golden[3])
	})
	// a gate already in its state is not written again, so repeated sweeps
	// do not push the rating off the head's status list
	t.Run("written once", func(t *testing.T) {
		w := fresh(t)
		w.write("gh/gate", golden[due])
		w.write("gh/pr-view-7", strings.Replace(fmt.Sprintf(medium, "aaa", ""), `"SUCCESS"}]`, `"SUCCESS"},{"context":"sdlc/gate","state":"FAILURE"}]`, 1))
		_, _ = merge(w)
		if got := writes(w, "aaa"); len(got) > 0 {
			t.Errorf("a failing gate on a PR still waiting for its review was written again: %q", got)
		}
	})
	// a gate left pending before sdlc-i7um is written again as a failure, so
	// no watch waits on it
	t.Run("a pending gate from before", func(t *testing.T) {
		w := fresh(t)
		w.write("gh/pr-view-7", strings.Replace(fmt.Sprintf(medium, "aaa", ""), `"SUCCESS"}]`, `"SUCCESS"},{"context":"sdlc/gate","state":"PENDING"}]`, 1))
		_, _ = merge(w)
		last(t, w, "aaa", "failure "+golden[due])
	})
	// a review that names a reason dk must judge the PR holds it with that
	// reason on the gate, and sdlc merge --dk posts his go on that reason
	t.Run("a finding for dk", func(t *testing.T) {
		const why = "cmd/x.go it reverses a decision he made"
		w := fresh(t)
		view := strings.Replace(fmt.Sprintf(medium, "aaa", reviewed), "{", `{"author":{"login":"dkoosis"},`, 1)
		w.write("gh/pr-view-7", view)
		w.write("gh/threads", strings.Replace(fmt.Sprintf(thread, finder), "P2 · a wrong sum", "dk · it reverses a decision he made", 1))
		got, err := merge(w)
		if err == nil || !strings.Contains(got, "it waits for dk: "+why+"; ask dk in one line, and once he says go: sdlc merge 7 --dk '<his words>'") {
			t.Fatalf("merged a PR left for dk, or the refusal does not name the command that clears it: %v\n%s", err, got)
		}
		last(t, w, "aaa", "failure "+golden[4])
		_, _ = w.sdlc("", "merge", "7", "--dk", "ship it")
		if c := w.calls(); !strings.Contains(c, "pr comment 7 --body dk said go on "+why+": ship it") {
			t.Fatalf("--dk did not post dk's go on the reason:\n%s", c)
		}
		said := func(login, body string) string {
			return strings.Replace(view, `"reviews":`, `"comments":[{"author":{"login":"`+login+`"},"body":"`+body+`"}],"reviews":`, 1)
		}
		// a go by another login, or on another reason, clears nothing
		for _, c := range [][2]string{{"drive-by", "dk said go on " + why + ": lgtm"}, {"dkoosis", "dk said go on Makefile it costs more: ok"}} {
			w.write("gh/pr-view-7", said(c[0], c[1]))
			if got, err := merge(w); err == nil {
				t.Errorf("%q by %s cleared the wait for dk:\n%s", c[1], c[0], got)
			}
		}
		// the repo's owner clears it on a PR another login opened
		w.write("gh/pr-view-7", strings.Replace(said("dkoosis", "dk said go on "+why+": ship it"), `{"author":{"login":"dkoosis"},"number"`, `{"author":{"login":"contributor"},"url":"https://github.com/dkoosis/r/pull/7","number"`, 1))
		if got, err := merge(w); err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		last(t, w, "aaa", "success "+golden[open])
	})
	// a finding fixed in a later commit, answered and resolved is not dk's
	// go: only --dk's words clear it (sdlc-f2km)
	t.Run("a resolved finding for dk", func(t *testing.T) {
		w := fresh(t)
		view := strings.Replace(fmt.Sprintf(medium, "bbb", reviewed), "{", `{"author":{"login":"dkoosis"},`, 1)
		w.write("gh/pr-view-7", view)
		w.write("gh/threads", strings.Replace(strings.Replace(fmt.Sprintf(thread, replier), "P2 · a wrong sum", "dk · it reverses a decision he made", 1), `"isResolved":false`, `"isResolved":true`, 1))
		if got, err := merge(w); err == nil || !strings.Contains(got, "ask dk in one line, and once he says go: sdlc merge 7 --dk") {
			t.Fatalf("a resolved thread cleared the wait for dk, or the refusal names no release:\n%v\n%s", err, got)
		}
		w.write("gh/pr-view-7", strings.Replace(view, `"reviews":`, `"comments":[{"author":{"login":"dkoosis"},"body":"dk said go on cmd/x.go it reverses a decision he made: ship it"}],"reviews":`, 1))
		if got, err := merge(w); err != nil {
			t.Fatalf("dk's go did not clear a resolved finding: %v\n%s", err, got)
		}
	})
	// the refusal names every reason the PR waits on dk for, and one
	// sdlc merge --dk with its key posts his go on each, so one answer clears
	// them all (sdlc-hbxx); a reason that came after he was shown them
	// refuses in turn
	t.Run("two reasons for dk", func(t *testing.T) {
		const two = `- dk Makefile:3 it costs more\n- dk ci.yml:1 it opens a secret\n`
		w := fresh(t)
		body := func(b string) string {
			return strings.Replace(fmt.Sprintf(medium, "aaa", reviewed), `"body":""`, `"body":"`+b+`"`, 1)
		}
		w.write("gh/pr-view-7", body(two))
		got, err := merge(w)
		on := regexp.MustCompile(`it waits for dk: Makefile it costs more; ci.yml it opens a secret; ask dk in one line, and once he says go: sdlc merge 7 --dk '<his words>' --on (\w+)`).FindStringSubmatch(got)
		if err == nil || on == nil {
			t.Fatalf("the refusal does not name both reasons for dk and the command that answers them:\n%v\n%s", err, got)
		}
		w.write("gh/pr-view-7", body(two+`- dk go.mod:2 it adds a dependency\n`))
		if got, err := w.sdlc("", "merge", "7", "--dk", "ship it", "--on", on[1]); err == nil || !strings.Contains(got, "go.mod it adds a dependency") || strings.Contains(w.calls(), "pr comment 7") {
			t.Fatalf("--dk posted a go on a reason dk was not shown, or did not name it:\n%v\n%s\n%s", err, got, w.calls())
		}
		w.write("gh/pr-view-7", body(two))
		_, _ = w.sdlc("", "merge", "7", "--dk", "ship it", "--on", on[1])
		if c := w.calls(); strings.Count(c, "pr comment 7") != 2 || !strings.Contains(c, "dk said go on Makefile it costs more: ship it") || !strings.Contains(c, "dk said go on ci.yml it opens a secret: ship it") {
			t.Errorf("--dk --on did not post one go on each reason:\n%s", c)
		}
	})
	// a pre-push finding for dk, listed in the PR body, holds it too
	t.Run("a pre-push finding for dk", func(t *testing.T) {
		w := fresh(t)
		w.write("gh/pr-view-7", strings.Replace(fmt.Sprintf(medium, "aaa", reviewed), `"body":""`, `"body":"x\n- dk Makefile:3 it changes what CI costs\n"`, 1))
		if got, err := merge(w); err == nil || !strings.Contains(got, "waits for dk: Makefile it changes what CI costs") {
			t.Fatalf("merged a PR left for dk:\n%v\n%s", err, got)
		}
	})
	// a body that opens with a do-not-merge line holds the PR for dk with
	// that line, until sdlc merge --dk posts his go on it (sdlc-vwhn)
	t.Run("a body that says not to merge", func(t *testing.T) {
		line := strings.ReplaceAll(holdBody, "**", "") // the line, its emphasis dropped
		w := fresh(t)
		view := strings.Replace(strings.Replace(fmt.Sprintf(medium, "aaa", reviewed), "{", `{"author":{"login":"dkoosis"},`, 1), `"body":""`, `"body":`+strconv.Quote(holdBody+"\n\n- `deploy/config.toml`: production `REDIRECT_URI`"), 1)
		w.write("gh/pr-view-7", view)
		if got, err := merge(w); err == nil || !strings.Contains(got, "it waits for dk: "+line) {
			t.Fatalf("merged a PR whose body says not to merge, or the refusal does not quote it:\n%v\n%s", err, got)
		}
		w.write("gh/pr-view-7", strings.Replace(view, `"reviews":`, `"comments":[{"author":{"login":"dkoosis"},"body":`+strconv.Quote("dk said go on "+line+": added it")+`}],"reviews":`, 1))
		if got, err := merge(w); err != nil {
			t.Fatalf("dk's go did not clear the hold: %v\n%s", err, got)
		}
	})
	// an unticked line by which the builder marks a decision as dk's holds the
	// PR, in the template's box or an acceptance clause, until his words on it
	// are recorded or it is ticked; the label ship put on the PR holds it when
	// a later body drops the line (sdlc-765w)
	t.Run("a decision the builder marked as dk's", func(t *testing.T) {
		const box, line = "x\n\n> [!IMPORTANT]\n> **dk decides:** keep the split? I would.\r\n", "dk decides: keep the split? I would."
		const labelled = `"labels":[{"name":"dk-reads"}],`
		said := func(why string) string {
			return `"comments":[{"author":{"login":"dkoosis"},"body":"dk said go on ` + why + `: yes"}],`
		}
		w := fresh(t)
		for _, c := range []struct{ name, body, more, why string }{
			{"the box", box, "", line},
			{"an unticked clause", "- [ ] dk decides the name first.\n", "", "dk decides the name first."},
			{"his go on another line", box, labelled + said("dk decides: the name."), line},
			{"his go on a longer line that begins the same", "dk decides: release\ndk decides: release: which date?\n", said("dk decides: release: which date?"), "dk decides: release"},
			{"his go on a longer line since ticked", "- [ ] dk decides: release\n- [x] dk decides: release: which date?\n", said("dk decides: release: which date?"), "dk decides: release"},
			{"a label whose line is gone", "x", labelled, dkLabelled},
			{"his go", box, labelled + said(line), ""},
			{"a ticked clause", "- [x] dk decides the name first.\n", labelled, ""},
			{"a label whose line went after his go", "x", labelled + said(line), ""},
			{"nothing to decide", "> dk decides: nothing new.\n", "", ""},
			{"prose", "The rows stay until\ndk decides on them.\n", "", ""},
		} {
			view := strings.Replace(fmt.Sprintf(medium, "aaa", reviewed), "{", `{"author":{"login":"dkoosis"},`+c.more, 1)
			w.write("gh/pr-view-7", strings.Replace(view, `"body":""`, `"body":`+strconv.Quote(c.body), 1))
			was := strings.Count(w.calls(), "pr merge 7")
			got, err := merge(w)
			merged := strings.Count(w.calls(), "pr merge 7") > was
			if c.why == "" && (err != nil || !merged) {
				t.Errorf("%s: not merged: %v\n%s", c.name, err, got)
			}
			if c.why != "" && (err == nil || merged || !strings.Contains(got, "it waits for dk: "+c.why+onceHeSays)) {
				t.Errorf("%s: merged, or the refusal does not give %q: %v\n%s", c.name, c.why, err, got)
			}
		}
	})
	// a gate in the same state with other words is written again
	t.Run("new words", func(t *testing.T) {
		w := fresh(t)
		w.write("gh/gate", golden[due])
		w.write("gh/pr-view-7", strings.Replace(fmt.Sprintf(medium, "aaa", reviewed), `"SUCCESS"}]`, `"SUCCESS"},{"context":"sdlc/gate","state":"FAILURE"}]`, 1))
		w.write("gh/threads", fmt.Sprintf(thread, finder))
		_, _ = merge(w)
		last(t, w, "aaa", "failure "+golden[finding])
	})
	t.Run("rated none", func(t *testing.T) {
		w := fresh(t)
		w.write("gh/rating", "none: it changes no code")
		w.write("gh/pr-view-7", fmt.Sprintf(medium, "aaa", ""))
		if got, err := merge(w); err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		last(t, w, "aaa", "success "+golden[open])
	})
	t.Run("a new head", func(t *testing.T) {
		w := fresh(t)
		w.write("gh/pr-view-7", fmt.Sprintf(medium, "aaa", reviewed))
		if got, err := merge(w); err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		w.write("gh/pr-view-7", fmt.Sprintf(medium, "bbb", ""))
		if got, err := merge(w); err == nil {
			t.Fatalf("merged a head no review read:\n%s", got)
		}
		last(t, w, "bbb", "failure "+golden[due])
		for _, got := range writes(w, "bbb") {
			if strings.HasPrefix(got, "success") {
				t.Errorf("the new head got a success gate: %q", got)
			}
		}
	})
	t.Run("a failed read or write never opens it", func(t *testing.T) {
		for _, flag := range []string{"threads-fails", "rating-fails", "status-fails"} {
			t.Run(flag, func(t *testing.T) {
				w := fresh(t)
				w.write("gh/pr-view-7", fmt.Sprintf(medium, "aaa", reviewed))
				w.write("gh/threads", fmt.Sprintf(thread, replier)) // answered: a success is what a failure must not write
				w.write("gh/"+flag, "")
				_, err := merge(w)
				got := writes(w, "aaa")
				switch {
				case flag == "status-fails" && err != nil:
					t.Errorf("a failed gate write stopped the merge's read: %v", err) // GitHub's required gate refuses the merge instead
				case flag != "status-fails" && slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "success") }):
					t.Errorf("a run with %s wrote success: %q", flag, got)
				}
			})
		}
	})
}

// Ship rates the PR it opens, and a PR rated none has its gate success at
// once, with no merge or sweep to read it first.
func TestScenarioGateAtRatingTime(t *testing.T) {
	w := newWorld(t)
	_, rating := shipRated(t, w, `[{"path":"cmd/x.go","additions":5}]`)
	if !strings.HasPrefix(rating, "none: ") || !strings.Contains(w.calls(), "state=success -f context=sdlc/gate -f description=no review or answer due") {
		t.Errorf("a PR rated none did not get a success gate when ship rated it (%q); calls:\n%s", rating, w.calls())
	}
}

// holdBody opens as a client PR's body did when sweep brought it up to main
// to merge before dk had acted on it (sdlc-vwhn).
const holdBody = "**Do not merge or deploy until dk has added `https://app.example.com/callback` in the vendor's developer portal.** The vendor refuses a redirect URI it does not list, so deploying first would break every sign-in."
