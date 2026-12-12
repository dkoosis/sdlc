package main

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// runRecord is one line of the runs file: a builder run's bead (pr-N for a fix
// round), how it ended (done, failed, limit, silent), what it cost and when.
type runRecord struct {
	Bead    string    `json:"bead"`
	Outcome string    `json:"outcome"`
	Cost    float64   `json:"cost"`
	Time    time.Time `json:"time"`
}

// record appends r to the runs file. Unlike the run's log, which the
// next run of its bead overwrites, the file keeps every run. A write that
// fails loses the record, not the run.
func record(r runRecord) {
	line, err := json.Marshal(r)
	if err != nil {
		return // a NaN cost cannot be written; the record is lost, not the run
	}
	f, err := os.OpenFile(runsFile(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	_, _ = f.Write(append(line, '\n')) // one write, so two sweeps' lines do not mix
	_ = f.Close()
}

// stoppedCost is the line --outcomes prints of the cost of runs the time
// limit or silence stopped, as a share of all builder cost, from the runs file; "" when
// no run is recorded.
func stoppedCost() string {
	var n, stopped int
	var all, lost float64
	for _, r := range runs() {
		if strings.HasPrefix(r.Bead, "triage-") {
			continue // a triage run builds nothing (triageRuns)
		}
		n++
		all += r.Cost
		if r.Outcome == "limit" || r.Outcome == "silent" { // R18: a silence stop counts like a limit stop
			stopped++
			lost += r.Cost
		}
	}
	if n == 0 {
		return ""
	}
	share := "no cost recorded"
	if all > 0 {
		share = fmt.Sprintf("%.0f%% of $%.2f builder cost", 100*lost/all, all)
	}
	return fmt.Sprintf("builder runs stopped at the limit: %d of %d, $%.2f, %s\n", stopped, n, lost, share)
}

// runs is every run the runs file records; a line that does not parse is
// left out.
func runs() []runRecord {
	data, _ := os.ReadFile(runsFile())
	var rs []runRecord
	for line := range strings.Lines(string(data)) {
		var r runRecord
		if json.Unmarshal([]byte(line), &r) == nil {
			rs = append(rs, r)
		}
	}
	return rs
}

// triageRuns is the line --outcomes prints of the sweep's triage runs: how
// many, settled against escalated to dk, and their cost; "" for none.
func triageRuns() string {
	var n, settled int
	var cost float64
	for _, r := range runs() {
		if strings.HasPrefix(r.Bead, "triage-") {
			n++
			cost += r.Cost
			if r.Outcome == "settled" {
				settled++
			}
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("triage runs: %d, %d settled, %d escalated to dk, $%.2f\n", n, settled, n-settled, cost)
}

// runsOf is how many runs went to the beads in, epic's check and their
// triage, and what they cost.
func runsOf(in map[string]bool, epic string) (n int, cost float64) {
	for _, r := range runs() {
		if id := strings.TrimPrefix(r.Bead, "triage-"); in[id] || r.Bead == epic+"-check" {
			n++
			cost += r.Cost
		}
	}
	return n, cost
}

// usageCost prices the assistant replies in a builder's log from their token
// usage, as --outcomes prices a session; a reply the stream repeats counts once.
func usageCost(log string) float64 {
	t, _ := readTranscript(log)
	var sum float64
	for _, r := range t.replies {
		if r.used != nil {
			sum += r.used.price(r.model)
		}
	}
	return sum
}

// reviewCost is what the reviews ship ran for a builder cost, read from
// the builder's log: each line of a tool's result that is a whole closing
// line (reading.String) or a cold read's (readTitle). What the
// builder says, and a file it reads that quotes one, are not counted.
func reviewCost(log string) float64 {
	data, _ := os.ReadFile(log)
	var sum float64
	for line := range strings.Lines(string(data)) {
		var e event
		if json.Unmarshal([]byte(line), &e) != nil || e.Type != "user" { // a tool's result comes back as the user's
			continue
		}
		for i := range e.Message.Content {
			c := &e.Message.Content[i]
			sum += reviewSpent(toolText(c.Content))
		}
	}
	return sum
}

// reviewSpent is the dollars the review lines in text say they cost.
func reviewSpent(text string) float64 {
	var sum float64
	for _, m := range reviewLine.FindAllStringSubmatch(text, -1) {
		c, _ := strconv.ParseFloat(m[1]+m[2]+m[3], 64) // two of the three are empty
		sum += c
	}
	return sum
}

var reviewLine = regexp.MustCompile(`(?m)^(?:review: \$([0-9]+\.[0-9]{2}) \S+, \S+: [0-9]+ findings(?:, posted on #[0-9]+)?|review: \$([0-9]+\.[0-9]{2}), posted nothing|cold read: \$([0-9]+\.[0-9]{2}), \S+: .*)$`)
