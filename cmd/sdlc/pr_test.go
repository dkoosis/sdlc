package main

import (
	"context"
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
