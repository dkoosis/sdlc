package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Merge merges a PR that is green and answered (SPEC.md, R14).
type Merge struct {
	PR   int           `arg:"" help:"The PR's number."`
	DK   string        `help:"dk's words saying go on a PR a review left for him; posted on the PR first."`
	On   string        `help:"The key the refusal gave for the reasons dk was shown; --dk posts his go on each of them while they are still the PR's reasons, and on the first alone without it."`
	Wait time.Duration `default:"30m" help:"How long merge waits for the PR's running CI before it stops and says so; 0 waits not at all. Run it in the background: it ends on one line, merged or why not."`
}

// dkSaid begins the PR comment sdlc merge --dk posts, "dk said go on
// <reason>: <his words>": dk's go-ahead on the reason a review left the PR
// for him (forDK). It clears that reason alone, and only from the PR's
// author or the repo's owner, so a later reason or a comment by anyone else
// clears nothing.
const dkSaid = "dk said go on "

// dkLine is a pre-push finding of severity dk as the PR body's review
// section lists it: "- [model ]dk <path>:<line> <reason>".
var dkLine = regexp.MustCompile(`(?m)^- (?:\S+ )?dk (\S+):\d+ (.+)$`)

// doNotMerge is a line that says not to merge: "Do not merge", "Don't
// merge until", "DO NOT MERGE", "Please don't merge", after any marks and
// one label ("⚠️ Warning: Do not merge").
var doNotMerge = regexp.MustCompile(`(?i)^[^\pL]*(?:\pL+:[^\pL]*)?(?:please,? )?(?:do not|don't|don’t|dont) merge\b`)

// holdLine is the PR body's opening line, its emphasis dropped, when it says
// not to merge, else "": the author held the PR until dk acts, as
// a client PR's author did (sdlc-vwhn). A later line holds nothing, as a
// body may quote one.
func holdLine(body string) string {
	for l := range strings.SplitSeq(body, "\n") {
		l = unmarked(l)
		if l == "" {
			continue
		}
		if doNotMerge.MatchString(l) {
			return l
		}
		return ""
	}
	return ""
}

// unmarked is a line of markdown without its emphasis and the heading,
// quote and space marks it opens with.
func unmarked(l string) string {
	return strings.TrimSpace(strings.TrimLeft(strings.ReplaceAll(strings.ReplaceAll(l, "**", ""), "__", ""), "#>*_ \t"))
}

// dkDecides is a line, its marks dropped (unmarked), by which a builder marks
// a decision as dk's: the PR template's box, "dk decides: …", or an acceptance
// clause's checkbox, "- [ ] dk decides …", its tick the first group.
var dkDecides = regexp.MustCompile(`(?i)^(?:[-+] )?(?:\[([ x])\]\s*(dk decides\b.*)|(dk decides:.*))$`)

// dkNothing is a dkDecides line that says there is nothing to decide.
var dkNothing = regexp.MustCompile(`(?i)^dk decides:?\s*nothing\b`)

// decisions is each line of a PR body that marks a decision as dk's and is
// not ticked (dkDecides), and all such lines, the ticked ones too.
func decisions(body string) (open, all []string) {
	for l := range strings.SplitSeq(body, "\n") {
		m := dkDecides.FindStringSubmatch(unmarked(l))
		if len(m) != 4 || dkNothing.MatchString(m[2]+m[3]) {
			continue
		}
		all = append(all, m[2]+m[3])
		if !strings.EqualFold(m[1], "x") {
			open = append(open, m[2]+m[3])
		}
	}
	return open, all
}

// dkLabelled is the reason a PR labelled dkReads waits for dk when its body
// no longer has the line that earned the label.
const dkLabelled = "it is labelled " + dkReads

// forDK is the reason a review or the PR's builder gave for dk to judge the
// PR before it merges, or "" when none did or dk has said go (dkSaid): a body
// that opens with a do-not-merge line (holdLine) or has an unticked line that
// marks a decision as his (decisions), the label dkReads, a review thread of
// severity dk, resolved or not, or a pre-push finding of severity dk in the body.
func (p pr) forDK(threads []thread) string {
	if w := p.dkWaits(threads); len(w) > 0 {
		return w[0]
	}
	return ""
}

// dkWaits is each reason forDK reads that dk has not said go on: the body's
// hold line (holdLine), each decision its builder marked as his (decisions),
// then each finding for dk. The label dkReads is a reason only when the body
// has neither line and dk has said go on nothing, so a body rewritten without
// its line still waits.
func (p pr) dkWaits(threads []thread) []string {
	var reasons []string
	if line := holdLine(p.Body); line != "" {
		reasons = append(reasons, line)
	}
	open, all := decisions(p.Body)
	reasons = append(reasons, open...)
	if len(reasons) == 0 && len(all) == 0 && slices.ContainsFunc(p.Labels, func(l label) bool { return l.Name == dkReads }) && len(p.goes()) == 0 {
		reasons = append(reasons, dkLabelled)
	}
	for _, t := range threads {
		if why := t.forDK(); why != "" { // resolving its thread is not his go: only dkSaid is
			reasons = append(reasons, why)
		}
	}
	for _, m := range dkLine.FindAllStringSubmatch(p.Body, -1) {
		reasons = append(reasons, m[1]+" "+m[2]) // the line moves with each push; the reason does not
	}
	return p.unsaid(reasons)
}

