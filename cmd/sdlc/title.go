package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dkoosis/sdlc"
)

var prTitle = regexp.MustCompile(`^(feat|fix|docs|refactor|test|chore|perf|build|ci|style|revert)(\([^)]*\))?!?: (.+)$`)

// maxTitle is how many characters a title has: a list shows about that many.
const maxTitle = 80

// titleFault is what is wrong with a PR's title, which a squash merge makes
// the commit subject: it needs a Conventional Commits type, no scope, and
// the length of a bead's title behind its type
// (skills/task/references/title.md). "" when nothing is wrong.
func titleFault(title string) string {
	m := prTitle.FindStringSubmatch(title)
	switch {
	case m == nil:
		return "it has no Conventional Commits type in front"
	case m[2] != "":
		return "it has a scope in brackets, which nothing reads"
	}
	return titleLength(m[3])
}

// titleLength is what is wrong with title's length, or "".
func titleLength(title string) string {
	if n := utf8.RuneCountInString(title); n > maxTitle {
		return fmt.Sprintf("it has %d characters; a title has %d or fewer", n, maxTitle)
	}
	return ""
}

// Title is `sdlc title`: a cold read of a title, advice for a recipe to
// take as it writes one (SPEC.md, R22).
type Title struct {
	Text   string `arg:"" help:"The title, with no type in front."`
	Parent string `help:"The epic the bead goes under, so the first reader sees its title."`
	Goal   string `required:"" help:"What the bead delivers, for the second reader to compare the first's reading with."`
}

// run prints what the read says and returns 1 only when the title is too
// long; a flag is advice.
func (t Title) run(ctx context.Context, out io.Writer) int {
	if fault := titleLength(t.Text); fault != "" {
		_ = write(out, "not read: "+fault+"\n")
		return 1
	}
	_ = write(out, readTitle(ctx, t.Parent, t.Goal, t.Text))
	for _, p := range outsideRepos(t.Text + "\n" + t.Goal) {
		_ = write(out, "  outside any git repo: "+p+": no builder can open a PR for it; file the bead in the repo that holds the file, or edit it by hand\n")
	}
	return 0
}

// filePath is a path that starts with ~/ or /, after the start of the text,
// a space, a quote or a bracket, less any trailing punctuation.
var filePath = regexp.MustCompile("(?:^|[\\s\"'`(])((?:~|/[^\\s\"'`/]+)/[^\\s\"'`),;]*[^\\s\"'`),;.:!?])")

// outsideRepos is each path text names that lies in no git repo, so a bead
// whose target it is cannot be built into a PR (sdlc-fa9n). A path that does
// not exist yet is judged by the nearest folder above it that does.
func outsideRepos(text string) []string {
	home, _ := os.UserHomeDir()
	var out []string
	for _, m := range filePath.FindAllStringSubmatch(text, -1) {
		p := m[1]
		abs := p
		if rest, ok := strings.CutPrefix(p, "~/"); ok {
			if home == "" {
				continue
			}
			abs = filepath.Join(home, rest)
		}
		if !inRepo(abs) && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// inRepo reports whether path, or a folder above it, holds a .git. The
// nearest part of path that exists is resolved first, so a link into a
// repo counts as in it.
func inRepo(path string) bool {
	dir := filepath.Clean(path)
	for ; dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			dir = resolved
			break
		}
	}
	for ; ; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return true
		}
		if dir == filepath.Dir(dir) {
			return false
		}
	}
}

// coldReadModel is the model that reads a title cold: the most capable one
// sweep's --builder knows (dk chose, 2026-10-13).
const coldReadModel = "fable"

// coldReadLimit is how long each reader may take.
const coldReadLimit = 3 * time.Minute

