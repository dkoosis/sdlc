package main

import (
	"context"
	"os"
	"path/filepath"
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
	if prs, note := mergedPRs(context.Background()); prs != nil || !strings.HasSuffix(note, ": not installed") {
		t.Errorf("merged: got %v, %q", prs, note)
	}
}

// A merged PRs' read that runs out names its own wait, not sourceWait.
func TestMergedReadNamesItsWait(t *testing.T) {
	shorten(t, &mergedWait, time.Millisecond)
	ctx, cancel := mergedRead(context.Background())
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
// repo, as in SDLC_GH=$(command -v gh) GH_TOKEN=$(gh auth token); CI has
// neither.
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