// goes is what dk said go on in p's comments (dkSaid), each as
// "<reason>: <his words>".
func (p pr) goes() []string {
	owner := p.owner() // dk's login: sdlc merge --dk posts from it
	var said []string
	for _, c := range p.Comments {
		if on, ok := strings.CutPrefix(c.Body, dkSaid); ok && (c.Author.Login == p.Author.Login || c.Author.Login == owner) {
			said = append(said, on)
		}
	}
	return said
}

// unsaid is each of reasons that dk has not said go on. One reason may begin
// another, so a go counts for the longest it names, a decision since ticked
// included, and for no other.
func (p pr) unsaid(reasons []string) []string {
	_, all := decisions(p.Body)
	all = append(all, reasons...)
	went := map[string]bool{}
	for _, on := range p.goes() {
		longest := ""
		for _, why := range all {
			if len(why) > len(longest) && strings.HasPrefix(on, why+": ") {
				longest = why
			}
		}
		went[longest] = true
	}
	return slices.DeleteFunc(reasons, func(why string) bool { return went[why] })
}

// decidedBody is p's body with the box of each decision dk has said go on
// (decisions) ticked, as his go made that clause true.
func (p pr) decidedBody() string {
	open, _ := decisions(p.Body)
	left := p.unsaid(open)
	lines := strings.Split(p.Body, "\n")
	for i, l := range lines {
		if d, _ := decisions(l); len(d) > 0 && !slices.Contains(left, d[0]) {
			lines[i] = strings.Replace(l, "[ ]", "[x]", 1)
		}
	}
	return strings.Join(lines, "\n")
}

// dkKey names the list of reasons dk was shown (dkWaits): its hash's
// first eight hex digits. sdlc merge --dk --on posts his go on every reason
// only while the PR's reasons still make that key, so a reason that came
// after he was briefed refuses in turn.
func dkKey(why []string) string {
	sum := sha256.Sum256([]byte(strings.Join(why, "\n")))
	return hex.EncodeToString(sum[:4])
}

// dkGo is the command that posts dk's go on each of why, the reasons PR n
// waits on him for.
func dkGo(n string, why []string) string {
	return "sdlc merge " + n + " --dk '<his words>' --on " + dkKey(why)
}

// onceHeSays comes before the command that releases a PR held for dk. It
// asks for one line, as a session is told to put each question of his.
const onceHeSays = "; ask dk in one line, and once he says go: "

// onceDKSays ends a line that says p waits for dk with the command that
// releases it (dkGo), in the words sdlc merge and the sweep share.
func (p pr) onceDKSays(threads []thread) string {
	return onceHeSays + dkGo(strconv.Itoa(p.Number), p.dkWaits(threads))
}

// forDK is the thread's path and reason when its finding is of severity dk
// ("<mark> · dk · <reason>", as ask posts it), else "".
func (t thread) forDK() string {
	if len(t.Opener.Nodes) == 0 {
		return ""
	}
	head, _, _ := strings.Cut(t.Opener.Nodes[0].Body, "\n")
	if _, reason, ok := strings.Cut(head, " · "+sevDK+" · "); ok {
		return t.Path + " " + reason
	}
	return ""
}

// thread is one inline review finding and who wrote in it, oldest first,
// and the finding's own text (opener).
type thread struct {
	Resolved bool   `json:"isResolved"`
	Path     string `json:"path"`
	Comments struct {
		Nodes []say `json:"nodes"`
	} `json:"comments"`
	Opener struct {
		Nodes []say `json:"nodes"`
	} `json:"opener"`
}

// unanswered reports whether no one but the finding's author (author) has
// written in the thread and it is not resolved. The finding of a reviewer
// the engine runs is posted from dk's login, as is the builder's reply, so
// any reply answers it.
func (t thread) unanswered() bool {
	c := t.Comments.Nodes
	if t.Resolved || len(c) == 0 {
		return false
	}
	if len(t.Opener.Nodes) > 0 {
		if author(c[0].Author.Login, t.Opener.Nodes[0].Body) == claude.name {
			return len(c) == 1
		}
	}
	return author(c[len(c)-1].Author.Login, "") == author(c[0].Author.Login, "")
}

// threadFields is what the engine reads of a review thread: the authors in
// it and the first comment's text alone, as bots write long comments.
const threadFields = `isResolved path comments(first: 50) { nodes { author { login } } } opener: comments(first: 1) { nodes { body } }`

const threadsQuery = `query($owner: String!, $repo: String!, $n: Int!) {
  repository(owner: $owner, name: $repo) { pullRequest(number: $n) {
    reviewThreads(first: 100) { nodes { ` + threadFields + ` } }
  } }
}`

