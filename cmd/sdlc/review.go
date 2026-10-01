package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Review asks a reviewer to look at a PR: the best-ranked one with budget
// left, once per PR (REVIEWERS.md).
type Review struct {
	PR int `arg:"" help:"The PR's number."`
}

// bot is a review bot sdlc asks: the login its answers arrive under, the
// comment that asks it, and how its out-of-budget answer reads.
type bot struct {
	name, login, ask string
	quota            *regexp.Regexp
}

// bots is every reviewer sdlc asks, best first (REVIEWERS.md, the table).
var bots = []bot{
	{"cubic", "cubic-dev-ai", "@cubic-dev-ai review this PR", regexp.MustCompile(`(?i)reached (its|your) .*review limit`)},
	{"codex", "chatgpt-codex-connector", "@codex review", regexp.MustCompile(`(?i)usage limit`)},
}

// notYet is cubic's placeholder, posted before it has anything to say.
var notYet = regexp.MustCompile(`I have started the AI code review`)

// silence is how long an asked reviewer may take before the PR stops
// waiting for it: an app that cannot see the repo never answers.
const silence = 30 * time.Minute

// prFields is what the engine reads of a PR.
const prFields = "number,title,body,headRefName,statusCheckRollup,reviewDecision,files,comments,reviews"

// say is a comment or a review on a PR.
type say struct {
	Author struct {
		Login string `json:"login"`
	} `json:"author"`
	Body string    `json:"body"`
	At   time.Time `json:"createdAt"`
}

// on is where b stands on p: "" not asked, asked, silent (asked longer ago
// than silence, no answer), reviewed, or refused (its answer says it is out
// of budget).
func (b bot) on(p pr, now time.Time) string {
	state := ""
	for _, c := range p.Comments {
		if strings.TrimSpace(c.Body) == b.ask {
			state = "asked"
			if now.Sub(c.At) > silence {
				state = "silent"
			}
		}
	}
	for _, c := range p.Checks {
		// a clean pass by cubic may leave only its check run
		if state != "" && c.Status == "COMPLETED" && strings.HasPrefix(strings.ToLower(c.Name), b.name) {
			state = "reviewed"
		}
	}
	for _, s := range slices.Concat(p.Comments, p.Reviews) {
		switch {
		case !strings.HasPrefix(s.Author.Login, b.login), notYet.MatchString(s.Body):
		case b.quota.MatchString(s.Body):
			return "refused"
		default:
			state = "reviewed"
		}
	}
	return state
}

// resumeDay is the day a refusal says reviews resume, as cubic writes it:
// "Reviews resume on 23 October 2026".
var resumeDay = regexp.MustCompile(`resume on (\d{1,2} \w+ \d{4})`)

// benchUntil is the day b's bench ends: the day its refusal on p names, or
// 7 days from now when it names none.
func (b bot) benchUntil(p pr, now time.Time) string {
	for _, s := range slices.Concat(p.Comments, p.Reviews) {
		if m := resumeDay.FindStringSubmatch(s.Body); m != nil && strings.HasPrefix(s.Author.Login, b.login) {
			if day, err := time.Parse("2 January 2006", m[1]); err == nil {
				return day.Format(time.DateOnly)
			}
		}
	}
	return now.AddDate(0, 0, 7).Format(time.DateOnly)
}

// isCode is whether a file is code: not markdown and not config, which no
// bot reviews (dk, 2026-09-28).
func isCode(f file) bool {
	return !slices.Contains([]string{".md", ".json", ".yaml", ".yml", ".toml"}, filepath.Ext(f.Path))
}

// route is the review step p needs: the reviewer to ask, or the one it
// waits for, and the reviewers whose answer was out of budget. One reviewer
// per PR: a reviewed PR needs nothing. Otherwise the best-ranked reviewer
// that is not benched, has not refused and has not gone silent is asked, or
// waited for once asked. With none left, p needs no review.
func route(p pr, benched map[string]bool, now time.Time) (ask *bot, wait string, refused []bot) {
	if !slices.ContainsFunc(p.Files, isCode) {
		return nil, "", nil
	}
	for _, b := range bots {
		if b.on(p, now) == "reviewed" {
			return nil, "", nil
		}
	}
	for i, b := range bots {
		switch st := b.on(p, now); {
		case st == "refused":
			refused = append(refused, b)
		case st == "silent", benched[b.name]:
		case st == "asked":
			return nil, b.name, refused
		default:
			return &bots[i], "", refused
		}
	}
	return nil, "", refused
}

// benchFile is the one record of who is out of budget, a line "name<TAB>
// until" each. It is outside the plugin, whose files every update replaces.
func benchFile() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		dir = filepath.Join(os.Getenv("HOME"), ".local", "state")
	}
	return filepath.Join(dir, "sdlc", "benched.tsv")
}

// benched is the reviewers benched past today. No file, no one.
func benched(now time.Time) map[string]bool {
	data, _ := os.ReadFile(benchFile())
	out := map[string]bool{}
	for line := range strings.SplitSeq(string(data), "\n") {
		if name, until, ok := strings.Cut(line, "\t"); ok && until > now.Format(time.DateOnly) {
			out[name] = true
		}
	}
	return out
}

func (r Review) run(ctx context.Context, out io.Writer) error {
	n := strconv.Itoa(r.PR)
	var p pr
	raw, err := command(ctx, "gh", "pr", "view", n, "--json", prFields)
	if err == nil {
		err = decode(raw, &p)
	}
	if err != nil {
		return err
	}
	now := time.Now()
	off := benched(now)
	ask, wait, refused := route(p, off, now)
	var b strings.Builder
	for _, r := range refused {
		if off[r.name] {
			continue
		}
		name, until := r.name, r.benchUntil(p, now)
		if err := os.MkdirAll(filepath.Dir(benchFile()), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(benchFile(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		_, err = f.WriteString(name + "\t" + until + "\n")
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "%s is out of budget: benched until %s in %s\n", name, until, benchFile())
	}
	switch {
	case ask != nil:
		if _, err := command(ctx, "gh", "pr", "comment", n, "--body", ask.ask); err != nil {
			return err
		}
		fmt.Fprintf(&b, "asked %s to review #%s\n", ask.name, n)
	case wait != "":
		fmt.Fprintf(&b, "#%s waits for %s's review\n", n, wait)
	default:
		fmt.Fprintf(&b, "#%s needs no reviewer asked: it is reviewed, it changes no code, or every reviewer is out of budget\n", n)
	}
	return write(out, b.String())
}
