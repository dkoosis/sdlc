package main

import (
	"context"
	"testing"
	"time"
)

// TestLandBumpWaitsForChecksToRegister: right after gh pr create, gh says
// "no checks reported"; the bump waits and then merges, rather than leaving the
// PR open with a false line that its checks failed.
func TestLandBumpWaitsForChecksToRegister(t *testing.T) {
	dir := t.TempDir()
	old := checkWait
	checkWait = time.Millisecond
	t.Cleanup(func() { checkWait = old })
	fakeBins(t, dir, map[string]string{
		"gh": `n=$(cat "` + dir + `/n" 2>/dev/null || echo 0); echo $((n+1)) > "` + dir + `/n"
[ "$n" -lt 2 ] && { echo "no checks reported on the 'x' branch" >&2; exit 1; }; exit 0`,
		"sdlcfake": "exit 0",
	})
	t.Setenv("SDLC_BIN", dir+"/sdlcfake")
	if got := (Health{Minutes: 1}).landBump(context.Background(), dir, "7"); got != "PR #7 merged" {
		t.Errorf("landBump = %q, want PR #7 merged", got)
	}
}
