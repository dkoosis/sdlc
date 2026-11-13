package main

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The gate is a commit status on a PR's head that is pending while its
// Claude review or an answer to a finding is due, so GitHub's merge button
// waits for both (sdlc-yvq5). Its words are the golden file's, in order.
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
		w.write("gh/rating", "medium: snipe scores it 0.30 and it changes 10 lines of code\n")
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
		if got, err := merge(w); err == nil {
			t.Fatalf("merged with the review due:\n%s", got)
		}
		last(t, w, "aaa", "pending "+golden[due])
		w.write("gh/pr-view-7", fmt.Sprintf(medium, "aaa", reviewed))
		w.write("gh/threads", fmt.Sprintf(thread, finder))
		if got, err := merge(w); err == nil {
			t.Fatalf("merged with a finding unanswered:\n%s", got)
		}
		last(t, w, "aaa", "pending "+golden[finding])
		w.write("gh/threads", fmt.Sprintf(thread, replier))
		if got, err := merge(w); err != nil {
			t.Fatalf("%v\n%s", err, got)
		}
		last(t, w, "aaa", "success "+golden[open])
		if c := w.calls(); strings.Index(c, "state=success -f context=sdlc/gate") > strings.Index(c, "pr merge 7") {
			t.Errorf("the merge came before the gate turned success:\n%s", c)
		}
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
		last(t, w, "bbb", "pending "+golden[due])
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

// When a paid bot's review is due, the gate does not send anyone to a
// Claude review that sdlc review --pr would refuse.
func TestScenarioGateNamesTheBotsTurn(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.git("push", "-q", "origin", "feat:main")
	w.write("gh/rating", "medium: snipe scores it 0.30 and it changes 10 lines of code\n")
	w.write("gh/pr-view-7", `{"number":7,"title":"feat: x","headRefName":"feat","statusCheckRollup":[{"status":"COMPLETED","conclusion":"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"}],"files":[{"path":"cmd/x.go","additions":10}],"body":"","headRefOid":"aaa"}`)
	_, _ = w.sdlc("", "merge", "7")
	var gate string
	for line := range strings.SplitSeq(w.calls(), "\n") {
		if strings.Contains(line, "context=sdlc/gate") {
			gate = line
		}
	}
	raw, _ := os.ReadFile("testdata/gate.golden")
	golden := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if !strings.HasSuffix(gate, "state=pending -f context=sdlc/gate -f description="+golden[3]) {
		t.Errorf("the gate on a bot's turn: %q", gate)
	}
}

// A gate already in the state it should be in is not written again, so
// repeated sweeps do not push the rating off the head's status list.
func TestScenarioGateWrittenOnce(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.branch()
	w.git("push", "-q", "origin", "feat:main")
	w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\ncopilot\t2999-10-21\n")
	w.write("gh/rating", "medium: snipe scores it 0.30 and it changes 10 lines of code\n")
	w.write("gh/pr-view-7", `{"number":7,"title":"feat: x","headRefName":"feat","statusCheckRollup":[{"status":"COMPLETED","conclusion":"SUCCESS"},{"context":"sdlc/review","state":"SUCCESS"},{"context":"sdlc/gate","state":"PENDING"}],"files":[{"path":"cmd/x.go","additions":10}],"body":"","headRefOid":"aaa"}`)
	_, _ = w.sdlc("", "merge", "7")
	if strings.Contains(w.calls(), "context=sdlc/gate") {
		t.Errorf("a pending gate on a PR still waiting for its review was written again:\n%s", w.calls())
	}
}
