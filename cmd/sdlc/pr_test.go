package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Without gh, the open and the merged PRs give way to a note; the banner
// still prints, and says it could not check for a bead left open.
func TestPRsWithoutGH(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if prs, note := openPRs(context.Background()); prs != nil || note != "GitHub unavailable: not installed" {
		t.Errorf("open: got %v, %q", prs, note)
	}
	if prs, note := mergedPRs(context.Background(), shownWait); prs != nil || !strings.HasSuffix(note, ": not installed") {
		t.Errorf("merged: got %v, %q", prs, note)
	}
}

// A merged PRs' read that runs out names its own wait, not sourceWait.
func TestMergedReadNamesItsWait(t *testing.T) {
	ctx, cancel := within(context.Background(), time.Millisecond)
	defer cancel()
	<-ctx.Done()
	if got := why(ctx, ctx.Err()); got != "no answer in 1ms" {
		t.Errorf("got %q", got)
	}
}

// The scenario tests fake gh's PR list by branch and by search; this holds
// the fake to GitHub: beadPR finds sdlc-9hjg's PR, #510, merged, by its
// branch alone, and by its Closes line when the branch is not the bead's
// (sdlc-a4pe). No test reaches this machine's gh or HOME (TestMain), so it
// runs only when SDLC_GH names the real gh and GH_TOKEN lets it read the
// repo, as in SDLC_GH=$(command -v gh) GH_TOKEN=$(gh auth token); CI's daily
// audit sets both, its token from the repo secret GH_CONTRACT_TOKEN.
func TestBeadPRContract(t *testing.T) {
	gh := os.Getenv("SDLC_GH")
	if gh == "" || os.Getenv("GH_TOKEN") == "" {
		t.Skip("SDLC_GH names no gh, or GH_TOKEN is unset")
	}
	bin := t.TempDir()
	must(t, os.Symlink(gh, filepath.Join(bin, "gh")))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, title := range []string{"", "a branch the bead does not name"} {
		b := bead{ID: "sdlc-9hjg", Title: title}
		if p, unread := beadPR(t.Context(), b, time.Date(2026, 11, 6, 9, 0, 0, 0, time.UTC)); p == nil || p.Number != 510 || p.State != "MERGED" || unread != "" {
			t.Errorf("branch %s: got %+v, %q; want #510 merged", branchName(b), p, unread)
		}
	}
}

// The fakes' labels field is as GitHub gives it: gh reads every field of
// prFields, and a public PR's label by its name. Making a label and putting it
// on a PR has no such test, as the audit's token only reads. It runs as
// TestBeadPRContract does.
func TestPRLabelsContract(t *testing.T) {
	gh := os.Getenv("SDLC_GH")
	if gh == "" || os.Getenv("GH_TOKEN") == "" {
		t.Skip("SDLC_GH names no gh, or GH_TOKEN is unset")
	}
	bin := t.TempDir()
	must(t, os.Symlink(gh, filepath.Join(bin, "gh")))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	var p pr
	if err := ghJSON(t.Context(), &p, "pr", "view", "15294", "-R", "cli/cli", "--json", prFields); err != nil || !slices.Contains(p.Labels, label{"dependencies"}) {
		t.Errorf("labels %v, %v; want dependencies among them", p.Labels, err)
	}
}

// closeMerged closes the open bead a merged PR closes, this repo's or
// another's, and decides to view the PR before the goroutine that drops a
// reopened bead starts, so the two do not race on its beads
// (sdlc-v2y3.61): go test -race reports the race, which the scenarios, run
// as a subprocess, cannot see. Another repo's PR is not viewed, so no
// second subprocess orders the two goroutines and hides the race.
func TestCloseMergedClosesOpenBead(t *testing.T) {
	fakeBins(t, t.TempDir(), map[string]string{
		"gh": `case "$1 $2" in
"pr view") echo '{"number":7,"body":"Closes: sdlc-x","baseRefName":"main"}';;
esac`,
		"bd": `case "$1" in
history) echo '[]';;
show) echo '[{"id":"sdlc-x"}]';;
esac`,
	})
	at := time.Now().Add(-time.Hour)
	for _, tc := range []struct {
		name string
		p    pr
		want string
	}{
		{"this repo's", pr{Number: 7, Body: "Closes: sdlc-x", Base: branchMain, MergedAt: at}, "closed sdlc-x: #7 merged"},
		{"another repo's", pr{Number: 8, Body: "Closes: sdlc-x", Base: branchMain, MergedAt: at, URL: "https://github.com/o/cc/pull/8", Elsewhere: true}, "closed sdlc-x: cc#8 merged"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			said, unclosed, ok := closeMerged(t.Context(), []pr{tc.p}, []bead{{ID: "sdlc-x"}}, sourceWait)
			if want := []string{tc.want}; !ok || len(unclosed) > 0 || !slices.Equal(said, want) {
				t.Errorf("closeMerged = %q, %v; want %q, true", said, ok, want)
			}
		})
	}
}

