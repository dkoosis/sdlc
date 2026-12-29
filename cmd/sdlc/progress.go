package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// progress is what a running sweep is doing and has done, for the /glance
// pane (sdlc-v0s.1). It is rewritten at each line the sweep prints and
// stays after the sweep, with Ended set. Each repo has its own file
// (sweepStatus), so one repo's sweep never hides another's.
type progress struct {
	PID     int    `json:"pid"`               // a dead pid with no Ended is a sweep that died
	Repo    string `json:"repo"`              // the main root of the checkout
	Common  string `json:"common"`            // the repo's common dir, which names its status file
	Session string `json:"session,omitempty"` // the session that started it
	Ends    string `json:"ends,omitempty"`    // RFC 3339: when it starts no more beads; unset until build starts (sdlc-v0s.2)
	Doing   *item  `json:"doing"`
	// Builders are the beads the sweep's builders are on, each since it
	// started; a PR's step is Doing
	Builders []item  `json:"builders,omitempty"`
	Done     []item  `json:"done"`
	Spent    float64 `json:"spent"` // the finished builders' cost; one that cannot say adds 0
	Ended    *string `json:"ended"` // the closing line, as the sweep prints it
	// what the sweep must not do again, which a hand-on carries over: each
	// PR's rounds of fixes, and the beads it has tried
	Rounds map[int]int     `json:"rounds,omitempty"`
	Tried  map[string]bool `json:"tried,omitempty"`
	Budget string          `json:"budget,omitempty"` // why the Actions budget lets no bead start, as last read; "" when one may
	// Limit is the sweep's whole -t, which a hand-on keeps though it hands on
	// only the time left
	Limit  time.Duration `json:"limit,omitempty"`
	since  time.Time     // when the time that runs out at until began: the start, or the last merge
	until  time.Time     // when the sweep stops starting beads; zero, not timed
	most   time.Time     // --within's end, which until never passes; zero, none
	ledger string        // --total-spent: the file each spend is added to as well
	usage  string        // the usage limit a builder hit, as hitUsageLimit says it; "" for none
	handed bool          // an older sdlc handed this sweep on, so it has said how it starts
	// away is why each PR in another repo is not merged, by its ref (landElsewhere)
	away map[string]string
	mu   *sync.Mutex // its builders spend side by side; nil in a copy read back
}

// kindBead is an item's kind for a bead.
const kindBead = "bead"

// outcomeLeft is the outcome of an item the sweep left, for dk or for later.
const outcomeLeft = "left"

// outcomeMerged is the outcome of a PR the sweep merged.
const outcomeMerged = "merged"

// item is a PR or bead the sweep is on, with when it started, or is done
// with, with its outcome: merged, shipped, checked, waiting, left or failed.
type item struct {
	Kind    string `json:"kind"` // bead or pr
	ID      string `json:"id"`
	Title   string `json:"title"`
	Since   string `json:"since,omitempty"`
	Outcome string `json:"outcome,omitempty"`
	Why     string `json:"why,omitempty"`
	PR      int    `json:"pr,omitempty"`
}

// sweepStatus is the status file of the sweep in the repo whose common git
// dir is common (`git rev-parse --path-format=absolute --git-common-dir`):
// sweep/<common with each "/" a "%">.json beside the logs. glance (plugins/glance/hooks/pane.tsx) build the same name.
func sweepStatus(common string) string {
	return filepath.Join(filepath.Dir(sweepLog("")), strings.ReplaceAll(common, "/", "%")+".json")
}

// newProgress starts the sweep's status file. A sweep handed on (handOn)
// is the same process, its file not ended, and keeps what it has done,
// spent, fixed and tried.
func newProgress(ctx context.Context) *progress {
	common, _ := commonDir(ctx)
	p := &progress{PID: os.Getpid(), Repo: filepath.Dir(common), Common: common, Session: session(nil), Done: []item{}, Rounds: map[int]int{}, Tried: map[string]bool{}, away: map[string]string{}, mu: &sync.Mutex{}}
	var was progress
	if readJSON(sweepStatus(common), &was) == nil && was.PID == p.PID && was.Ended == nil {
		p.Done, p.Spent = append(p.Done, was.Done...), was.Spent
		p.Budget, p.Limit, p.handed = was.Budget, was.Limit, true
		maps.Copy(p.Rounds, was.Rounds)
		maps.Copy(p.Tried, was.Tried)
	}
	p.save()
	return p
}