// readTitle gives one title a cold read: two fresh
// claudes, started as a sweep's builder is but with no tools. The first sees
// only the North Star headline of the repo it runs in, title.md's rules, the
// title and its parent epic's title, or "none", and says what the work
// delivers, any word it could not place and any rule the title breaks. The
// second sees only that reading, those words and goal, and flags a reading
// that would mislead dk or leave him unable to tell. It says, first, the
// read's cost, in a form the sweep adds to what it spent (reviewCost), then
// "not flagged", "not read" with why, or "flagged" with the reason, and on a
// line the first reader's style note. A parent bd cannot show or no goal is
// "not read", with no model run.
func readTitle(ctx context.Context, parent, goal, title string) string {
	if strings.TrimSpace(goal) == "" {
		return fmt.Sprintf("cold read: $0.00, %s: not read: no goal to compare it with\n", coldReadModel)
	}
	epic := "none"
	if parent != "" {
		var e []bead
		err := bdJSON(ctx, &e, "show", parent)
		if err == nil && len(e) == 0 {
			err = errors.New("no such bead")
		}
		if err != nil { // a read under no epic would pass what its epic flags
			return fmt.Sprintf("cold read: $0.00, %s: not read: parent %s: %v\n", coldReadModel, parent, err)
		}
		if len(e) > 0 {
			epic = e[0].Title
		}
	}
	root, _ := repoRoot(ctx)
	reason, notes, cost, err := readCold(ctx, northStar(ctx, root).text, epic, goal, title)
	said := fmt.Sprintf("cold read: $%.2f, %s: ", cost, coldReadModel)
	switch {
	case err != nil:
		return said + "not read: " + err.Error() + "\n"
	case reason == "":
		said += "not flagged\n"
	default:
		said += "flagged: " + reason + "\n"
	}
	if notes != "" {
		said += "  style note: " + notes + "\n"
	}
	return said
}

// readCold runs readTitle's two readers and returns the second's reason
// when it flags the title, else "", the first's style notes and what the
// reads cost. An answer with no reading, or no ok or misleads, is an error.
func readCold(ctx context.Context, star, epic, goal, title string) (reason, notes string, cost float64, err error) {
	var readings []struct {
		Notes, Unclear string
		ReadsAs        string `json:"reads_as"`
	}
	cost, err = askColdJSON(ctx, "You read a title cold. dk sees it alone in a list. You know only the project's North Star and the title's epic.\n"+
		"North Star: "+star+"\n"+
		"Say what you think the work delivers, name any word you could not place, and note any rule of the guide below the title breaks. A note names the rule or shape broken and may give a better title.\n"+
		`Answer with JSON only: [{"reads_as": "...", "unclear": "...", "notes": "..."}]; unclear and notes are one line each, or "".`+"\n\n"+
		sdlc.TitleRules+"\nThe title:\nepic: "+epic+" | title: "+title+"\n", &readings)
	if err != nil {
		return "", "", cost, err
	}
	if len(readings) == 0 || strings.TrimSpace(readings[0].ReadsAs+readings[0].Unclear) == "" {
		return "", "", cost, errors.New("its answer has no reading")
	}
	r := readings[0] // words it could not place are a reading
	var verdicts []struct{ Verdict, Reason string }
	spent, err := askColdJSON(ctx, "You compare a reading with a goal. A reader saw only a title dk will see in a list, and wrote what it thinks the work delivers. Would dk, trusting that reading, be misled about what the work delivers, or left unable to tell? "+
		"Wrong emphasis or missing detail is fine; a wrong subject, a wrong outcome, or a reading too vague to tell what changed is not.\n"+
		`Answer with JSON only: [{"verdict": "ok", "reason": ""}]; verdict is ok or misleads, and a reason says in one line what dk would get wrong.`+"\n\n"+
		fmt.Sprintf("reads as: %s\ncould not place: %s\ngoal: %s\n", r.ReadsAs, cmp.Or(r.Unclear, "nothing"), goal), &verdicts)
	cost += spent
	switch {
	case err != nil:
		return "", "", cost, err
	case len(verdicts) == 0 || verdicts[0].Verdict != "ok" && verdicts[0].Verdict != "misleads":
		return "", "", cost, errors.New("its answer has no verdict")
	case verdicts[0].Verdict == "misleads":
		reason = cmp.Or(verdicts[0].Reason, "the reader's verdict: misleads")
	}
	return reason, r.Notes, cost, nil
}