func (m Merge) run(ctx context.Context, out io.Writer) error {
	if old := selfOutdated(); old != "" {
		return errors.New(old)
	}
	n := strconv.Itoa(m.PR)
	if m.DK != "" { // each reason the PR waits on dk for gets his go
		p, threads, err := readPRWith(ctx, n, rated)
		if err != nil {
			return err
		}
		// his words go on the reasons he was briefed on: each the refusal
		// named (--on its key), so one answer clears them all (sdlc-hbxx), or
		// the first alone; a reason after them refuses in turn, so he sees each
		waits := p.dkWaits(threads)
		switch {
		case m.On != "" && len(waits) > 0 && m.On != dkKey(waits):
			return fmt.Errorf("#%s not merged: the reasons it waits on dk for changed since he was shown them; these hold it now: %s%s%s", n, strings.Join(waits, "; "), onceHeSays, dkGo(n, waits))
		case m.On == "" && len(waits) > 1:
			waits = waits[:1]
		}
		for _, why := range waits {
			if _, err := command(ctx, "gh", "pr", "comment", n, "--body", dkSaid+why+": "+m.DK); err != nil {
				return fmt.Errorf("#%s not merged: dk's words were not posted: %w", n, err)
			}
		}
	}
	before := readReruns() // a rerun recorded after this read is this call's (staleAttempt)
	ciEnd, waited := time.Now().Add(m.Wait), false
	var bareHead string // the last head read with no CI on it, and since when
	var bareSince time.Time
	for updates := 0; ; {
		p, threads, err := readPR(ctx, n)
		if err != nil {
			return err
		}
		benchNotices(p, time.Now())
		unmet, prose, uerr := unreplayed(ctx, p, nil)
		p.Unreplayed, p.ReplayProse = unmet, prose
		w, _, reason := waitsOn(p, threads, benched(time.Now()))
		if p.State == prClosed {
			reason = "it is closed"
		}
		if p.State != prMerged && w == onBehind { // a closed PR has no Behind (readPRWith)
			if updates == mergeUpdates {
				return fmt.Errorf("#%s not merged: main moved again each of the %d times it was brought up to main and its CI ran: sdlc merge %s", n, mergeUpdates, n)
			}
			if err := bringUp(ctx, out, p); err != nil {
				return fmt.Errorf("#%s not merged: %w", n, err)
			}
			updates++
			continue // the read above says what its CI said
		}
		// a run sdlc reran is waited on like any running CI, so one call
		// sees it through (sdlc-53y1); a run stalled again is reported
		blocked, reran := false, false
		if p.State != prMerged && p.State != prClosed && mayUnstick(w) && staleAttempt(p, before) {
			reran = true // GitHub still lists the attempt it reran
		} else if p.State != prMerged && p.State != prClosed && mayUnstick(w) {
			said, b, err := unstick(ctx, p)
			blocked, reran = b, !b && said != ""
			if err != nil {
				return fmt.Errorf("#%s not merged: %w", n, err)
			}
			if blocked {
				reason = said
			} else if reran {
				if err := write(out, "#"+n+": "+said+"\n"); err != nil {
					return err
				}
				reason = "its CI runs again: sdlc merge " + n + " once it finishes"
			}
		}
		stuck := p.State != prMerged && p.State != prClosed && w == onRunning && !reran && !blocked && stuckCI(ctx, p)
		if stuck { // no CI run started on its head: waiting cannot help (sdlc-s81z)
			reason = noCIRun(p)
		}
		if p.State != prMerged && p.State != prClosed && (reran || (w == onRunning || w == onUnknown) && !blocked && !stuck) { // it waits for CI itself, so no caller polls (sdlc-tew5)
			left := time.Until(ciEnd)
			if left <= 0 {
				if m.Wait == 0 {
					return fmt.Errorf("#%s not merged: %s", n, reason)
				}
				if !p.hasCI() {
					return fmt.Errorf("#%s not merged: no CI check showed on its head in %s: gh pr checks %s", n, limitText(m.Wait), n)
				}
				return fmt.Errorf("#%s not merged: its CI still runs after %s, the limit --wait set: sdlc merge %s --wait %s", n, limitText(m.Wait), n, limitText(max(2*m.Wait, time.Hour)))
			}
			noCI := fmt.Errorf("#%s not merged: no CI check showed on its head in %s, so no CI started: gh pr checks %s", n, limitText(checksWait), n)
			// watchChecks says none only of a head with no check at all; one
			// that shows only a bot's skip is timed here, on a fresh read
			switch {
			case p.hasCI() || reran:
				bareSince = time.Time{}
			case bareSince.IsZero() || p.Head != bareHead:
				bareHead, bareSince = p.Head, time.Now()
			case time.Since(bareSince) > checksWait:
				return noCI
			}
			if !waited {
				waited = true
				if err := write(out, "#"+n+": CI is running: waiting for it, limit "+limitText(m.Wait)+"\n"); err != nil {
					return err
				}
			}
			wctx, cancel := context.WithTimeout(ctx, left)
			none := watchChecks(wctx, n)
			cancel()
			if none && !p.hasCI() { // no check showed in checksWait: no CI started, and a longer wait cannot help
				return noCI
			}
			select { // watchChecks ends at once when gh is not read, so the next read waits ciPoll
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(min(ciPoll, max(time.Until(ciEnd), 0))):
			}
			continue
		}
		if p.State != prMerged {
			if reason == "" && uerr != nil {
				reason = uerr.Error()
			}
			if w == onDK {
				reason += p.onceDKSays(threads)
			}
			if reason != "" {
				return fmt.Errorf("#%s not merged: %s", n, reason)
			}
		}
		msg, err := land(ctx, p)
		if msg != "" { // the PR is merged, even when a step of settle failed
			msg += afterMergeLine + "\n"
		}
		if werr := write(out, msg); err == nil {
			err = werr
		}
		return err
	}
}

// mergeUpdates is how many times sdlc merge brings a PR up to main before it
// stops: each merge to main while its CI runs puts it behind again.
const mergeUpdates = 3

// ciPoll is the least time between two reads of a PR whose CI merge waits
// for. SDLC_CI_POLL, a test's, shortens it.
var ciPoll = func() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("SDLC_CI_POLL")); err == nil {
		return d
	}
	return 10 * time.Second
}()

// headPoll is how often bringUp asks whether the PR's head has moved.
var headPoll = 2 * time.Second

