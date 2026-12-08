package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Lease is `sdlc --hook lease`, the PreToolUse hook run before each tool
// call: in a worktree under .claude/worktrees/ whose branch names a bead,
// it renews that bead's lease, at most once a leaseEvery. bd lets a lease
// lapse after five minutes with no heartbeat, and a session or background
// agent builds far longer, so a peer read its bead as abandoned
// (sdlc-dlq6). bd refuses the heartbeat of a bead this actor does not
// hold, and that refusal, like every error, is dropped: it prints nothing
// and never blocks the call.
type Lease struct{}

// leaseEvery is how often the hook renews one branch's lease: well inside
// bd's five minutes, and seldom enough that most tool calls run no bd.
const leaseEvery = time.Minute

func (Lease) run(ctx context.Context, in io.Reader) {
	var hook struct {
		Cwd string `json:"cwd"`
	}
	if json.NewDecoder(in).Decode(&hook) != nil || hook.Cwd == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, wipWait)
	defer cancel()
	wt, branch, ok := sdlcWorktree(ctx, hook.Cwd)
	if !ok {
		return
	}
	f := strings.SplitN(branch, "-", 3) // the bead's id is the name's first two words (branchName)
	if len(f) < 3 {
		return
	}
	stamp := filepath.Join(stateDir(), "lease", strings.ReplaceAll(wt, "/", "-"))
	if st, err := os.Stat(stamp); err == nil && time.Since(st.ModTime()) < leaseEvery {
		return
	}
	if _, err := command(ctx, "bd", "-C", wt, "heartbeat", f[0]+"-"+f[1]); err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(stamp), 0o755) // WriteFile fails if it failed
	_ = os.WriteFile(stamp, nil, 0o600)
}

// sdlc lease is one of the commands; its place orders --help.
var _ = addCommand(145, "lease", "As --hook lease, before each tool call: renew the lease on the bead a worktree's branch names, at most once a minute.", func() cmd { return &Lease{} }, `hidden:""`)

func (l Lease) do(ctx context.Context, e env) int {
	l.run(ctx, e.in) // a PreToolUse hook that never blocks a call: it prints nothing and exits 0
	return 0
}
