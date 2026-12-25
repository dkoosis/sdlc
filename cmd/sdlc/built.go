package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// builderPrompt matches the opening of each prompt a sweep gives a builder
// (buildPrompt, shipPrompt, fixPrompt). Any other headless run on a branch
// is a reader ship started, whose cost has a line of its own.
var builderPrompt = regexp.MustCompile(`^(Build bead|Check and ship the branch of bead|Rebase PR|Fix the failing CI on PR|Answer every review finding on PR) `)

// builtLine is the Pre-push review section's line on the work that made
// branch, in the checkout at root: each model, the working time and the cost
// at list price, "not measured" for what no transcript gives. It reads the
// repo's sessions and subagents of the last 30 days, so a builder that was
// stopped and the one that went on both count. Work a session did on the
// branch from another folder is not marked as the branch's, so it is not
// counted.
func builtLine(root, branch string, now time.Time) string {
	files, _ := sessionFiles(now, repoTranscripts(os.Getenv("HOME"), root)...)
	ts := make([]transcript, len(files))
	_ = inParallel(len(files), func(i int) error {
		ts[i] = onBranch(files[i], branch)
		return nil
	})
	var models, unpriced []string
	var dollars float64
	spans := make([][2]time.Time, 0, len(ts))
	for i := range ts {
		for _, r := range ts[i].replies {
			models = append(models, r.model)
			if _, ok := prices[r.model]; !ok || r.used == nil {
				unpriced = append(unpriced, r.model)
				continue
			}
			dollars += r.used.price(r.model)
		}
		spans = append(spans, worked(&ts[i])...)
	}
	if len(models) == 0 {
		return "built by: model, time and cost not measured\n"
	}
	models = slices.Compact(slices.Sorted(slices.Values(models)))
	cost := fmt.Sprintf("$%.2f at list price", dollars)
	if len(unpriced) > 0 {
		cost = "cost not measured (no price or usage for " + strings.Join(slices.Compact(slices.Sorted(slices.Values(unpriced))), ", ") + ")"
	}
	return fmt.Sprintf("built by %s, %.0f min, %s\n", strings.Join(models, " and "), covered(spans).Minutes(), cost)
}

// onBranch is the transcript in file, only its lines on branch: those
// written in the branch's worktree, or, outside any worktree, marked with
// the branch. A session that moves into a worktree keeps the mark of the
// branch it left, so there the folder decides. It is empty for a file it
// cannot read and for a headless run that is no builder's.
func onBranch(file, branch string) transcript {
	data, err := os.ReadFile(file)
	src := string(data)
	if err != nil || !strings.Contains(src, branch) {
		return transcript{}
	}
	if strings.Contains(src, `"entrypoint":"sdk-cli"`) && filepath.Base(filepath.Dir(file)) != "subagents" && !builderPrompt.MatchString(firstPrompt(src)) {
		return transcript{}
	}
	var on strings.Builder
	for line := range strings.Lines(src) {
		_, cwd, _ := strings.Cut(line, `"cwd":"`)
		cwd, _, _ = strings.Cut(cwd, `"`)
		_, tree, in := strings.Cut(cwd, "/.claude/worktrees/")
		tree, _, _ = strings.Cut(tree, "/")
		if in && tree == branch || !in && strings.Contains(line, `"gitBranch":"`+branch+`"`) {
			on.WriteString(line)
		}
	}
	return parseTranscript(on.String())
}

// firstPrompt is the first user line's text in the transcript src.
func firstPrompt(src string) string {
	for line := range strings.Lines(src) {
		var l struct {
			Type    string
			Message struct{ Content json.RawMessage }
		}
		if strings.Contains(line, `"type":"user"`) && decode(line, &l) == nil && l.Type == lineUser {
			return toolText(l.Message.Content)
		}
	}
	return ""
}

// worked is the spans of t in which its agent worked: from each line to the
// next, but for a gap over gapLimit and one dk's reply ends, a wait for him.
func worked(t *transcript) [][2]time.Time {
	times := slices.SortedFunc(slices.Values(t.times), time.Time.Compare)
	spans := make([][2]time.Time, 0, len(times))
	for i := 1; i < len(times); i++ {
		waited := slices.ContainsFunc(t.answers, func(a answer) bool { return a.at.Equal(times[i]) })
		if !waited && times[i].Sub(times[i-1]) <= gapLimit {
			spans = append(spans, [2]time.Time{times[i-1], times[i]})
		}
	}
	return spans
}

// covered is the time spans cover, an overlap of two, as of a session and
// its subagent, counted once.
func covered(spans [][2]time.Time) time.Duration {
	slices.SortFunc(spans, func(a, b [2]time.Time) int { return a[0].Compare(b[0]) })
	var sum time.Duration
	var end time.Time
	for _, s := range spans {
		if from := later(s[0], end); s[1].After(from) {
			sum += s[1].Sub(from)
			end = s[1]
		}
	}
	return sum
}
