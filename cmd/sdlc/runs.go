package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// runRecord is one line of the runs file: a builder run's bead (pr-N for a fix
// round), how it ended (done, failed, limit, silent, cap, usage), what it cost and when.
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
// limit, silence or the cost cap stopped, as a share of all builder cost, from the runs file; "" when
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
		if slices.Contains([]string{"limit", "silent", "cap"}, r.Outcome) { // R18: a silence or cost-cap stop counts like a time-limit stop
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

// runs is every run the runs file records, rescues aside; a line that does
// not parse is left out.
func runs() []runRecord {
	return slices.DeleteFunc(records(), func(r runRecord) bool { return r.Outcome == outcomeRescued })
}

// records is every line of the runs file that parses, rescues too.
func records() []runRecord {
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
// many, settled against escalated to dk or ended by the usage limit, and their cost; "" for none.
func triageRuns() string {
	var n, settled, limited int
	var cost float64
	for _, r := range runs() {
		if strings.HasPrefix(r.Bead, "triage-") {
			n++
			cost += r.Cost
			switch r.Outcome {
			case "settled":
				settled++
			case "usage": // the usage limit ended it: nothing reached dk
				limited++
			}
		}
	}
	if n == 0 {
		return ""
	}
	ended := ""
	if limited > 0 {
		ended = fmt.Sprintf(", %d ended by the usage limit", limited)
	}
	return fmt.Sprintf("triage runs: %d, %d settled, %d escalated to dk%s, $%.2f\n", n, settled, n-settled-limited, ended, cost)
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
// line of a read (reading.String), the simplify step (simplify) or a cold
// read (readTitle). What the
// builder says, and a file it reads that quotes one, are not counted.
func reviewCost(log string) float64 {
	data, _ := os.ReadFile(log)
	var sum float64
	for line := range strings.Lines(string(data)) {
		var e event
		if json.Unmarshal([]byte(line), &e) != nil || e.Type != lineUser { // a tool's result comes back as the user's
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
		c, _ := strconv.ParseFloat(m[1]+m[2]+m[3], 64) // all but one are empty
		sum += c
	}
	return sum
}

var reviewLine = regexp.MustCompile(`(?m)^(?:review: \$([0-9]+\.[0-9]{2})(?: \S+)?, .+: (?:[0-9]+ findings(?:, posted on #[0-9]+)?|did not finish|not posted)|simplify: \$([0-9]+\.[0-9]{2}) \S+, \S+: .+|cold read: \$([0-9]+\.[0-9]{2}), \S+: .*)$`)

// outcomeRescued is the runs file's record of a rescue: a step a person or
// session took to get a bead the sweep started to merge (sdlc-4o2t.4).
const outcomeRescued = "rescued"

// rescued records a rescue of each of ids, at no cost.
func rescued(ids ...string) {
	for _, id := range ids {
		if id != "" {
			record(runRecord{Bead: id, Outcome: outcomeRescued, Time: time.Now().UTC()})
		}
	}
}

// builtBy reports whether the runs file shows a builder ran on bead id.
func builtBy(id string) bool {
	return slices.ContainsFunc(runs(), func(r runRecord) bool { return r.Bead == id })
}

// rescueReading is the share of the beads the sweep started in the 30 days
// before now, by their first run in rs, that this repo's bd shows closed
// with a merged PR and no rescue; rescue names the rescued ones. A bead
// still open counts as started and not landed.
func rescueReading(rs []runRecord, beads []bead, now time.Time) (r starReading, started, landed int, rescue []string) {
	r = starReading{name: "lands without rescue (%)", why: "no bead a sweep started in the last 30 days", direction: dirUp, source: "the sweep's runs file and bd"}
	first, saved := map[string]time.Time{}, map[string]bool{}
	for _, x := range rs {
		if strings.HasPrefix(x.Bead, "pr-") || strings.HasPrefix(x.Bead, "triage-") || strings.HasSuffix(x.Bead, "-check") {
			continue
		}
		if x.Outcome == outcomeRescued {
			saved[x.Bead] = true
			continue
		}
		if t, ok := first[x.Bead]; !ok || x.Time.Before(t) {
			first[x.Bead] = x.Time
		}
	}
	byID := indexBeads(beads)
	for _, id := range slices.Sorted(maps.Keys(first)) {
		b, ok := byID[id]
		if at := first[id]; !ok || now.Sub(at) > 30*24*time.Hour || at.After(now) {
			continue
		}
		started++
		switch {
		case saved[id]:
			rescue = append(rescue, id)
		case b.Status == statusClosed && strings.HasPrefix(b.CloseReason, "Merged as "):
			landed++
		}
	}
	if started > 0 {
		r.value = strconv.Itoa(landed * 100 / started)
	}
	return r, started, landed, rescue
}

// rescueLine is rescueReading as --outcomes prints it.
func rescueLine(beads []bead, now time.Time) string {
	r, started, landed, rescue := rescueReading(records(), beads, now)
	if r.value == "" {
		return "lands without rescue: not read: " + r.why + "\n"
	}
	line := fmt.Sprintf("lands without rescue: %d of %d beads the sweep started in the last 30 days merged with no rescue (%s%%)", landed, started, r.value)
	if len(rescue) > 0 {
		line += "; rescued: " + strings.Join(rescue, ", ")
	}
	return line + "\n"
}