// timed starts the sweep's clock: it stops starting beads at end, or limit
// after its last merge, and in no case past most, unless that is zero.
func (p *progress) timed(end time.Time, limit time.Duration, most time.Time) {
	defer p.hold()()
	if p.Limit == 0 { // else handed on, with only the time left as its limit
		p.Limit = limit
	}
	p.since, p.until, p.most = time.Now(), end, most
	if !most.IsZero() && most.Before(end) {
		p.until = most
	}
	p.save() // a hand-on may come before anything else is saved
}

// merged starts the clock again, whole, as a PR merged: the limit is there to
// stop a sweep that is stuck, not one that lands work (sdlc-l9ng). A merge
// after the time is up comes too late.
func (p *progress) merged() {
	defer p.hold()()
	p.extend()
}

// extend is merged with p's lock held.
func (p *progress) extend() {
	now := time.Now()
	if !now.Before(p.until) {
		return
	}
	p.since, p.until = now, now.Add(p.Limit)
	if !p.most.IsZero() && p.most.Before(p.until) {
		p.until = p.most
	}
	if p.Ends != "" { // build has begun
		p.Ends = p.until.Format(time.RFC3339)
	}
}

// endsAt is when the sweep stops starting beads, or end when it is not timed.
func (p *progress) endsAt(end time.Time) time.Time {
	defer p.hold()()
	if p.until.IsZero() {
		return end
	}
	return p.until
}

// passed says which limit stopped the sweep once its time is up.
func (p *progress) passed() string {
	defer p.hold()()
	if !p.most.IsZero() && !p.until.Before(p.most) {
		return ", its --within limit reached"
	}
	return ", nothing merged in " + limitText(p.until.Sub(p.since).Round(time.Second))
}

func (p *progress) ends(t time.Time) {
	defer p.hold()()
	p.Ends = t.Format(time.RFC3339)
	p.save()
}

func (p *progress) doing(kind, id, title string) {
	defer p.hold()()
	p.Doing = &item{Kind: kind, ID: id, Title: title, Since: time.Now().Format(time.RFC3339)}
	p.save()
}

func (p *progress) done(d item) {
	defer p.hold()()
	p.Doing, p.Done = p.lastBuilder(), append(p.Done, d)
	if d.Outcome == outcomeMerged {
		p.extend()
	}
	p.save()
}

// leftDK is each PR this sweep left for dk, by its last line: those hold
// no epic, so the epic's other beads build while he answers (busyEpics).
func (p *progress) leftDK() map[int]bool {
	defer p.hold()()
	left := map[int]bool{}
	for _, d := range p.Done {
		if d.Kind == "pr" && d.PR != 0 {
			left[d.PR] = d.Outcome == outcomeLeft && strings.Contains(d.Why, "left for dk")
		}
	}
	return left
}

// shippedOpen is the last step of each PR the sweep's builders shipped, an
// epic check's Spec PR among them, that no step merged, in the order they
// shipped, and each bead one shipped from another repo, stopped after it or
// not, or may have shipped, its PR not read. It reads Done, which
// a hand-on keeps.
func (p *progress) shippedOpen() (open, elsewhere []item) {
	defer p.hold()()
	last := map[int]item{}
	var shipped []int
	unseen := map[int]string{} // why each is open, if no step says
	for _, d := range p.Done {
		switch {
		case d.Kind == "pr":
			n, _ := strconv.Atoi(d.ID) // one not read has no PR
			d.PR = n
			last[n] = d
		case d.Outcome == outcomeLeft: // skipped, for a PR it did not ship
		case d.PR != 0 && !slices.Contains(shipped, d.PR):
			shipped = append(shipped, d.PR)
			unseen[d.PR] = "open, and not seen to since it shipped"
			if d.Outcome != "shipped" && d.Outcome != "checked" {
				unseen[d.PR] = "open when the builder of " + d.ID + " ended: " + strings.TrimSuffix(d.Why, "; #"+strconv.Itoa(d.PR)+" is open on GitHub")
			}
		case d.PR == 0 && slices.ContainsFunc([]string{shippedAs, notKnown, shipUnread, prUnread}, func(said string) bool { return strings.Contains(d.Why, said) }):
			elsewhere = append(elsewhere, d)
		}
	}
	for _, n := range shipped {
		d, ok := last[n]
		if !ok {
			d = item{PR: n, Why: unseen[n]}
		}
		if d.Outcome != outcomeMerged {
			open = append(open, d)
		}
	}
	return open, elsewhere
}