// TestStatusDue fakes the search for merged PRs that name a stalled bead;
// this holds the fake to GitHub: the search finds sdlc-qzd0's #503, which
// prFor takes by its branch, and mnemd's #868, which closes repo-standard's
// cfm-pxx.8 from another repo, and #882, which only mentions sdlc-qzd0, is
// not taken (sdlc-e2rp). It runs as TestBeadPRContract does.
func TestMergedForContract(t *testing.T) {
	gh := os.Getenv("SDLC_GH")
	if gh == "" || os.Getenv("GH_TOKEN") == "" {
		t.Skip("SDLC_GH names no gh, or GH_TOKEN is unset")
	}
	bin := t.TempDir()
	must(t, os.Symlink(gh, filepath.Join(bin, "gh")))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	prs, err := mergedFor(t.Context(), ".", []owed{{b: bead{ID: "sdlc-qzd0"}}, {b: bead{ID: "cfm-pxx.8"}}})
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"sdlc-qzd0": "sdlc#503", "cfm-pxx.8": "mnemd#868"} {
		if p := prFor(prs, id); p == nil || p.name() != want || p.MergedAt.IsZero() {
			t.Errorf("%s: got %+v; want %s, merged", id, p, want)
		}
	}
}

// The sweep's merged list and its search of other repos each have all of
// mergedWait: a list that takes most of it leaves the search its own time, and
// a read that runs out still stops the build, named, though the other answered
// (sdlc-da2v). It calls closeMergedBeads, not run(), as only the variable
// shortens the wait. The gh here is an injected delay; TestBeadPRContract
// holds the scenario tests' fake to GitHub.
func TestMergedReadsEachHaveTheirOwnWait(t *testing.T) {
	for name, tt := range map[string]struct {
		wait         time.Duration
		list, search string // seconds each takes
		want         string // "" for a read that succeeds
	}{
		"a slow list, then the search": {5 * time.Second, "3", "3", ""},
		"a list that never answers":    {2 * time.Second, "20", "0", "merged PRs unavailable, so a bead they closed may still show open: no answer in 2s"},
		"a search that never answers":  {2 * time.Second, "0", "20", "merged PRs in other repos unavailable, so a bead they closed may still show open: no answer in 2s"},
	} {
		t.Run(name, func(t *testing.T) {
			shorten(t, &mergedWait, tt.wait)
			retries := ghRetries
			ghRetries = nil
			t.Cleanup(func() { ghRetries = retries })
			bin := t.TempDir()
			must(t, linkFake(bin, "gh", `case "$1 $2" in "pr list") s=`+tt.list+`;; *) s=`+tt.search+`;; esac; [ $s = 20 ] && exec sleep 20; sleep $s; echo '[]'`))
			must(t, linkFake(bin, "bd", `echo '[]'`))
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Chdir(t.TempDir())
			_, _, err := closeMergedBeads(t.Context(), "")
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// A bead whose history bd does not give in time stays open though a PR that
// closes it merged, said and kept from the build, as it may be reopened for
// more work: a history took 7.3s on a loaded Mac (sdlc-da2v). The delay is
// injected.
func TestCloseMergedLeavesABeadWhoseHistoryIsUnread(t *testing.T) {
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	must(t, linkFake(bin, "bd", `echo "$*" >> "`+log+`"; [ "$1" = history ] && exec sleep 20; echo '[]'`))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// merged in another repo, so its own report, not this one, reads its rating
	p := pr{Number: 7, Base: branchMain, Body: "Closes: ex-r", MergedAt: time.Now(), Elsewhere: true, URL: "https://github.com/o/plugins/pull/7"}
	said, unclosed, ok := closeMerged(t.Context(), []pr{p}, []bead{{ID: "ex-r"}}, time.Second)
	if want := "ex-r stays open: whether it was reopened since plugins#7 merged: not read: bd history: no answer in 1s"; !slices.Equal(said, []string{want}) || !unclosed["ex-r"] || !ok {
		t.Errorf("got %q, %v, %v; want %q", said, unclosed, ok, want)
	}
	calls, err := os.ReadFile(log)
	must(t, err)
	if strings.Contains(string(calls), "close ") {
		t.Errorf("the bead was closed:\n%s", calls)
	}
}

// The sweep gives bd's history mergedWait, not the banner's sourceWait: one
// slower than sourceWait is read, so the bead it shows reopened is neither
// closed nor kept from the build (sdlc-da2v). The delay is injected.
func TestSweepWaitsForSlowHistory(t *testing.T) {
	shorten(t, &sourceWait, time.Second)
	bin := t.TempDir()
	must(t, linkFake(bin, "gh", `case "$1 $2" in "pr list") echo '[{"number":7,"baseRefName":"main","mergedAt":"2026-12-28T11:00:00Z","body":"Closes: ex-r"}]';; "pr view") echo '{"number":7,"baseRefName":"main"}';; *) echo '[]';; esac`))
	must(t, linkFake(bin, "bd", `case "$1" in history) sleep 2; echo '[{"Issue":{"id":"ex-r","closed_at":"2026-12-28T12:00:00Z"}}]';; list) echo '[{"id":"ex-r","status":"open"}]';; *) echo '[]';; esac`))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Chdir(t.TempDir())
	if said, unclosed, err := closeMergedBeads(t.Context(), ""); len(said) > 0 || len(unclosed) > 0 || err != nil {
		t.Errorf("got %q, %v, %v; want the bead left to build", said, unclosed, err)
	}
}