// bringUp brings p up to main and waits for the CI on its new head (R14).
// GitHub moves the head after gh pr update-branch returns, so it waits for
// the head to change before it watches the checks: watched at once, the old
// head's green checks would pass for the new head's.
func bringUp(ctx context.Context, out io.Writer, p pr) error {
	n := strconv.Itoa(p.Number)
	if err := write(out, fmt.Sprintf("#%s is %d commits behind main: bringing it up to main and waiting for its CI\n", n, p.Behind)); err != nil {
		return err
	}
	if _, err := command(ctx, "gh", "pr", "update-branch", n); err != nil {
		return fmt.Errorf("not brought up to main: %w", err)
	}
	stop := time.Now().Add(checksWait)
	for {
		var now pr
		if err := ghJSON(ctx, &now, "pr", "view", n, "--json", "headRefOid"); err != nil {
			return fmt.Errorf("brought up to main, but its head is not read: %w", err)
		}
		if now.Head != p.Head {
			break
		}
		if time.Now().After(stop) {
			return fmt.Errorf("brought up to main, but its head on GitHub is still %s after %s: sdlc merge %s", p.Head, checksWait, n)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(headPoll):
		}
	}
	// as long as a check may run before waitsOn calls it hung
	watch := func() bool {
		wctx, cancel := context.WithTimeout(ctx, hangsAfter)
		defer cancel()
		return watchChecks(wctx, n)
	}
	if none := watch(); none && p.hasCI() {
		if err := restartCI(ctx, n); err != nil {
			return fmt.Errorf("brought up to main, but no CI started on its new head: %w", err)
		}
		if err := write(out, "#"+n+": "+ciRestarted+"\n"); err != nil {
			return err
		}
		watch()
	}
	return nil
}

// afterMergeLine ends sdlc merge's output once the PR is merged: an agent that
// left a monitor on its CI running is woken by each one that ends, and
// reports again each time (sdlc-mg6u).
const afterMergeLine = "the PR is merged: stop each monitor and background task you started for it, then report once"

// readPR reads PR n as merge judges it: its state, its rating, its
// review threads, when Copilot was asked, and how far its head is behind main.
// A head with no rating is rated, and the rating written on it (rated).
//
// It then writes the gate (gateStatus) on the open PR's head, so GitHub's merge
// button waits for what sdlc merge waits for.
func readPR(ctx context.Context, n string) (pr, []thread, error) {
	p, threads, err := readPRWith(ctx, n, rated)
	if err == nil && p.State != prClosed && p.State != prMerged {
		writeGate(ctx, p, threads)
	}
	return p, threads, err
}

// writeGate writes p's gate on its head. A rating that was not read, or a
// write that fails, leaves the gate as it was, never success; like the
// rating's own write, a failed one stops nothing else.
func writeGate(ctx context.Context, p pr, threads []thread) {
	if p.RatingUnread {
		return
	}
	state, text := gateOf(p, threads)
	text = string([]rune(text)[:min(len([]rune(text)), statusLen)])
	gh, cancel := context.WithTimeout(ctx, 2*sourceWait)
	defer cancel()
	// a status already in that state and words is not written again: each
	// write is one more on the head's list, which the rating is read from,
	// newest first. The rollup gives no words, so a gate in that state is
	// read for them.
	if slices.ContainsFunc(p.Checks, func(c check) bool { return c.Context == gateStatus && strings.EqualFold(c.State, state) }) {
		if was, err := command(gh, "gh", "api", "repos/{owner}/{repo}/commits/"+p.Head+"/statuses", "--jq", gateWordsJQ); err != nil || strings.TrimSpace(was) == text {
			return
		}
	}
	_, _ = command(gh, "gh", "api", "repos/{owner}/{repo}/statuses/"+p.Head, "-f", "state="+state, "-f", "context="+gateStatus, "-f", "description="+text)
}

// gateWordsJQ picks the newest gate status's words from a head's statuses.
const gateWordsJQ = `first(.[]|select(.context=="` + gateStatus + `")).description`

// sayGate prints, when p's gate fails, the words writeGate puts on it. With
// the rating unread writeGate leaves the gate alone, so it prints what GitHub
// holds.
func sayGate(ctx context.Context, out io.Writer, p pr, threads []thread) {
	if p.State == prMerged || p.State == prClosed {
		return
	}
	if p.RatingUnread {
		gh, cancel := within(ctx, shownWait)
		defer cancel()
		if r := gateReason(gh, p); r != "" {
			_ = write(out, "#"+strconv.Itoa(p.Number)+strings.TrimPrefix(r, ";")+"\n")
		}
		return
	}
	if state, text := gateOf(p, threads); state == gateWaits {
		_ = write(out, "#"+strconv.Itoa(p.Number)+" sdlc/gate fails: "+text+"\n")
	}
}

// noCIRun is merge's reason for a PR whose head shows no CI run though
// it should have one by now (stuckCI), in place of "CI is running": the
// reopen that starts one, or dk when sdlc reopened it once and none started
// (sdlc-s81z).
func noCIRun(p pr) string {
	n := strconv.Itoa(p.Number)
	if slices.Contains(restartedHeads(), p.Head) {
		return "no CI started on its head, though sdlc closed and reopened it: dk must see why: gh pr checks " + n
	}
	return "no CI run started on its head, though sdlc first read it over " + checksWait.String() + " ago: gh pr close " + n + " && gh pr reopen " + n + " starts one"
}

