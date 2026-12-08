package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// pullTimeout is the longest one repo's bd dolt pull may take.
const pullTimeout = time.Minute

// pullNotesFile is the banner's notes file for the pull: one line naming the
// repos it could not pull or push, or no file when it synced them all.
func pullNotesFile() string { return filepath.Join(repoNotesDir(), "beads.txt") }

// pullBeads pulls each repo's beads from its Dolt remote, then pushes them,
// so a bead filed on another machine, as trixi's nightly learn pass files
// and pushes them, shows here within 15 minutes, and a bead closed here
// reaches trixi as soon: bd neither pulls nor pushes on its own. A push with
// nothing ahead of the remote changes nothing. A pull that stomps on a stale
// remote pushes, then pulls again; if that push fails, its reason is the one named. The 15-minute job runs it, outside any
// session, so no session waits on it and an offline Mac fails none; a dry
// run does not pull. A repo with no bd database or no remote has nothing to
// sync; one whose remote nothing was pushed to is pushed. The repos it could
// not pull or push are one banner line until a later run syncs them.
func (h Health) pullBeads(ctx context.Context) error {
	repos, _ := h.repos()
	if len(repos) == 0 { // Root unread: nothing ran, so the last line stands
		return nil
	}
	var whys []string              // each reason, in the order first met
	byWhy := map[string][]string{} // the repos that failed for it
	failed := 0
	for _, dir := range repos {
		if !exists(filepath.Join(dir, ".beads", "embeddeddolt")) {
			continue
		}
		pushed, pushFailed := false, false
		err := doltPull(ctx, dir)
		if err != nil && stompedByMerge(err.Error()) {
			if perr := doltPush(ctx, dir); perr != nil {
				err, pushFailed = perr, true // the push's reason, not the stomp
			} else {
				pushed = true
				err = doltPull(ctx, dir)
			}
		}
		if err != nil && !pushFailed && unpushedRemote(err.Error()) {
			err = nil // nothing to pull, but this repo's beads still go up
		}
		if err == nil && !pushed {
			err = doltPush(ctx, dir)
			pushFailed = err != nil
		}
		if err == nil || (!pushFailed && nothingToPull(err.Error())) { // a push's words say nothing of the pull
			continue
		}
		why := pullWhy(err.Error())
		if pushFailed {
			why = "push: " + why
		}
		if byWhy[why] == nil {
			whys = append(whys, why)
		}
		byWhy[why] = append(byWhy[why], filepath.Base(dir))
		failed++
	}
	if failed == 0 {
		return writeLines(pullNotesFile(), nil)
	}
	each := make([]string, 0, len(whys))
	for _, why := range whys {
		each = append(each, strings.Join(byWhy[why], ", ")+": "+why)
	}
	line := fmt.Sprintf("beads not synced in %s, so a bead filed or closed on trixi or this Mac may not show on the other: %s. Ask Claude to look into it.",
		plural(failed, "repo"), strings.Join(each, "; "))
	return writeLines(pullNotesFile(), [][]string{{line}})
}

// doltPull runs bd dolt pull in dir, for at most pullTimeout.
func doltPull(ctx context.Context, dir string) error {
	pull, cancel := context.WithTimeout(ctx, pullTimeout)
	defer cancel()
	_, err := commandIn(pull, dir, "bd", "dolt", "pull")
	return err
}

// doltPush runs bd dolt push in dir, for at most pullTimeout. A pull stomps
// on a remote whose main still tracks the events table bd has since dropped
// from versioning, even when local main is only ahead of it; a push brings
// that remote level, and one that has moved on refuses it.
func doltPush(ctx context.Context, dir string) error {
	push, cancel := context.WithTimeout(ctx, pullTimeout)
	defer cancel()
	_, err := commandIn(push, dir, "bd", "dolt", "push")
	return err
}

// stompedByMerge is whether bd's error says the merge would stomp local
// changes, as a pull from a stale remote does.
func stompedByMerge(msg string) bool { return strings.Contains(msg, "stomped by merge") }

// nothingToPull is whether bd's error says the repo has no Dolt remote, or
// one nothing was ever pushed to.
func nothingToPull(msg string) bool {
	return strings.Contains(msg, "no remote") || strings.Contains(msg, "No remotes configured") || unpushedRemote(msg)
}

// unpushedRemote is whether bd's error says the repo's Dolt remote has had
// nothing pushed to it.
func unpushedRemote(msg string) bool { return strings.Contains(msg, "no branches found in remote") }

// pullWhy is bd's reason a pull failed, after its last "error: ", on one line.
func pullWhy(msg string) string {
	why := msg
	if i := strings.LastIndex(strings.ToLower(msg), "error: "); i >= 0 {
		why = msg[i+len("error: "):]
	}
	return strings.TrimSuffix(oneLine(why), ".")
}
