package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// measure is how much a change is: lines and files changed (git), and
// reach, the files elsewhere that depend on what changed (Go: callers, from
// snipe; anything else: files that name the changed file, from rg).
type measure struct {
	lines, files, reach int
}

// recent is how many commits on main a change is compared against. "High"
// means in the top quarter of them; there is no fixed figure.
const recent = 30

// changeMeasure measures the change base→head. An empty head is the working
// tree, whose reach snipe reads as of HEAD.
func changeMeasure(ctx context.Context, base, head string, files []string) (measure, error) {
	args := []string{"diff", "--numstat", "--no-renames", base}
	if head != "" {
		args = append(args, head)
	}
	out, err := command(ctx, "git", args...)
	if err != nil {
		return measure{}, err
	}
	m := measure{files: len(files)}
	counted := map[string]bool{}
	for line := range strings.SplitSeq(out, "\n") {
		add, rest, _ := strings.Cut(line, "\t")
		del, name, _ := strings.Cut(rest, "\t")
		a, _ := strconv.Atoi(add) // binary files count 0
		d, _ := strconv.Atoi(del)
		m.lines += a + d
		counted[name] = true
	}
	for _, f := range files {
		if !counted[f] { // a new file git doesn't track yet
			b, _ := os.ReadFile(f)
			m.lines += bytes.Count(b, []byte("\n"))
		}
	}
	if head == "" {
		head = "HEAD"
	}
	m.reach = reach(ctx, base, head, files)
	return m, nil
}

var blast = regexp.MustCompile(`callers across (\d+) files`)

// reach counts the files that depend on the changed ones. Go reach comes
// from snipe when it can answer; otherwise every file is looked up by name.
func reach(ctx context.Context, base, head string, files []string) int {
	n := 0
	var byName []string
	for _, f := range files {
		if path.Ext(f) == ".go" {
			continue
		}
		byName = append(byName, f)
	}
	if len(byName) < len(files) {
		if callers, ok := snipeReach(ctx, base, head); ok {
			n += callers
		} else {
			byName = files
		}
	}
	for _, f := range byName {
		out, err := command(ctx, "rg", "-l", "-F", "--glob", "!"+f, path.Base(f))
		if err == nil && out != "" {
			n += strings.Count(out, "\n") + 1
		}
	}
	return n
}

// snipeReach is the files calling the Go symbols changed base→head.
func snipeReach(ctx context.Context, base, head string) (int, bool) {
	out, err := command(ctx, "snipe", "risk", "--format", "json", base, head)
	if err != nil {
		return 0, false
	}
	var r struct {
		Results []struct {
			Reasons []struct {
				Signal string `json:"signal"`
				Detail string `json:"detail"`
			} `json:"reasons"`
		} `json:"results"`
	}
	if json.Unmarshal([]byte(out), &r) != nil || len(r.Results) == 0 {
		return 0, false
	}
	for _, reason := range r.Results[0].Reasons {
		if reason.Signal == "blast" {
			if sub := blast.FindStringSubmatch(reason.Detail); sub != nil {
				n, _ := strconv.Atoi(sub[1])
				return n, true
			}
		}
	}
	return 0, true
}

// history measures the last recent commits on main.
func history(ctx context.Context) ([]measure, error) {
	out, err := command(ctx, "git", "log", "--format=%H", "-n", strconv.Itoa(recent), "main")
	if err != nil {
		return nil, err
	}
	var hist []measure
	for c := range strings.SplitSeq(out, "\n") {
		files, err := command(ctx, "git", "diff", "--name-only", "--no-renames", c+"~1", c)
		if err != nil {
			continue // the root commit
		}
		m, err := changeMeasure(ctx, c+"~1", c, strings.Split(files, "\n"))
		if err != nil {
			return nil, err
		}
		hist = append(hist, m)
	}
	return hist, nil
}

// bigOrFar says whether m is in the top quarter of hist on any measure, and
// which one tipped it.
func bigOrFar(m measure, hist []measure) (string, bool) {
	if len(hist) < 4 {
		return "", false // too little history to call anything big
	}
	for _, x := range []struct {
		name string
		of   func(measure) int
	}{
		{"lines changed", func(m measure) int { return m.lines }},
		{"files changed", func(m measure) int { return m.files }},
		{"files that depend on it", func(m measure) int { return m.reach }},
	} {
		got := x.of(m)
		if q := topQuarter(hist, x.of); got > q {
			return fmt.Sprintf("%d %s; most of the last %d changes on main had %d or fewer", got, x.name, len(hist), q), true
		}
	}
	return "", false
}

// topQuarter is the value three quarters of hist sit at or below.
func topQuarter(hist []measure, of func(measure) int) int {
	vals := make([]int, len(hist))
	for i, m := range hist {
		vals[i] = of(m)
	}
	slices.Sort(vals)
	return vals[len(vals)*3/4]
}