// gateStatus is the commit status that fails on a PR's head while its
// review or an answer to a finding is due, and success otherwise. Each repo's
// main requires it, so no merge path, dk's own included, lands a PR before
// its review (SPEC.md, R46). A new head has none until sdlc writes one.
const gateStatus = "sdlc/gate"

// gateWaits is the gate's state while a review or an answer is due. It is
// failure, not pending: nothing turns it but sdlc's next read of the PR, so a
// pending gate held gh pr checks --watch, and anything else that waits on
// every check, forever. A failure blocks the merge as a pending one did, and
// its text names what it waits for.
const gateWaits = "failure"

// gateOf is the gate's state and text for p, as waitsOn would find it:
// gateWaits while a review is due or a finding has no reply, success
// otherwise.
func gateOf(p pr, threads []thread) (state, text string) {
	now := time.Now()
	if b, _, due := awaits(p, benched(now), now); due {
		if b.name != claude.name {
			return gateWaits, "waits for a bot's review"
		}
		return gateWaits, "waits for the Claude review: sdlc review --pr " + strconv.Itoa(p.Number)
	}
	for _, t := range threads {
		if t.unanswered() && t.forDK() == "" {
			return gateWaits, "waits for an answer to the finding on " + t.Path
		}
	}
	if why := p.forDK(threads); why != "" {
		// the command leads the reason, so a long reason cut at statusLen
		// still names what clears the gate (sdlc-jwvd). It has no --on key:
		// without one, sdlc merge --dk posts his go on the first reason alone,
		// the one the gate shows, and each reason after it waits in turn.
		return gateWaits, "ask dk in one line, then sdlc merge " + strconv.Itoa(p.Number) + " --dk '<his words>': " + why
	}
	return "success", "no review or answer due"
}

// readPRWith is readPR, with rate giving the open PR its rating.
func readPRWith(ctx context.Context, n string, rate func(context.Context, pr) pr) (pr, []thread, error) {
	var p pr
	err := ghJSON(ctx, &p, "pr", "view", n, "--json", prFields)
	if err != nil || p.State != prOpen && p.State != "" {
		return p, nil, err // a merged or closed PR has no threads to answer and no head to compare
	}
	// the four reads after the view need only the view, so they run together
	var (
		wg         sync.WaitGroup
		threads    []thread
		raw        string
		terr, berr error
	)
	head := p.Head // p is rated below while this read runs
	wg.Go(func() { threads, terr = prThreads(ctx, n) })
	wg.Go(func() {
		raw, berr = command(ctx, "gh", "api", "repos/{owner}/{repo}/compare/main..."+head, "--jq", ".behind_by")
	})
	p = rateRequested(ctx, p, rate)
	wg.Wait()
	if terr != nil {
		return p, nil, terr
	}
	if berr == nil {
		p.Behind, berr = strconv.Atoi(raw)
	}
	if berr != nil {
		return p, nil, fmt.Errorf("#%s: how far it is behind main: %w", n, berr)
	}
	return p, threads, nil
}

// prThreads reads open PR n's review threads.
func prThreads(ctx context.Context, n string) ([]thread, error) {
	var reply struct {
		Data struct {
			Repository struct {
				PullRequest struct {
					Threads struct {
						Nodes []thread `json:"nodes"`
					} `json:"reviewThreads"`
				} `json:"pullRequest"`
			} `json:"repository"`
		} `json:"data"`
	}
	err := ghJSON(ctx, &reply, "api", "graphql", "-F", "owner={owner}", "-F", "repo={repo}", "-F", "n="+n, "-f", "query="+threadsQuery)
	return reply.Data.Repository.PullRequest.Threads.Nodes, err
}

// land merges p, or finds it merged, then settles it. Call it only once
// waitsOn has nothing, so a PR it merges has the review its rating called
// for; one found merged on GitHub without it says so on the PR
// (unreviewed).
func land(ctx context.Context, p pr) (string, error) {
	n := strconv.Itoa(p.Number)
	if p.State == prMerged {
		r, _ := rating(ctx, p)
		noted := sayUnreviewed(ctx, r)
		msg, err := settle(ctx, p, "#"+n+" was already merged\n")
		return msg, errors.Join(noted, err)
	}
	// With --repo, gh deletes only the remote branch and leaves the checkout
	// alone: a local branch switch or delete, refused by loto while a peer
	// shares the checkout, would fail the merge after GitHub had made it, and
	// settle would not run. sdlc wrap --tidy-only deletes the merged local branch.
	// The PR's URL keeps the host, so --repo is HOST/OWNER/REPO and an
	// enterprise checkout merges on its own host. --match-head-commit merges
	// only the head waitsOn judged; gh refuses one pushed since (R41).
	repo, _, _ := strings.Cut(strings.TrimPrefix(p.URL, "https://"), "/pull/")
	// GitHub takes a moment to count a gate just written toward main's
	// required checks, and refuses a merge asked for in that moment with
	// its --admin words: ask again, never with --admin. A call GitHub does
	// not answer is cut off at mergeCallLimit, and it, like a 5xx or a
	// dropped connection, is asked again once GitHub shows the PR not
	// merged: one gh pr merge sat ten minutes, and a sweep left a green PR
	// open on a timeout (sdlc-xckw).
	for try := 1; ; try++ {
		// the last ask waits as long as GitHub takes: a merge it makes
		// late is still settled here
		cctx, cancel := context.WithCancel(ctx)
		if try < mergeTries {
			cctx, cancel = context.WithTimeout(ctx, mergeCallLimit)
		}
		_, err := command(cctx, "gh", "pr", "merge", n, "--squash", "--delete-branch", "--repo", repo, "--match-head-commit", p.Head)
		cut := cctx.Err() != nil && ctx.Err() == nil
		cancel()
		if err == nil {
			break
		}
		if cut {
			err = fmt.Errorf("gh pr merge %s: no reply from GitHub in %s", n, mergeCallLimit)
		}
		if landed(ctx, n, p.Head) {
			break
		}
		if try == mergeTries || ctx.Err() != nil || !cut && !mayAskAgain(err) {
			return "", err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(mergeWait):
		}
	}
	return settle(ctx, p, fmt.Sprintf("merged #%s %s\n", n, p.Title))
}

