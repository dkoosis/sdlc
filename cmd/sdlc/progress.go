package main

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// progress is what a running sweep is doing and has done, for the /glance
// pane (sdlc-v0s.1). It is rewritten at each line the sweep prints and
// stays after the sweep, with Ended set. Each repo has its own file
// (sweepStatus), so one repo's sweep never hides another's.
type progress struct {
	PID     int     `json:"pid"`               // a dead pid with no Ended is a sweep that died
	Repo    string  `json:"repo"`              // the main root of the checkout
	Common  string  `json:"common"`            // the repo's common dir, which names its status file
	Session string  `json:"session,omitempty"` // the session that started it
	Ends    string  `json:"ends,omitempty"`    // RFC 3339: when it starts no more beads; unset until build starts (sdlc-v0s.2)
	Doing   *item   `json:"doing"`
	Done    []item  `json:"done"`
	Spent   float64 `json:"spent"` // the finished builders' cost; one that cannot say adds 0
	Ended   *string `json:"ended"` // the closing line, as the sweep prints it
	// what the sweep must not do again, which a hand-on carries over: each
	// PR's rounds of fixes, and the beads it has tried
	Rounds map[int]int     `json:"rounds,omitempty"`
	Tried  map[string]bool `json:"tried,omitempty"`
	ledger string          // --total-spent: the file each spend is added to as well
}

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
	p := &progress{PID: os.Getpid(), Repo: filepath.Dir(common), Common: common, Session: session(nil), Done: []item{}, Rounds: map[int]int{}, Tried: map[string]bool{}}
	var was progress
	if readJSON(sweepStatus(common), &was) == nil && was.PID == p.PID && was.Ended == nil {
		p.Done, p.Spent = append(p.Done, was.Done...), was.Spent
		maps.Copy(p.Rounds, was.Rounds)
		maps.Copy(p.Tried, was.Tried)
	}
	p.save()
	return p
}

func (p *progress) ends(t time.Time) { p.Ends = t.Format(time.RFC3339); p.save() }

func (p *progress) doing(kind, id, title string) {
	p.Doing = &item{Kind: kind, ID: id, Title: title, Since: time.Now().Format(time.RFC3339)}
	p.save()
}

func (p *progress) done(d item) { p.Doing, p.Done = nil, append(p.Done, d); p.save() }

func (p *progress) spend(cost float64) {
	p.Spent += cost
	p.save()
	if p.ledger != "" && cost > 0 {
		_ = os.WriteFile(p.ledger, []byte(strconv.FormatFloat(readSpent(p.ledger)+cost, 'f', -1, 64)), 0o644)
	}
}

// readSpent is the dollars the file at path holds, 0 when it holds none.
func readSpent(path string) float64 {
	data, _ := os.ReadFile(path)
	f, _ := strconv.ParseFloat(strings.TrimSpace(string(data)), 64)
	return f
}

func (p *progress) end(why string) { p.Doing, p.Ended = nil, &why; p.save() }

// save writes the file whole, to a temporary file renamed over it, so a
// reader never sees half of it. A file it cannot write does not stop the
// sweep: only the pane reads it.
func (p *progress) save() {
	path := sweepStatus(p.Common)
	data, merr := json.Marshal(p)
	if merr != nil {
		return // the pane keeps the last status it could read
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if os.WriteFile(path+".tmp", data, 0o600) == nil {
		_ = os.Rename(path+".tmp", path)
	}
}
