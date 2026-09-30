package main

import (
	"context"
	"testing"
)

// Without gh, the open PRs give way to a note; the banner still prints.
func TestOpenPRsWithoutGH(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	prs, note := openPRs(context.Background())
	if prs != nil || note != "GitHub unavailable: not installed" {
		t.Errorf("got %v, %q", prs, note)
	}
}