// landed reports whether GitHub shows PR n merged at head, the head land
// asked it to merge. gh can fail after GitHub made the merge, as when the
// connection resets before its reply, so a failed merge is read again
// before it is reported failed (sdlc-uh5m). A PR merged at another head was
// merged by someone else, after a push waitsOn did not judge: that is not
// this merge.
func landed(ctx context.Context, n, head string) bool {
	var p pr
	return ghJSON(ctx, &p, "pr", "view", n, "--json", "state,headRefOid") == nil && p.State == prMerged && p.Head == head
}

// mergeTries is how many times land asks GitHub for a merge it refuses
// with its --admin words or does not answer; mergeWait is how long it waits
// between them.
const mergeTries = 3

var mergeWait = 5 * time.Second

// mergeCallLimit is the longest land waits on one gh pr merge; a merge
// GitHub makes returns in seconds. SDLC_MERGE_CALL_LIMIT, a test's, shortens it.
var mergeCallLimit = func() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("SDLC_MERGE_CALL_LIMIT")); err == nil {
		return d
	}
	return 2 * time.Minute
}()

// mayAskAgain says whether gh's failed merge is one GitHub may make if
// asked again: its --admin words for a gate not yet counted, or a fault on
// the way there, as a 5xx, a timeout or a dropped connection. A refusal on
// the PR's own state, as a moved head, is not.
func mayAskAgain(err error) bool {
	why := strings.ToLower(err.Error())
	for _, s := range []string{"--admin", "timeout", "timed out", "connection reset", "eof", "http 502", "http 503", "http 504", "http 500", "bad gateway", "service unavailable", "gateway timeout"} {
		if strings.Contains(why, s) {
			return true
		}
	}
	return false
}

// settle closes the beads a merged p closes, if it merged into main, and
// fast-forwards main; a failed step does not stop the rest. A bead bd keeps
// open over its open blocker or child is a line of msg, as an unmet clause
// is, and no failure: closeMerged closes it once that work closes.
func settle(ctx context.Context, p pr, msg string) (string, error) {
	n := strconv.Itoa(p.Number)
	var failed []error
	var msgSb184 strings.Builder
	for _, id := range closes(p.Body) {
		if p.Base != branchMain {
			msgSb184.WriteString(leftOpen(id, p) + "\n")
			continue
		}
		qs, err := closeBead(ctx, p, id)
		for _, q := range qs {
			msgSb184.WriteString("closed " + q + "\n")
		}
		if u, ok := errors.AsType[unmet](err); ok { // the merge did its part
			msgSb184.WriteString(u.Error() + "\n")
			continue
		}
		if err != nil {
			if line, held := staysOpen(ctx, p, id, err); held {
				msgSb184.WriteString(line + "\n")
			} else {
				failed = append(failed, err)
			}
			continue
		}
		msgSb184.WriteString("closed " + id + "\n")
	}
	msg += msgSb184.String()
	// where main is checked out, in this worktree or another, pull moves the
	// tree with it; git refuses to fetch into it there. Checked out nowhere,
	// fetch moves only the ref.
	dir, err := checkedOut(ctx, branchMain)
	forward := []string{"fetch", "origin", "main:main"}
	if dir != "" {
		forward = []string{"-C", dir, "pull", "--ff-only", "origin", branchMain}
	}
	if err == nil {
		_, err = command(ctx, "git", forward...)
	}
	if err != nil {
		failed = append(failed, fmt.Errorf("#%s merged, but main is not fast-forwarded: %w", n, err))
	} else {
		msg += "main is fast-forwarded\n"
	}
	var msgSb211 strings.Builder
	for _, line := range freshen(ctx) {
		msgSb211.WriteString(line + "\n")
	}
	msg += msgSb211.String()
	return msg, errors.Join(failed...)
}

// afterMerge is what a sweep's line on the merged p adds to "merged": each
// bead msg, land's, says stays open, then err, a step after the merge that
// failed. It is "" when there is neither.
func afterMerge(p pr, msg string, err error) string {
	var said strings.Builder
	for line := range strings.Lines(msg) {
		if strings.HasPrefix(line, p.ref()+" merged, but ") {
			said.WriteString("; " + strings.TrimSpace(line))
		}
	}
	if err != nil {
		said.WriteString("; " + oneLine(err.Error()))
	}
	return said.String()
}

var closesLine = regexp.MustCompile(`(?m)^Closes: (\S+)\s*$`)

// closeReason is what bd records when a merged PR closes a bead: the PR in
// this repo, or named with its repo when it closes a bead in another
// (beadHome).
func closeReason(p pr, here bool) string {
	if !here {
		return "Merged as " + p.name() + ": " + p.Title
	}
	return "Merged as PR " + strconv.Itoa(p.Number) + ": " + p.Title
}