// askColdJSON runs the cold reader on prompt and decodes the JSON array in its
// answer into v, returning what it cost.
func askColdJSON(ctx context.Context, prompt string, v any) (float64, error) {
	return askJSON(ctx, coldReadModel, prompt, v)
}

// askJSON runs model, with no tools and up to $1, on prompt and decodes the
// JSON array in its answer into v, returning what it cost.
func askJSON(ctx context.Context, model, prompt string, v any) (float64, error) {
	ctx, cancel := context.WithTimeout(ctx, coldReadLimit)
	defer cancel()
	argv, err := Sweep{Builder: model, Dollars: 1}.builder(ctx)
	if err != nil {
		return 0, err
	}
	// a cold read uses no nugs: mnemd's hooks show it none (sdlc-c1g7)
	argv = slices.Concat([]string{"env", "MNEMD_SHOW=off"}, argv, []string{"--tools", ""})
	log, err := os.CreateTemp("", "sdlc-ask-")
	if err != nil {
		return 0, err
	}
	defer func() { _ = log.Close(); _ = os.Remove(log.Name()) }()
	var cost float64
	var answer string
	// a model with no tools sometimes writes a tool call as its answer: it is
	// asked once more, told it has none (sdlc health 2026-12-13)
	for _, p := range []string{prompt, prompt + "\n\n" + noToolsRetry} {
		var spent float64
		_, _ = log.Seek(0, io.SeekStart) // the log holds this run alone
		_ = log.Truncate(0)
		answer, spent, err = headless(ctx, "", argv, p, log, io.Discard)
		if err != nil && spent == 0 { // a stopped claude printed no result; price what it used
			spent = usageCost(log.Name())
		}
		cost += spent
		switch {
		case errors.Is(err, context.DeadlineExceeded):
			return cost, fmt.Errorf("claude took longer than %s", coldReadLimit)
		case err != nil:
			return cost, fmt.Errorf("claude: %w", err)
		case decodeJSONArray(answer, v):
			return cost, nil
		}
	}
	return cost, fmt.Errorf("its answer is not the JSON asked for: %q", answer)
}

// noToolsRetry follows a prompt whose first answer held no JSON array.
const noToolsRetry = "You have no tools: you cannot run a command or read a file. Judge from the text above alone, and answer with the JSON array alone."

// decodeJSONArray decodes into v the JSON array in answer's ```json fence
// when it has one, so prose after the fence, such as a Markdown link, is
// never taken for part of it. Without a fence that decodes, it takes the
// array that ends at answer's last ']', starting at the first '[' that makes
// one, so prose before it, such as a Markdown link's [text] or a bracketed
// [1], is never taken for it.
func decodeJSONArray(answer string, v any) bool {
	if _, fenced, ok := strings.Cut(answer, "```json"); ok {
		body, _, _ := strings.Cut(fenced, "```")
		body = strings.TrimSpace(body)
		if strings.HasPrefix(body, "[") && json.Unmarshal([]byte(body), v) == nil {
			return true
		}
	}
	end := strings.LastIndexByte(answer, ']')
	for i := range max(end, 0) {
		if answer[i] == '[' && json.Unmarshal([]byte(answer[i:end+1]), v) == nil {
			return true
		}
	}
	return false
}

// sdlc title is one of the commands; its place orders --help.
var _ = addCommand(40, "title", "Give a title a cold read, as advice: one reader says what the title delivers, a second compares that with --goal. Print the read's cost, whether it is flagged and why, any style note and each path named that lies in no git repo. Exit 1 only when the title is over 80 characters.", func() cmd { return &Title{} })

func (t Title) do(ctx context.Context, e env) int {
	return t.run(ctx, e.out)
}
