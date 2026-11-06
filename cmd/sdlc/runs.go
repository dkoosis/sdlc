package main

import (
	"context"
	"encoding/json"
	"errors"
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

// record appends the run to the runs file. Unlike the run's log, which the
// next run of its bead overwrites, the file keeps every run. A write that
// fails loses the record, not the run.
func record(name string, err, cause error, cost float64) {
	r := runRecord{name, "done", cost, time.Now().UTC()}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		r.Outcome = "limit"
	case err != nil && errors.Is(cause, errSilent):
		r.Outcome = "silent"
	case err != nil:
		r.Outcome = "failed"
	}
	line, merr := json.Marshal(r)
	if merr != nil {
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
	data, _ := os.ReadFile(runsFile())
	var n, stopped int
	var all, lost float64
	for line := range strings.Lines(string(data)) {
		var r runRecord
		if json.Unmarshal([]byte(line), &r) != nil {
			continue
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

// usageCost prices the assistant replies in a builder's log from their token
// usage, as --outcomes prices a session; a reply the stream repeats counts once.
func usageCost(log string) float64 {
	data, _ := os.ReadFile(log)
	cost := map[string]float64{}
	n := 0
	for line := range strings.Lines(string(data)) {
		var e struct {
			Type    string `json:"type"`
			Message struct {
				ID    string  `json:"id"`
				Model string  `json:"model"`
				Usage *tokens `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &e) != nil || e.Type != "assistant" || e.Message.Usage == nil {
			continue
		}
		id := e.Message.ID
		if id == "" {
			n++
			id = fmt.Sprint("line ", n)
		}
		cost[id] = e.Message.Usage.price(e.Message.Model)
	}
	var sum float64
	for _, c := range cost {
		sum += c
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
		var e struct {
			Type    string `json:"type"`
			Message struct {
				Content []struct {
					Content json.RawMessage `json:"content"` // a string, or text blocks
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &e) != nil || e.Type != "user" { // a tool's result comes back as the user's
			continue
		}
		for _, c := range e.Message.Content {
			for _, m := range reviewLine.FindAllStringSubmatch(toolText(c.Content), -1) {
				c, _ := strconv.ParseFloat(m[1]+m[2], 64) // one of the two is empty
				sum += c
			}
		}
	}
	return sum
}

var reviewLine = regexp.MustCompile(`(?m)^(?:review: \$([0-9]+\.[0-9]{2}) \S+, \S+: [0-9]+ findings|cold read: \$([0-9]+\.[0-9]{2}), \S+: .*)$`)