// heldBy finds the holder in bd's refusal to close a bead another actor holds.
// The refusal ends the error, which starts with the PR's title in --reason.
var heldBy = regexp.MustCompile(`assignee is "([^"]+)", actor is "[^"]*"; reclaim or use --force to override\s*$`)

// closeBead closes bead id, which the merged p closes. The merge ends a claim
// on it by a sweep or another session, so a close that claim refuses runs again
// in the holder's name. It does not use --force, which would also close a
// parent with open children, and a refused close leaves the claim as it was.
// A bead this repo's bd does not hold is closed in dk's repo whose prefix it
// has (beadHome), as a cc-plugins PR closes a mnemd bead (sdlc-qzd0). When dk
// said go on p (dkWent), the open needs-dk questions under id are closed
// first, as his go answered them (sdlc-7flv); qs is those closed. A bead
// with a clause p leaves unticked, or labelled hold, stays open, and err is
// or wraps an unmet.
func closeBead(ctx context.Context, p pr, id string) (qs []string, err error) {
	var holder string
	qs, holder, err = closeIn(ctx, "", p, id)
	if _, ok := errors.AsType[unmet](err); ok {
		return qs, err
	}
	if err != nil && !notHere.MatchString(err.Error()) {
		return qs, fmt.Errorf("#%d merged, but %s is not closed: %w%s", p.Number, id, err, heldStep(holder, "", id))
	}
	if err != nil {
		dir := beadHome(ctx, id)
		if dir == "" {
			return qs, fmt.Errorf("#%d merged, but %s is not closed: %w: %w", p.Number, id, noHome(id), err)
		}
		if qs, holder, err = closeIn(ctx, dir, p, id); err != nil {
			return qs, fmt.Errorf("#%d merged, but %s is not closed in %s: %w%s", p.Number, id, dir, err, heldStep(holder, dir, id))
		}
	}
	return qs, nil
}

// dkWent reports whether dk said go on p: a dkSaid comment from its author
// or the repo's owner, as sdlc merge --dk posts.
func (p pr) dkWent() bool {
	owner := p.owner()
	return slices.ContainsFunc(p.Comments, func(c say) bool {
		return (c.Author.Login == p.Author.Login || c.Author.Login == owner) && strings.HasPrefix(c.Body, dkSaid)
	})
}

// heldStep names the close that clears a refused close of id while another
// actor, most often a finished sweep, still holds it: bd refuses a close in
// any other name, so a plain bd close after the refusal's own fix fails again
// (sdlc-jwvd). For a close no claim stood in, it is that plain close.
func heldStep(holder, dir, id string) string {
	args := []string{"bd"}
	if dir != "" {
		args = append(args, "-C", dir)
	}
	if holder == "" {
		return "; close it once bd's refusal is fixed: " + shellWords(append(args, "close", id))
	}
	args = append(args, "--actor", holder, "close", id)
	return "; it is still assigned to " + holder + ", so close it in that name once bd's refusal is fixed: " + shellWords(args)
}

// notHere is bd's refusal to close or show a bead this checkout does not
// hold: its bd has no such bead, or the checkout has no bd at all.
var notHere = regexp.MustCompile(`no issue found matching|no beads database found|Issue \S+ not found`)

// closeIn closes id with bd in dir, "" for this checkout, retrying in the
// holder's name when a claim refuses it. holder is that name, "" when no
// claim refused it. A bead with a clause p leaves unticked it holds open
// instead, unless dk has said go on it (decidedBody), and err is an unmet: the clause goes in a comment and in the
// bead's metadata (waitsKey), once, and p's claim ends, so a plain bd close
// works when the clause comes true. A newer PR that leaves the same clause
// ends its claim too, with no second comment. Once p's wait is recorded, p
// never closes the bead, however its acceptance is reworded since: the wait
// takes the new words (sdlc-r0by). A bead labelled hold waits in the same way
// (heldWait), but p closes it once the label is off. dk's questions under it
// are closed that once too: a later one his go on p did not answer.
func closeIn(ctx context.Context, dir string, p pr, id string) (qs []string, holder string, err error) {
	bd := func(args ...string) (string, error) {
		if dir != "" {
			args = append([]string{"-C", dir}, args...)
		}
		return command(ctx, "bd", args...)
	}
	reason := closeReason(p, dir == "" && !p.Elsewhere)
	out, err := bd("show", id, "--json")
	if err != nil {
		return nil, "", err
	}
	var bs []bead
	if err := decode(out, &bs); err != nil {
		return nil, "", fmt.Errorf("bd show %s: %w", id, err)
	}
	if len(bs) == 0 {
		return nil, "", fmt.Errorf("bd show %s showed no bead", id)
	}
	b := bs[0]
	if b.Status == statusClosed { // as a person closed it before this merge was run again
		return nil, "", nil
	}
	waits, claimant := strings.Join(unticked(p.decidedBody(), b, othersClauses(ctx, p, id)), "; "), b.Assignee
	held, was := slices.Contains(b.Labels, hold), waitsFor(b)
	read := was != "" && b.Metadata[waitsPR] == p.name() // p's wait is on the bead
	if read && (waits != "" || held || was != heldWait) {
		waits = cmp.Or(waits, was)
		if waits != was {
			if _, err := bd("update", id, "--set-metadata", waitsKey+"="+waits); err != nil {
				return nil, "", err
			}
		}
		return nil, "", unmet{p.ref() + " merged, but " + staysUntil(dir, id, waits)}
	}
	how := "with this unticked"
	if waits == "" && held {
		waits, how = heldWait, "before this was true"
	}
	noted := waits != "" && waits == was // whether the bead's comments hold the clause already
	if p.dkWent() && !read {
		out, err := bd("list", "--parent", id, "--label", "needs-dk", "--json")
		if err != nil {
			return nil, "", err
		}
		var under []bead
		if err := decode(out, &under); err != nil {
			return nil, "", fmt.Errorf("bd list --parent %s: %w", id, err)
		}
		for i := range under {
			q := &under[i]
			if q.Status == statusClosed {
				continue
			}
			if _, err := bd("close", q.ID, "--reason", "closed with "+id+": "+p.ref()+" merged on dk's go"); err != nil {
				return qs, "", err
			}
			qs = append(qs, q.ID)
		}
	}
	if waits != "" {
		note := p.name() + " merged " + how + ", so the bead stays open: " + waits + "\n\nClose the bead once that is true. No sweep builds it meanwhile; to have one build it again, close it and reopen it."
		if !noted { // or a pass whose update below failed left it
			out, err := bd("comments", id, "--json")
			if err != nil {
				return qs, "", err
			}
			var cs []comment
			if err := decode(out, &cs); err != nil {
				return qs, "", fmt.Errorf("bd comments %s: %w", id, err)
			}
			noted = slices.ContainsFunc(cs, func(c comment) bool { return strings.TrimSpace(c.Text) == note })
		}
		if !noted {
			if _, err := bd("comments", "add", id, note); err != nil {
				return qs, "", err
			}
		}
		end := []string{"update", id, "--set-metadata", waitsKey + "=" + waits, "--set-metadata", waitsPR + "=" + p.name(), "--set-metadata", waitsSince + "=" + time.Now().UTC().Format(time.RFC3339)}
		if claimant != "" { // bd takes a claim's end only in the claimant's name, and a new claim only on an open bead
			end = append([]string{"--actor", claimant}, append(end, "--status", "open", "--assignee", "")...)
		}
		if _, err := bd(end...); err != nil {
			return qs, "", err
		}
		return qs, "", unmet{p.ref() + " merged, but " + staysUntil(dir, id, waits)}
	}
	_, err = bd("close", id, "--reason", reason)
	if err != nil {
		if m := heldBy.FindStringSubmatch(err.Error()); m != nil {
			holder = m[1]
			_, err = bd("--actor", holder, "close", id, "--reason", reason)
		}
	}
	return qs, holder, err
}

