package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// voiceFile is where a repo keeps the lines dk picked as how its client's
// user is spoken to, one a line. A repo without one has no client-facing
// words, and its epics get no review of them.
const voiceFile = "docs/voice.md"

// wordsTitle is the title of the one needs-dk bead that asks dk to review
// the n lines epic added or changed in its beads' golden files.
func wordsTitle(epic string, n int) string {
	return fmt.Sprintf("review the words %s shows the client's user (%s)", epic, plural(n, "line"))
}

// isWords says b is epic's words review, open or closed.
func isWords(b bead, epic string) bool {
	return b.Parent == epic && strings.HasPrefix(b.Title, "review the words "+epic+" shows the client's user (")
}

// wordsWait is what status says of an epic whose words review is open:
// "<epic> waits on dk: review the words it shows the client's user (7
// lines)"; "" when none is open.
func wordsWait(epic string, all []bead) string {
	for i := range all {
		if b := all[i]; isWords(b, epic) && b.Status != statusClosed {
			return epic + " waits on dk: " + strings.Replace(b.Title, " "+epic+" ", " it ", 1)
		}
	}
	return ""
}

// reviewWords files epic e's words review, once an epic, before its check:
// in a repo whose checkout dir holds docs/voice.md, the lines e's merged
// PRs added or changed in the golden files its closed beads name, from the
// parent of the first of those merges to main, each with its file and line
// number, after one cold read of them against docs/voice.md. It says what
// it filed, or "" when it filed nothing: no voice file, a review filed
// before, or no line changed. The engine never writes docs/voice.md.
func reviewWords(ctx context.Context, dir string, e bead, all []bead) string {
	voice, err := os.ReadFile(filepath.Join(dir, voiceFile))
	if err != nil || slices.ContainsFunc(all, func(b bead) bool { return isWords(b, e.ID) }) {
		return ""
	}
	in := inScope(all, e.ID)
	var paths []string
	var built []bead
	for i := range all {
		b := all[i]
		if !in[b.ID] || b.ID == e.ID || b.Status != statusClosed {
			continue
		}
		found := false
		for _, m := range goldenLine.FindAllStringSubmatch(b.Description+"\n"+b.Acceptance, -1) {
			found = true
			if !slices.Contains(paths, m[1]) {
				paths = append(paths, m[1])
			}
		}
		if found {
			built = append(built, b)
		}
	}
	if len(paths) == 0 {
		return ""
	}
	lines := changedLines(ctx, dir, epicPRs(ctx, built), paths)
	if len(lines) == 0 {
		return ""
	}
	body := wordsBody(ctx, string(voice), lines)
	title := wordsTitle(e.ID, len(lines))
	id, err := command(ctx, "bd", "create", title, "--parent", e.ID, "--labels", "needs-dk", "--description", body, "--silent")
	if err != nil {
		return "words review not filed: " + err.Error()
	}
	return "held for dk: " + strings.TrimSpace(id) + " " + title
}

// epicPRs is the numbers of the merged PRs that closed bs.
func epicPRs(ctx context.Context, bs []bead) map[int]bool {
	merged, _ := mergedPRs(ctx)
	nums := map[int]bool{}
	for i := range bs {
		p := prFor(merged, bs[i].ID)
		if p == nil {
			if q, _ := beadPR(ctx, bs[i], time.Time{}); q != nil && q.State == prMerged {
				p = q
			}
		}
		if p != nil {
			nums[p.Number] = true
		}
	}
	return nums
}

// changedLines is each line added or changed in paths from the parent of
// the first commit on dir's HEAD that merged one of nums, to HEAD, as
// "<path>:<line>: <text>"; none when no such commit is found.
func changedLines(ctx context.Context, dir string, nums map[int]bool, paths []string) []string {
	log, err := commandIn(ctx, dir, "git", "log", "--reverse", "--format=%H %s", "HEAD")
	if err != nil {
		return nil
	}
	first := ""
	for l := range strings.Lines(log) {
		sha, subject, _ := strings.Cut(strings.TrimSpace(l), " ")
		if m := mergedAs.FindStringSubmatch(subject); m != nil {
			if n, _ := strconv.Atoi(m[1]); nums[n] {
				first = sha
				break
			}
		}
	}
	if first == "" {
		return nil
	}
	base, err := commandIn(ctx, dir, "git", "rev-parse", "--verify", "-q", first+"^")
	if err != nil {
		base = "4b825dc642cb6eb9a060e54bf8d69288fbee4904" // the empty tree: the merge was the first commit
	}
	var out []string
	for _, p := range paths {
		diff, err := commandIn(ctx, dir, "git", "diff", "-U0", "--no-color", "--no-ext-diff", strings.TrimSpace(base), "HEAD", "--", p)
		if err != nil {
			continue
		}
		n := 0
		for l := range strings.Lines(diff) {
			switch {
			case strings.HasPrefix(l, "@@"):
				// @@ -a,b +c,d @@: the new lines start at c
				_, plus, _ := strings.Cut(l, "+")
				start, _, _ := strings.Cut(strings.Fields(plus)[0], ",")
				n, _ = strconv.Atoi(start)
			case strings.HasPrefix(l, "+++"):
			case strings.HasPrefix(l, "+"):
				if text := strings.TrimSpace(strings.TrimPrefix(l, "+")); text != "" {
					out = append(out, fmt.Sprintf("%s:%d: %s", p, n, text))
				}
				n++
			}
		}
	}
	return out
}

// wordsBody is the review bead's body: what dk does, the cold read's cost
// and what it flagged, and each line, a flagged one with why and the line
// the reader would write instead. A read that fails says "cold read failed"
// and the lines are listed as they are.
func wordsBody(ctx context.Context, voice string, lines []string) string {
	var flags []struct{ Line, Why, Instead string }
	cost, err := askColdJSON(ctx, "You read lines a client's user will see, cold. You did not write them. Judge each against the voice guide: lines dk picked as how this client's user is spoken to.\n"+
		`Answer with JSON only: [{"line": "<path>:<n>", "why": "...", "instead": "..."}], one entry for each line that breaks the guide's voice, with why in one line and the line you would write instead; [] when none does.`+"\n\n"+
		"Voice guide:\n"+voice+"\nThe lines:\n"+strings.Join(lines, "\n")+"\n", &flags)
	var b strings.Builder
	fmt.Fprintf(&b, "dk: read each line and correct any that is wrong; the agent that applies a correction adds the corrected line to %s in the same PR. Close this bead when the words are right; the epic closes after it.\n\nEach line below is one a client's user reads that this epic added or changed, with its golden file and line number.\n\n", voiceFile)
	flagged := map[string]string{}
	switch {
	case err != nil:
		fmt.Fprintf(&b, "cold read failed: $%.2f, %s: %s\n\n", cost, coldReadModel, err)
	default:
		for _, f := range flags {
			why := f.Why
			if f.Instead != "" {
				why += "; it would read: " + f.Instead
			}
			flagged[strings.TrimSpace(f.Line)] = why
		}
		fmt.Fprintf(&b, "cold read: $%.2f, %s: flagged %d of %s\n\n", cost, coldReadModel, len(flagged), plural(len(lines), "line"))
	}
	for _, l := range lines {
		at, _, _ := strings.Cut(l, ": ")
		fmt.Fprintf(&b, "- %s\n", l)
		if why, ok := flagged[at]; ok {
			fmt.Fprintf(&b, "  flagged: %s\n", why)
		}
	}
	return b.String()
}