// shippedAs starts what a builder's line says of the PR it shipped.
const shippedAs = "shipped as "

// building records a builder started on bead id.
func (p *progress) building(id, title string) {
	defer p.hold()()
	p.Builders = append(p.Builders, item{Kind: kindBead, ID: id, Title: title, Since: time.Now().Format(time.RFC3339)})
	p.Doing = p.lastBuilder()
	p.save()
}

// built records d's builder ended, with what came of it.
func (p *progress) built(d item) {
	defer p.hold()()
	p.Builders = slices.DeleteFunc(p.Builders, func(b item) bool { return b.ID == d.ID })
	p.Doing, p.Done = p.lastBuilder(), append(p.Done, d)
	p.save()
}

// stopped records bead id's builder ended, before the sweep's loop takes
// in what came of it (built): that loop may be on another builder's PR for
// as long as its fix runs, and the builder is no longer building
// (sdlc-ixe3). It runs in the builder's goroutine, so the loop writes Tried
// and Rounds, which save reads, under the lock (set).
func (p *progress) stopped(id string) {
	defer p.hold()()
	p.Builders = slices.DeleteFunc(p.Builders, func(b item) bool { return b.ID == id })
	if p.Doing == nil || p.Doing.Kind == kindBead {
		p.Doing = p.lastBuilder()
	}
	p.save()
}

// set runs f, which writes Tried or Rounds, under p's lock, so a builder's
// goroutine that saves p never reads them as they change.
func (p *progress) set(f func()) {
	defer p.hold()()
	f()
}

// lastBuilder is the newest running builder, which Doing shows when no
// PR's step is on (the /glance pane reads Doing alone); nil when none runs.
func (p *progress) lastBuilder() *item {
	if len(p.Builders) == 0 {
		return nil
	}
	d := p.Builders[len(p.Builders)-1]
	return &d
}

// spending is what the finished builders spent, and how many run.
func (p *progress) spending() (float64, int) {
	defer p.hold()()
	return p.Spent, len(p.Builders)
}

// spend adds a builder's cost. It runs in the builder's goroutine and does
// not save: stopped, once the builder ends, does.
func (p *progress) spend(cost float64) {
	defer p.hold()()
	p.Spent += cost
	if p.ledger != "" && cost > 0 {
		_ = addSpent(p.ledger, cost) // what it cannot write stays in p.Spent
	}
}

// addSpent adds cost to the dollars the file at path holds. Sweeps in other
// processes add to it too, so it holds a file lock from the read to the
// write, and renames a temporary file of its own over path, so readSpent,
// which takes no lock, never reads it half written (sdlc-ism0.4).
func addSpent(path string, cost float64) error {
	held, err := lock("spent-"+filepath.Base(path), syscall.LOCK_EX)
	if err != nil {
		return err
	}
	defer func() { _ = held.Close() }()
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }() // gone already once renamed
	_, werr := tmp.WriteString(strconv.FormatFloat(readSpent(path)+cost, 'f', -1, 64))
	if err := errors.Join(werr, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// limited is the usage limit one of the sweep's builders hit, "" for none:
// it stops every builder after it, so the sweep starts no more (sdlc-e5pl).
func (p *progress) limited() string {
	defer p.hold()()
	return p.usage
}

// hold locks p until the func it returns is called; a progress made
// without newProgress, as a test's, has no lock.
func (p *progress) hold() func() {
	if p.mu == nil {
		return func() {}
	}
	p.mu.Lock()
	return p.mu.Unlock
}

// readSpent is the dollars the file at path holds, 0 when it holds none.
func readSpent(path string) float64 {
	data, _ := os.ReadFile(path)
	f, _ := strconv.ParseFloat(strings.TrimSpace(string(data)), 64)
	return f
}

func (p *progress) end(why string) {
	defer p.hold()()
	p.Doing, p.Builders, p.Ended = nil, nil, &why
	p.save()
}

// save writes the file whole, to a temporary file renamed over it, so a
// reader never sees half of it. A file it cannot write does not stop the
// sweep: only the pane reads it.
func (p *progress) save() {
	path := sweepStatus(p.Common)
	data, merr := json.Marshal(p)
	if merr != nil {
		return // the pane keeps the last status it could read
	}
	_ = writeWhole(path, data)
}