// beadHome is the checkout whose bd prefix id has, the longest when several
// do, or "" when none does: one beside this repo, else any of dk's, this one
// too, as he keeps those of one owner side by side, ~/Projects/<owner>/<repo>,
// and a PR here can close a bead of another owner's repo (sdlc-c6hh). A bead
// id is its repo's prefix, "-" and a hash.
func beadHome(ctx context.Context, id string) string {
	common, err := commonDir(ctx)
	if err != nil {
		return ""
	}
	own := filepath.Dir(common)
	entries, _ := os.ReadDir(filepath.Dir(own))
	beside := []string{} // never nil, so nilaway accepts prefixes, which indexes it
	for _, e := range entries {
		if dir := filepath.Join(filepath.Dir(own), e.Name()); dir != own && exists(filepath.Join(dir, ".beads")) {
			beside = append(beside, dir)
		}
	}
	if dir := homeOf(prefixes(ctx, beside), id); dir != "" {
		return dir
	}
	return homeOf(beadHomes(ctx), id)
}

// noHome says which repo beadHome looked for and did not find: the one with
// id's prefix, and where it looked.
func noHome(id string) error {
	prefix := id[:max(strings.LastIndex(id, "-"), 0)]
	return fmt.Errorf("no repo with the bead prefix %s beside this one or in %s", cmp.Or(prefix, id), projectsDir())
}

// prefixes is each of dirs, repos with beads, by its bead prefix, all asked
// at once; one whose prefix cannot be read is under "".
func prefixes(ctx context.Context, dirs []string) map[string]string {
	found := make([]string, len(dirs))
	var wg sync.WaitGroup
	for i, dir := range dirs {
		wg.Go(func() { found[i] = issuePrefix(ctx, dir) })
	}
	wg.Wait()
	homes := map[string]string{}
	for i, prefix := range found {
		homes[prefix] = dirs[i]
	}
	return homes
}

// homeOf is the repo of homes (prefixes) whose prefix id has, the longest
// when several do, or "" when none does.
func homeOf(homes map[string]string, id string) string {
	best := ""
	for prefix := range homes {
		if strings.HasPrefix(id, prefix+"-") && len(prefix) > len(best) {
			best = prefix
		}
	}
	if best == "" {
		return ""
	}
	return homes[best]
}

// leftOpen says bead id stays open because p merged into a branch other than main.
func leftOpen(id string, p pr) string {
	return fmt.Sprintf("left %s open: %s merged into %s, not main", id, p.ref(), p.Base)
}

// closes is the beads a PR's body says it closes, one "Closes: <id>" line
// each, as ship writes them (withCloses). "Closes: none" names no bead.
func closes(body string) []string {
	var ids []string
	for _, m := range closesLine.FindAllStringSubmatch(body, -1) {
		if m[1] != "none" {
			ids = append(ids, m[1])
		}
	}
	return ids
}

// sdlc merge is one of the commands; its place orders --help.
var _ = addCommand(30, "merge", "Merge a PR that is green and answered.", func() cmd { return &Merge{} })

func (m Merge) do(ctx context.Context, e env) int {
	return fail(e, m.run(ctx, e.out))
}
