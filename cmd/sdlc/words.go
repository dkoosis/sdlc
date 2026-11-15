package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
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

// readPRs is the line of a words review's body naming the merged PRs whose
// lines it listed: "PRs read: #11, #13".
var readPRs = regexp.MustCompile(`(?m)^PRs read: (.*)$`)

// reviewed is the merged PRs epic's closed words reviews listed the lines
// of, and all is true when one of them names none: a review filed before
// reviews named their PRs, taken to have covered every line.
func reviewed(epic string, bs []bead) (nums map[int]bool, all bool) {
	nums = map[int]bool{}
	for i := range bs {
		if !isWords(bs[i], epic) {
			continue
		}
		m := readPRs.FindStringSubmatch(bs[i].Description)
		if m == nil {
			return nil, true
		}
		for f := range strings.SplitSeq(m[1], ",") {
			if n, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(f), "#")); err == nil {
				nums[n] = true
			}
		}
	}
	return nums, false
}

// reviewWords files epic e's words review before its check: in a repo whose
// checkout dir holds docs/voice.md, the lines e's merged PRs wrote in the
// golden files its closed beads name and main still holds, each with its
// file and line number, after one cold read of them against docs/voice.md.
// A later review, filed once dk closed the last, lists only the lines of
// PRs no review has listed, such as a gap bead's the checker filed. It says
// what it did, or "" when it filed nothing and the check goes on: no voice
// file, a review still open, or no line no review listed. ok is false when
// the review could not be read or filed, and the check waits for a later
// sweep. The engine never writes docs/voice.md.
func reviewWords(ctx context.Context, dir string, e bead, all []bead) (said string, ok bool) {
	voice, err := os.ReadFile(filepath.Join(dir, voiceFile))
	if err != nil || slices.ContainsFunc(all, func(b bead) bool { return isWords(b, e.ID) && b.Status != statusClosed }) {
		return "", true
	}
	done, every := reviewed(e.ID, all)
	if every {
		return "", true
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
		return "", true
	}
	nums, unread := epicPRs(ctx, built)
	if unread != "" { // a review read from some of its PRs would miss lines, once and for all
		return "words review not read: " + unread, false
	}
	for n := range done {
		delete(nums, n)
	}
	lines, err := changedLines(ctx, dir, nums, paths)
	if err != nil {
		return "words review not read: " + err.Error(), false
	}
	if len(lines) == 0 {
		return "", true
	}
	read := make([]int, 0, len(nums))
	for n := range nums {
		read = append(read, n)
	}
	slices.Sort(read)
	refs := make([]string, len(read))
	for i, n := range read {
		refs[i] = "#" + strconv.Itoa(n)
	}
	body := wordsBody(ctx, string(voice), lines) + "\nPRs read: " + strings.Join(refs, ", ") + "\n"
	title := wordsTitle(e.ID, len(lines))
	id, err := command(ctx, "bd", "create", title, "--parent", e.ID, "--labels", "needs-dk", "--description", body, "--silent")
	if err != nil {
		return "words review not filed: " + err.Error(), false
	}
	return "held for dk: " + strings.TrimSpace(id) + " " + title, true
}

// epicPRs is the numbers of this repo's merged PRs that closed bs, each
// one that names a bead, and why one could not be read, "" when each was. A
// PR merged in another repo is passed over: its number is that repo's, and
// would pick this repo's PR of the same number.
func epicPRs(ctx context.Context, bs []bead) (map[int]bool, string) {
	merged, _ := mergedPRs(ctx) // a bead it misses is read alone
	nums := map[int]bool{}
	for i := range bs {
		found := false
		for j := range merged {
			if p := merged[j]; !p.Elsewhere && prFor(merged[j:j+1], bs[i].ID) != nil {
				nums[p.Number], found = true, true
			}
		}
		if found {
			continue
		}
		q, unread := beadPR(ctx, bs[i], time.Time{})
		if unread != "" {
			return nil, bs[i].ID + ": " + unread
		}
		if q != nil && q.State == prMerged {
			nums[q.Number] = true
		}
	}
	return nums, ""
}

// changedLines is each line of paths at dir's HEAD that git blame gives
// to one of the commits merging nums (subject ending "(#n)"), as
// "<path>:<line>: <text>". A line another PR wrote, or last changed, is
// not the epic's, even with the same text.
func changedLines(ctx context.Context, dir string, nums map[int]bool, paths []string) ([]string, error) {
	log, err := commandIn(ctx, dir, "git", "log", "--format=%H %s", "HEAD")
	if err != nil {
		return nil, err
	}
	merges := map[string]bool{}
	for l := range strings.Lines(log) {
		sha, subject, _ := strings.Cut(strings.TrimSpace(l), " ")
		if m := mergedAs.FindStringSubmatch(subject); m != nil {
			if n, _ := strconv.Atoi(m[1]); nums[n] {
				merges[sha] = true
			}
		}
	}
	var out []string
	if len(merges) == 0 {
		return nil, nil
	}
	for _, p := range paths {
		if _, err := commandIn(ctx, dir, "git", "cat-file", "-e", "HEAD:"+p); err != nil {
			continue // a golden file main no longer holds shows dk nothing
		}
		blame, err := commandIn(ctx, dir, "git", "blame", "--line-porcelain", "HEAD", "--", p)
		if err != nil {
			return nil, err
		}
		// each line: a header "<sha> <old> <new> …", fields, then "\t<text>"
		sha, n := "", 0
		for l := range strings.Lines(blame) {
			switch {
			case strings.HasPrefix(l, "\t"):
				if text := strings.TrimSpace(l); text != "" && merges[sha] {
					out = append(out, fmt.Sprintf("%s:%d: %s", p, n, text))
				}
			default:
				if m := blameHead.FindStringSubmatch(l); m != nil {
					sha = m[1]
					n, _ = strconv.Atoi(m[2])
				}
			}
		}
	}
	return out, nil
}

// blameHead is a line's header in git blame --line-porcelain: the commit
// that wrote it, its line in that commit, and its line at HEAD.
var blameHead = regexp.MustCompile(`^([0-9a-f]{40,64}) [0-9]+ ([0-9]+)`)

// flagAt is the "<path>:<n>" a reader's flag names, whether it gave that
// alone or the whole listed line.
var flagAt = regexp.MustCompile(`^\s*(\S+?:[0-9]+)\b`)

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
			if m := flagAt.FindStringSubmatch(f.Line); m != nil {
				flagged[m[1]] = why
			}
		}
		n := 0
		for _, l := range lines {
			at, _, _ := strings.Cut(l, ": ")
			if _, ok := flagged[at]; ok {
				n++
			}
		}
		fmt.Fprintf(&b, "cold read: $%.2f, %s: flagged %d of %s\n\n", cost, coldReadModel, n, plural(len(lines), "line"))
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
