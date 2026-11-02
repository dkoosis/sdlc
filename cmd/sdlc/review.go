package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dkoosis/sdlc"
)

// bot is a review bot, and every fact sdlc holds about it, so adding a bot
// is one value in bots: the login its reviews arrive under, and alias, the
// one its inline comments may carry instead, as Copilot's come from
// "Copilot"; how it is asked (REVIEWERS.md, the table): the PR comment that
// asks it, or, with none, a review request for its login. refuses matches
// the body of a review that is a refusal, not a review; nil when the bot
// refuses only in comments. limit matches its notice that it is out of
// quota, in a comment or a review (benchNotices). commented starts a comment
// that is its review, as codex's "Codex Review:" when it found nothing. page
// is its usage page, where its share shows and its plan, flex capacity or
// credits are bought: quota.tsv's last column, and where a bench note sends
// dk. fee is its monthly fee in dollars (REVIEWERS.md, Paid by): a review
// costs the fee over the reviews it posted that month. monthly is whether
// its quota resets on the 1st (until). read is its quota check
// (checkQuotas), given the bot it reads. mark starts the first line of the
// review of a reviewer the engine runs, which posts from dk's login: it has
// no login of its own and is never asked. free is whether it spends no
// quota, so it counts as under pace until it is benched.
type bot struct {
	name, login, alias, ask string
	refuses, limit          *regexp.Regexp
	commented, page, mark   string
	fee                     float64
	monthly, free           bool
	read                    func(context.Context, bot, time.Time) quota
}

var (
	codex = bot{name: "codex", login: "chatgpt-codex-connector", ask: "@codex review",
		limit:     regexp.MustCompile(`reached your Codex usage limits|Codex usage limit reached`),
		commented: "Codex Review:", page: "https://chatgpt.com/codex/settings/usage", fee: 20, read: codexQuota}
	cubic = bot{name: "cubic", login: "cubic-dev-ai", ask: "@cubic-dev-ai review this PR",
		limit: regexp.MustCompile(`cubic can.t start this review because (you.ve|your workspace has) reached (its|your) .*review limit`),
		page:  "https://www.cubic.dev/settings/billing", fee: 40, read: cubicQuota}
	copilot = bot{name: "copilot", login: "copilot-pull-request-reviewer", alias: "Copilot",
		refuses: regexp.MustCompile(`Copilot was unable to review this pull request because .* quota|Copilot (encountered an error|was unable to review)`),
		limit:   regexp.MustCompile(`Copilot was unable to review this pull request because .* quota`),
		page:    "https://github.com/settings/copilot/features", fee: 10, monthly: true, read: copilotQuota}
	// agy is Gemini through dk's agy login: the engine runs it like claude,
	// but it takes turns in the rotation (agyReview).
	agy = bot{name: "agy", mark: "Review: agy/", free: true, read: agyQuota}
	// pi is Kimi and DeepSeek through dk's pi, the reader of last resort
	// (piStandsIn). It is not in bots, so no rotation line can name it and no
	// quota is read: it reports dollars per call and shows no limit.
	pi = bot{name: "pi", mark: "Review: pi/"}
)

// claude is the reviewer when every bot a PR could go to is benched: the
// engine runs it rather than asks it. sdlc ship reads the PR's diff with a
// fresh claude (Review) on the model the PR's rating names, and posts what
// it finds as one review from dk's login whose first line is claudeMark
// and the model. Its quota is read from its last log, and it is never
// benched. The Claude reviewer posts from dk's login, so its review is told
// from dk's own by its first line (claudeMark), and from anyone else's by
// the login.
var claude = bot{name: "claude", login: "dkoosis", mark: claudeMark, page: "https://claude.ai/settings/usage", read: claudeQuota}

// claudeMark starts the first line of the Claude reviewer's review, and of
// each comment on a line in it: "Review: claude/sonnet".
const claudeMark = "Review: claude/"

// author is who wrote a review or comment from login whose text is body: a
// reviewer the engine runs, from dk's login under its mark; the bot whose
// login or alias it carries, with or without "[bot]", as the REST API gives
// it; else the login, dk's own among them.
func author(login, body string) string {
	if login == claude.login {
		for _, b := range readers() {
			if b.mark != "" && strings.HasPrefix(body, b.mark) {
				return b.name
			}
		}
	}
	login = strings.TrimSuffix(login, "[bot]")
	for _, b := range bots {
		if b.login != "" && login == b.login || b.alias != "" && login == b.alias {
			return b.name
		}
	}
	return login
}

// named is the bot, or claude, named name, and whether there is one.
func named(name string) (bot, bool) {
	all := readers()
	if i := slices.IndexFunc(all, func(b bot) bool { return b.name == name }); i >= 0 {
		return all[i], true
	}
	return bot{}, false
}

// fee is the monthly fee of the bot named name, 0 for none or unpaid.
func fee(name string) float64 {
	b, _ := named(name)
	return b.fee
}

// page is the usage page of the reviewer named name, or "" for none.
func page(name string) string {
	b, _ := named(name)
	return b.page
}

// everyone is every reviewer sdlc reads the quota of: the bots and claude.
func everyone() []bot {
	return append(slices.Clip(bots), claude)
}

// readers is everyone who can leave a review: everyone, and pi.
func readers() []bot {
	return append(everyone(), pi)
}

// resumes is the date a notice says reviews resume on, as cubic's does.
var resumes = regexp.MustCompile(`[Rr]esume on (\d{1,2} [A-Z][a-z]+ \d{4})`)

// until is the day b, whose limit notice body was posted at at, may review
// again: the day the notice names, or with none, the 1st of next month for
// a bot whose quota resets then (monthly), and a week on for any other,
// codex's window being weekly.
func (b bot) until(body string, at time.Time) string {
	if m := resumes.FindStringSubmatch(body); m != nil {
		if d, err := time.Parse("2 January 2006", m[1]); err == nil {
			return d.Format(time.DateOnly)
		}
	}
	if b.monthly {
		return time.Date(at.Year(), at.Month()+1, 1, 0, 0, 0, 0, at.Location()).Format(time.DateOnly)
	}
	return at.AddDate(0, 0, 7).Format(time.DateOnly)
}

// askArgs is the gh command that asks b to review PR n.
func (b bot) askArgs(n string) []string {
	if b.ask == "" {
		return []string{"pr", "edit", n, "--add-reviewer", "@" + b.name}
	}
	return []string{"pr", "comment", n, "--body", b.ask}
}

// asked is whether b has been asked to review p: its ask comment is on p,
// or b is a requested reviewer, or it has answered with a review event, as
// a refusal is one and GitHub drops the request once it answers. A reviewer
// the engine runs is never asked.
func (b bot) asked(p pr) bool {
	if b.mark != "" {
		return false
	}
	if b.ask != "" {
		ok, _ := askedAt(p, b)
		return ok
	}
	return slices.ContainsFunc(p.ReviewRequests, func(r struct {
		Login string `json:"login"`
	}) bool {
		return r.Login == b.login
	}) ||
		slices.ContainsFunc(p.Reviews, func(r say) bool { return r.Author.Login == b.login })
}

// The routing table: who reviews a change, by the lines of code it
// changes. Bot review is scarce and costly, and rating exists only to spend
// it where it pays: over large lines, or any deleted test line, goes to a
// bot under pace (reviewer); under small lines, to no one, as green CI is
// enough; between, to the pre-push review alone. snipe's score is in the
// reason, as --outcomes records it, but no level turns on it.
//
// 2026-10-27, PRs #331-#390: code lines predicted pre-push findings at
// Spearman +0.45 and rework at +0.23, snipe's score at +0.33 and +0.20, and
// no PR scored 0.50. Under 25 lines, 0 of 27 reworked, 0.37 findings a PR;
// 25 to 100, 3 of 16, 1.4 findings, bots adding 0.21; over 100, 3 of 9,
// 2.6 findings, bots adding 1.1 (dk, "ship line routing").
const (
	small = 25
	large = 100
)

// bots is every review bot whose reviews and notices sdlc reads.
var bots = []bot{cubic, codex, copilot, agy}

// rotation is the bots that take turns on the PRs that get one, in order:
// those rotationFile names, read once as sdlc starts.
var rotation = readRotation()

// agyBarred is whether rotationFile names agy in a client repo, which leaves
// it out of the rotation: its turn passes on, with no bench, and its other
// reads say why they did not run.
var agyBarred bool

// rotationFile names the bots in the rotation, one a line, in turn order,
// so dk turns a bot on or off with no build. No file, or none named, is no
// bot: they spent paid quota on findings that gave no value (dk,
// 2026-10-21).
func rotationFile() string {
	return filepath.Join(stateDir(), "rotation")
}

// readRotation is the bots rotationFile names, in its order, each once,
// so no bot takes more turns than another; a line that names no bot is
// skipped, and so is agy in a client repo (agyBarred).
func readRotation() []bot {
	data, _ := os.ReadFile(rotationFile())
	var out []bot
	for line := range strings.Lines(string(data)) {
		name := strings.TrimSpace(line)
		if name == agy.name && clientRepo(context.Background()) {
			agyBarred = true
			continue
		}
		if i := slices.IndexFunc(bots, func(b bot) bool { return b.name == name }); i >= 0 && !slices.ContainsFunc(out, func(b bot) bool { return b.name == name }) {
			out = append(out, bots[i])
		}
	}
	return out
}

// inRotation is whether the rotation names b, which turns b off with no build.
func inRotation(b bot) bool {
	return slices.ContainsFunc(rotation, func(o bot) bool { return o.name == b.name })
}

// say is a comment or a review on a PR. At is when it was posted: gh
// names it createdAt on a comment and submittedAt on a review.
type say struct {
	Author struct {
		Login string `json:"login"`
	} `json:"author"`
	Body string    `json:"body"`
	At   time.Time `json:"createdAt"`
}

func (s *say) UnmarshalJSON(data []byte) error {
	type plain say
	var r struct {
		plain
		Submitted time.Time `json:"submittedAt"`
	}
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}
	*s = say(r.plain)
	if s.At.IsZero() {
		s.At = r.Submitted
	}
	return nil
}

// codeLines is the lines p adds and removes in code.
func (p pr) codeLines() int {
	n := 0
	for _, f := range p.Files {
		if code(f.Path) {
			n += f.Additions + f.Deletions
		}
	}
	return n
}

// testLines is the lines p adds and removes in tests (test).
func (p pr) testLines() int {
	n := 0
	for _, f := range p.Files {
		if test(f.Path) {
			n += f.Additions + f.Deletions
		}
	}
	return n
}

// cutsTests is whether p deletes lines from a test (test). CI passes more
// easily with fewer tests, so a deletion buys a second reader (sdlc-4w6.6).
func (p pr) cutsTests() bool {
	return slices.ContainsFunc(p.Files, func(f file) bool { return test(f.Path) && f.Deletions > 0 })
}

// weight is the facts p is routed on, in words: the reason on the PR, or
// the one rate gives when the PR carries none.
func (p pr) weight() string {
	if _, why, ok := strings.Cut(p.Rating, ": "); ok {
		return why
	}
	lines := " and it changes " + strconv.Itoa(p.codeLines()) + " lines of code"
	if p.cutsTests() {
		lines += ", and it deletes test lines"
	}
	if p.Score == nil {
		return "snipe could not score it (" + p.Unscored + ")" + lines
	}
	return fmt.Sprintf("snipe scores it %.2f", *p.Score) + lines
}

// rate is p's review level and why: high when it touches dkReviews; none
// with no code, or under small lines; medium over large lines; low between.
// A PR that deletes test lines is medium unless it is high. A rule change
// rates nothing: dk reads it after the merge, in the banner (rulesSince),
// so the reason only names it (dk, 2026-10-27, nug ba577394cffc). A high PR
// for dk that changes code names its score too, so --outcomes can set every
// score against later fixes.
func rate(p pr) (level, why string) {
	lines, cuts := p.codeLines(), p.cutsTests()
	var what string
	for _, f := range p.Files {
		for _, n := range dkReviews {
			if f.Path == moduleMap && p.Leaf {
				continue
			}
			if f.Path == n || strings.HasSuffix(n, "/") && strings.HasPrefix(f.Path, n) {
				what = f.Path
			}
		}
	}
	if what != "" {
		if p.Rating != "" {
			return "high", p.weight() // the rating's own words
		}
		tail := ", which only dk reviews"
		if lines > 0 || cuts {
			tail += "; " + p.weight()
		}
		return "high", "it changes " + shortPath(what, statusLen-len([]rune("high: it changes "+tail))) + tail
	}
	level = "low"
	switch {
	case cuts || lines > large:
		level = "medium"
	case lines < small:
		level = "none"
	}
	if p.Rules != "" && p.Rating == "" {
		return level, "it changes " + p.Rules + "; " + p.weight()
	}
	return level, p.weight()
}

// shortPath is path in at most n runes, its start cut to "…" when it is
// longer, so a long path leaves room for the score after it.
func shortPath(path string, n int) string {
	r := []rune(path)
	if len(r) <= n || n < 1 {
		return path
	}
	return "…" + string(r[len(r)-n+1:])
}

// statusLen is the most runes GitHub keeps of a commit status's text.
const statusLen = 140

// ratingStatus is the commit status that holds a PR's rating: its text is
// "<level>: <why>", on the PR's head commit, where gh pr checks shows it.
const ratingStatus = "sdlc/review"

// rating is p with the rating its head commit carries, read and never
// written: the banner reads PRs this way. A head with none is routed on
// rate alone, with no score; merge and the sweep rate it (rated) first.
// The error is gh's, when the head is rated but the read failed.
func rating(ctx context.Context, p pr) (pr, error) {
	if !slices.ContainsFunc(p.Checks, func(c check) bool { return c.Context == ratingStatus }) {
		p.Unscored = "its head is not rated yet; sdlc merge rates it"
		return p, nil
	}
	gh, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	var err error
	p.Rating, err = command(gh, "gh", "api", "repos/{owner}/{repo}/commits/"+p.Head+"/statuses", "--jq", `first(.[]|select(.context=="`+ratingStatus+`")).description`)
	return p, err
}

// rated is p with the rating its head commit carries. A head with none is
// rated now and the rating written there, so a push is rated again and an
// old rating cannot stay current. If GitHub does not take it, p is routed
// on rate alone.
func rated(ctx context.Context, p pr) pr {
	if p, _ = rating(ctx, p); p.Rating != "" {
		return p
	}
	p.Score, p.Unscored = score(ctx, "origin/main", "origin/"+p.Branch)
	p.Rules, p.Leaf = rules(ctx, "origin/main", "origin/"+p.Branch)
	gh, cancel := context.WithTimeout(ctx, 2*sourceWait)
	defer cancel()
	level, why := rate(p)
	text := []rune(level + ": " + why)
	text = text[:min(len(text), statusLen)]
	if _, err := command(gh, "gh", "api", "repos/{owner}/{repo}/statuses/"+p.Head, "-f", "state=success", "-f", "context="+ratingStatus, "-f", "description="+string(text)); err == nil {
		p.Rating = string(text)
	}
	return p
}

// level is p's review level, from the rating on the PR, or from rate when
// it carries none.
func (p pr) level() string {
	level, _, ok := strings.Cut(p.Rating, ": ")
	if !ok {
		level, _ = rate(p)
	}
	return level
}

// reviewer is the bot that reviews p: no one at none. At high and medium
// a bot asked keeps the PR, until it is benched; else the PR number's turn
// among the bots under pace (headroom) or with no quota to spend (free), so
// PR n takes the (n mod their count)th, as prepaid quota is spent, not saved (dk, 2026-10-25). At high,
// when none is under pace, the same turn among the bots not benched, so a
// bot ahead of pace reviews only where it matters most (dk, 2026-10-27),
// or the Claude reviewer when none is free, so no PR waits on a bench. Otherwise, at low
// and medium, no one when sdlc ship's pre-push review ran (prePushed), as it
// stands as the review (R35), else the Claude reviewer. One reviewer per
// PR. dk reviews a high PR after its bot; a high PR that changes no code
// gets no bot.
func reviewer(p pr, benched map[string]bool) string {
	level := p.level()
	if level == "none" || level == "high" && p.codeLines() == 0 && !p.cutsTests() {
		return ""
	}
	pick := func(ok func(bot) bool) []bot {
		var out []bot
		for _, b := range rotation {
			if !benched[b.name] && ok(b) {
				out = append(out, b)
			}
		}
		return out
	}
	if level == "high" || level == "medium" {
		if i := slices.IndexFunc(rotation, func(b bot) bool { return b.asked(p) && !benched[b.name] }); i >= 0 {
			return rotation[i].name
		}
		room := headroom(time.Now())
		if roomy := pick(func(b bot) bool { return b.free || room[b.name] }); len(roomy) > 0 {
			return roomy[p.Number%len(roomy)].name
		}
	}
	if level == "high" {
		if free := pick(func(bot) bool { return true }); len(free) > 0 {
			return free[p.Number%len(free)].name
		}
		return claude.name
	}
	if prePushed(p) {
		return ""
	}
	return claude.name
}

// prePushed is whether p's body has the line a pre-push review that ran
// writes (prePush, Ship.review). A PR opened by hand has none, nor does
// one whose review did not run.
func prePushed(p pr) bool {
	return prePush.MatchString(p.Body)
}

// awaits is the bot p still needs a review from, and whether it has been
// asked. A review is a review object from the bot's login that is not a
// refusal, or codex's comment that it found nothing, which starts "Codex
// Review:"; its other comments are not read. One reviewer per PR: once any
// bot has reviewed, p awaits no one. A bot asked and not yet overdue is
// waited on, so a bench made elsewhere does not ask a second. Each bot
// silent on p past overdue is passed over for the next in turn among those
// not benched, whatever it said there, and with none left p awaits the
// Claude reviewer (reviewer), which is never asked.
func awaits(p pr, benched map[string]bool, now time.Time) (b bot, asked, ok bool) {
	if reviewedBy(p) != "" || reviewer(p, nil) == "" {
		return bot{}, false, false
	}
	skip := map[string]bool{}
	maps.Copy(skip, benched)
	for _, s := range silences(p, now) {
		skip[s.name] = true
	}
	for _, b := range bots {
		if dated, _ := askedAt(p, b); dated && !skip[b.name] {
			return b, true, true
		}
	}
	name := reviewer(p, skip)
	switch name {
	case "": // a medium PR whose bot fell silent, with none other under pace: its pre-push review stands
		return bot{}, false, false
	case claude.name:
		return claude, false, true
	}
	i := slices.IndexFunc(bots, func(b bot) bool { return b.name == name })
	return bots[i], bots[i].asked(p), true
}

// silences is a bench for each bot asked to review p over
// overdue ago that has not, whatever it said there: a reply sdlc cannot
// read as a review is no review, so a new wording is not waited on for
// good. Each lasts silentBench past overdue, counted from the ask, so
// reading the PR again does not stretch it, and only an ask under a day old
// benches, so an old PR still open does not bench its bots again; its why
// names the PR and quotes what the bot last said there.
func silences(p pr, now time.Time) []bench {
	if reviewedBy(p) != "" {
		return nil
	}
	var out []bench
	for _, b := range bots {
		dated, at := askedAt(p, b)
		if since := now.Sub(at); !dated || since < overdue || since >= 24*time.Hour {
			continue
		}
		why := "has not reviewed " + p.name() + " since it was asked on " + at.Local().Format("Jan 2 at 15:04")
		var last *say
		for _, c := range slices.Concat(p.Comments, p.Reviews) {
			if c.Author.Login == b.login && !c.At.Before(at) && (last == nil || !c.At.Before(last.At)) {
				last = &c
			}
		}
		if last != nil {
			why += fmt.Sprintf("; it said %q", firstLine(uncommented(last.Body), 100))
		}
		out = append(out, bench{name: b.name, until: at.Add(overdue + silentFor).Local().Format(benchStamp), why: why, kind: silentBench})
	}
	return out
}

// silentFor is how long a bot silent past overdue stays benched (dk,
// 2026-10-25: a hung run is not a day's outage).
const silentFor = 4 * time.Hour

// The kinds of bench, what sdlc does with one turns on: a bot's own limit
// notice (benchNotices), its silence on a PR (silences), its vendor's
// quota check, or an unpaid plan the check found (checkQuotas).
const (
	limitBench  = "limit"
	silentBench = "silent"
	quotaBench  = "quota"
	unpaidBench = "unpaid"
)

// oldKind is the kind of a bench written before benchFile had one, by its
// why as sdlc read it then.
func oldKind(name, why string) string {
	switch {
	case strings.HasPrefix(why, "has not reviewed "):
		return silentBench
	case page(name) != "" && strings.Contains(why, page(name)):
		return unpaidBench
	}
	return limitBench
}

// benchStamp is how a bench's end is written when it is a time, not a day:
// local, so it sorts with a day, which is that day's start, and with now
// written the same way.
const benchStamp = "2006-01-02 15:04"

// benchSilences writes silences' benches for p that hold past today and
// is those it wrote, as benchNotices does for limit notices.
func benchSilences(p pr, now time.Time) []bench {
	var out []bench
	for _, n := range silences(p, now) {
		if n.until > now.Local().Format(benchStamp) && writeBench(n) {
			out = append(out, n)
		}
	}
	return out
}

// askedAt is whether bot b has been asked to review p, and when it was last
// asked: by its comment, a new ask starting its wait anew, or for a bot asked
// by review request, by the request's time (requested), when it was read.
func askedAt(p pr, b bot) (bool, time.Time) {
	if b.mark != "" {
		return false, time.Time{}
	}
	if b.ask == "" {
		return !p.Requested.IsZero(), p.Requested
	}
	for _, c := range slices.Backward(p.Comments) {
		if strings.TrimSpace(c.Body) == b.ask {
			return true, c.At
		}
	}
	return false, time.Time{}
}

// requestedQuery is the times PR $n's reviews were requested, and from whom.
const requestedQuery = `query($owner: String!, $repo: String!, $n: Int!) {
  repository(owner: $owner, name: $repo) { pullRequest(number: $n) {
    timelineItems(itemTypes: [REVIEW_REQUESTED_EVENT], last: 50) { nodes { ... on ReviewRequestedEvent { createdAt requestedReviewer { ... on Bot { login } } } } }
  } }
}`

// requested is p with the time a bot asked by review request, as Copilot
// is, was last requested on it, read from its timeline when it has been
// asked and no bot has reviewed. When gh cannot say, p is unchanged, and
// the bot is waited on.
func requested(ctx context.Context, p pr) pr {
	i := slices.IndexFunc(bots, func(b bot) bool { return b.ask == "" && b.asked(p) })
	if i < 0 || reviewedBy(p) != "" {
		return p
	}
	gh, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	raw, _ := command(gh, "gh", "api", "graphql", "-F", "owner={owner}", "-F", "repo={repo}", "-F", "n="+strconv.Itoa(p.Number), "-f", "query="+requestedQuery,
		"--jq", `[.data.repository.pullRequest.timelineItems.nodes[]|select(.requestedReviewer.login=="`+bots[i].login+`")]|last|.createdAt // ""`)
	if at, err := time.Parse(time.RFC3339, raw); err == nil {
		p.Requested = at
	}
	return p
}

// rateRequested is p rated by rate, with when Copilot was asked
// (requested): the two reads are independent, so they run together.
func rateRequested(ctx context.Context, p pr, rate func(context.Context, pr) pr) pr {
	at := make(chan time.Time, 1)
	go func() { at <- requested(ctx, p).Requested }()
	r := rate(ctx, p) // p itself is not written while requested reads it
	r.Requested = <-at
	return r
}

// reviewedBy is the bot that has reviewed p, or "" when none has.
func reviewedBy(p pr) string {
	name, _ := reviewOn(p)
	return name
}

// reviewOn is the bot that has reviewed p and its review, or "" when none
// has. The Claude reviewer is named by its review's first line
// (claudeMark), never by the login, which is dk's: a review from dk's login
// without it is dk's.
func reviewOn(p pr) (string, say) {
	for _, r := range p.Reviews {
		if b, ok := named(author(r.Author.Login, r.Body)); ok && (b.refuses == nil || !b.refuses.MatchString(r.Body)) {
			return b.name, r
		}
	}
	for _, c := range p.Comments {
		if b, ok := named(author(c.Author.Login, c.Body)); ok && b.commented != "" && strings.HasPrefix(uncommented(c.Body), b.commented) {
			return b.name, c
		}
	}
	return "", say{}
}

// uncommented is body without its leading HTML comments, such as the
// receipt marker Codex puts before its review.
func uncommented(body string) string {
	for {
		body = strings.TrimSpace(body)
		rest, ok := strings.CutPrefix(body, "<!--")
		if !ok {
			return body
		}
		_, after, closed := strings.Cut(rest, "-->")
		if !closed {
			return body
		}
		body = after
	}
}

// dkWhy is why a PR rated high waits for dk, and which bot has reviewed it,
// or that none does, as it changes no code.
func dkWhy(p pr) string {
	_, why := rate(p)
	if name := reviewedBy(p); name != "" {
		why += "; " + name + " has reviewed it"
	} else {
		why += "; no bot reviews it, as it changes no code"
	}
	return "rated high: " + why
}

// score is snipe's 0-1 risk score for the diff of head against base, or
// nil and why snipe could not give one: no index, no changed Go files, the
// branch not fetched, or snipe not installed. The index is refreshed first:
// snipe heals a stale one only for small changes, and gives no score on the
// rest. A full rebuild takes longer than sourceWait, so the refresh has indexWait.
func score(ctx context.Context, base, head string) (*float64, string) {
	index, cancel := context.WithTimeout(ctx, indexWait)
	defer cancel()
	if _, err := command(index, "snipe", "index", "--embed-mode=off"); err != nil {
		if index.Err() != nil {
			return nil, "snipe index: no answer in " + indexWait.String()
		}
		return nil, "snipe index: " + why(index, err)
	}
	ctx, cancel = context.WithTimeout(ctx, sourceWait)
	defer cancel()
	base, err := command(ctx, "git", "merge-base", base, head)
	if err != nil {
		return nil, head + " is not fetched"
	}
	raw, err := command(ctx, "snipe", "risk", base, head, "--format=json")
	if err != nil {
		return nil, "snipe risk: " + why(ctx, err)
	}
	return risk(raw)
}

// rules is the rules the diff of head against base changes, which the
// rating's reason names: "R9 and R11 in SPEC.md", "a rule in AGENTS.md",
// or "" when it changes none or the branch is not fetched. They rate
// nothing (rate): dk reads them after the merge, in the banner. leaf is whether its edit to the
// module map only adds leaf entries (leavesOnly).
func rules(ctx context.Context, base, head string) (what string, leaf bool) {
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	base, err := command(ctx, "git", "merge-base", base, head)
	if err != nil {
		return "", false
	}
	diff, _ := command(ctx, "git", "diff", "-U0", "--no-renames", base, head, "--", ":/SPEC.md", ":/AGENTS.md", ":/"+moduleMap)
	return rulesIn(diff), leavesOnly(diff)
}

// moduleMap is the file that holds a repo's walls (dkReviews, pr.go).
const moduleMap = "docs/module-map.yaml"

// leavesOnly is whether a -U0 diff changes the module map only by adding
// entries that may import none of the repo's packages: it removes no line,
// and each added entry says "mayImport: []". A new leaf moves no wall, so
// it is rated like the code beside it (mn-eo54.7).
func leavesOnly(diff string) bool {
	var file string
	entries, leaves := 0, 0
	for line := range strings.Lines(diff) {
		switch {
		case strings.HasPrefix(line, "--- a/"):
			file = strings.TrimSpace(strings.TrimPrefix(line, "--- a/"))
		case strings.HasPrefix(line, "+++ b/"):
			file = strings.TrimSpace(strings.TrimPrefix(line, "+++ b/"))
		case strings.HasPrefix(line, "---"), strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "@@"), file != moduleMap:
		case !strings.HasPrefix(line, "+"):
			return false
		default:
			field := strings.TrimSpace(line[1:])
			switch {
			case field == "":
			case strings.HasPrefix(line, "+  - path:"):
				entries++
			case field == "mayImport: []":
				leaves++
			case !strings.HasPrefix(line, "+    ") || strings.HasPrefix(field, "mayImport:"):
				return false
			}
		}
	}
	return entries > 0 && entries == leaves
}

// ruleLine is a numbered rule or question in SPEC.md, added or removed.
var ruleLine = regexp.MustCompile(`^[+-]\*\*([RQ]\d+)\.`)

// ruleEdit is a rule line a -U0 diff adds or removes: its file, the line
// with its sign, and at, its line number in the file it is in: the new
// file for an added line, the old one for a removed line.
type ruleEdit struct {
	file, line string
	at         int
}

// ruleEdits is each rule line a -U0 diff of SPEC.md and AGENTS.md adds or
// removes, in order: SPEC.md's numbered rules and questions and its bullets,
// and AGENTS.md's bullets. A deleted file's lines count under its old path:
// "+++ /dev/null" names none.
func ruleEdits(diff string) []ruleEdit {
	var file string
	var edits []ruleEdit
	old, at := 0, 0
	for line := range strings.Lines(diff) {
		switch {
		case strings.HasPrefix(line, "--- a/"):
			file = strings.TrimSpace(strings.TrimPrefix(line, "--- a/"))
		case strings.HasPrefix(line, "+++ b/"):
			file = strings.TrimSpace(strings.TrimPrefix(line, "+++ b/"))
		case strings.HasPrefix(line, "@@"):
			// "@@ -a,b +c,d @@": the hunk's removed lines start at a, its added at c
			var minus, plus string
			_, _ = fmt.Sscanf(line, "@@ -%s +%s", &minus, &plus)
			minus, _, _ = strings.Cut(minus, ",")
			plus, _, _ = strings.Cut(plus, ",")
			old, _ = strconv.Atoi(minus)
			at, _ = strconv.Atoi(plus)
		case strings.HasPrefix(line, "---"), strings.HasPrefix(line, "+++"):
		case file == "SPEC.md" && ruleLine.MatchString(line),
			(file == "SPEC.md" || file == "AGENTS.md") && (strings.HasPrefix(line, "+- ") || strings.HasPrefix(line, "-- ")):
			n := at
			if line[0] == '-' {
				n = old
			}
			edits = append(edits, ruleEdit{file, strings.TrimRight(line, "\n"), n})
		}
		switch {
		case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
		case strings.HasPrefix(line, "+"):
			at++
		case strings.HasPrefix(line, "-"):
			old++
		}
	}
	return edits
}

// rulesIn is the rules a -U0 diff of SPEC.md and AGENTS.md changes
// (ruleEdits): SPEC.md's numbered rules and questions, named, and its
// bullets, which a -U0 diff cannot tie to their rule, as one; AGENTS.md's
// bullets, as one rule.
func rulesIn(diff string) string {
	var named []string
	agents, spec := false, false
	for _, e := range ruleEdits(diff) {
		switch m := ruleLine.FindStringSubmatch(e.line); {
		case e.file == "AGENTS.md":
			agents = true
		case m != nil:
			if !slices.Contains(named, m[1]) {
				named = append(named, m[1])
			}
		default:
			spec = true
		}
	}
	var what []string
	if len(named) > 0 {
		what = append(what, list(named)+" in SPEC.md")
	} else if spec {
		what = append(what, "a rule in SPEC.md")
	}
	if agents {
		what = append(what, "a rule in AGENTS.md")
	}
	return strings.Join(what, " and ")
}

// ruleChange is a rule changed on main, as the banner lists it: what it
// is ("R16 in SPEC.md", or the file of a bullet no rule holds), the PRs
// that changed it, and its first line now, or "removed".
type ruleChange struct {
	what string
	prs  []string
	text string
}

// prNumber is the "(#396)" a squash merge's subject ends with.
var prNumber = regexp.MustCompile(`\(#(\d+)\)$`)

// rulesSince is each rule changed on main since the commit seen, read
// from main's commits to SPEC.md and AGENTS.md, oldest first, so a rule's
// line is its latest and each PR that changed it is named. A SPEC.md
// bullet is tied to the rule above it in the file as that commit left it.
// A seen commit the repo lacks lists none; any other failed read is an
// error, so the caller keeps seen and the rules are shown next time.
func rulesSince(ctx context.Context, seen, main string) ([]ruleChange, error) {
	ctx, cancel := context.WithTimeout(ctx, sourceWait)
	defer cancel()
	out, err := command(ctx, "git", "log", "--reverse", "--no-merges", "-p", "-U0", "--no-renames", "--format=%x00%H%x09%s", seen+".."+main, "--", ":/SPEC.md", ":/AGENTS.md") // from the root, wherever the session is
	if err != nil {
		if _, known := command(ctx, "git", "cat-file", "-e", seen+"^{commit}"); known != nil && ctx.Err() == nil {
			return nil, nil // a seen commit this repo lacks: start again from main
		}
		return nil, err
	}
	var changes []*ruleChange
	byKey := map[string]*ruleChange{}
	note := func(key, what, pr, text string) {
		c := byKey[key]
		if c == nil {
			c = &ruleChange{what: what}
			byKey[key] = c
			changes = append(changes, c)
		}
		if pr != "" && !slices.Contains(c.prs, pr) {
			c.prs = append(c.prs, pr)
		}
		c.text = text
	}
	for commit := range strings.SplitSeq(out, "\x00") {
		head, diff, _ := strings.Cut(commit, "\n")
		sha, subject, _ := strings.Cut(head, "\t")
		if sha == "" {
			continue
		}
		pr := ""
		if m := prNumber.FindStringSubmatch(subject); m != nil {
			pr = "#" + m[1]
		}
		// SPEC.md as this commit left it, and before it, read once a bullet
		// needs them; a file the commit added or deleted reads as empty
		var before, after []string
		read := func(rev string) ([]string, error) {
			file, err := command(ctx, "git", "show", rev+":SPEC.md")
			if ctx.Err() != nil {
				return nil, err
			}
			return strings.Split(file, "\n"), nil
		}
		edits := ruleEdits(diff)
		// removals first, so a rule rewritten in place ends with its new line
		slices.SortStableFunc(edits, func(a, b ruleEdit) int { return cmp.Compare(b.line[0], a.line[0]) })
		for _, e := range edits {
			gone, body := e.line[0] == '-', strings.TrimSpace(e.line[1:])
			if m := ruleLine.FindStringSubmatch(e.line); m != nil {
				text := strings.TrimSpace(strings.TrimPrefix(body, "**"+m[1]+".**"))
				if gone {
					text = "removed"
				}
				note(m[1], m[1]+" in SPEC.md", pr, text)
				continue
			}
			if e.file == "SPEC.md" {
				var err error
				if after == nil {
					after, err = read(sha)
				}
				if before == nil && err == nil {
					before, err = read(sha + "^")
				}
				if err != nil {
					return nil, err
				}
				// a removed bullet's rule is the one above it before; its
				// line is the rule's now, or "removed"
				in := after
				if gone {
					in = before
				}
				if name := ruleAbove(in, e.at); name != "" {
					note(name, name+" in SPEC.md", pr, ruleFirst(after, name))
					continue
				}
			}
			text := strings.TrimPrefix(body, "- ")
			if gone {
				text = "removed: " + text // a rewrite shows as its old line removed and its new one
			}
			note(e.file+":"+text, e.file, pr, text)
		}
	}
	var list []ruleChange
	for _, c := range changes {
		list = append(list, *c)
	}
	return list, nil
}

// ruleFirst is the first line of SPEC.md's rule name, without its number,
// or "removed" when spec has none.
func ruleFirst(spec []string, name string) string {
	for _, line := range spec {
		if first, ok := strings.CutPrefix(line, "**"+name+".**"); ok {
			return strings.TrimSpace(first)
		}
	}
	return "removed"
}

// ruleAbove is the numbered rule a SPEC.md line at (1-based) sits under;
// "" when a heading comes first.
func ruleAbove(spec []string, at int) string {
	for i := min(at, len(spec)) - 1; i >= 0; i-- {
		line := spec[i]
		if strings.HasPrefix(line, "#") {
			return ""
		}
		if m := ruleLine.FindStringSubmatch("+" + line); m != nil {
			return m[1]
		}
	}
	return ""
}

// rulesSeenFile holds, for each repo, the main commit whose rules dk last
// saw in the banner: a line "<git common dir><TAB><sha>" each.
func rulesSeenFile() string {
	return filepath.Join(stateDir(), "rules.seen")
}

// rulesSeen is the main commit dk last saw in repo's banner, or "".
func rulesSeen(repo string) string {
	for _, f := range readLines(rulesSeenFile()) {
		if len(f) == 2 && f[0] == repo {
			return f[1]
		}
	}
	return ""
}

// markRulesSeen records sha as the main commit dk last saw in repo's banner.
func markRulesSeen(repo, sha string) error {
	lines := slices.DeleteFunc(readLines(rulesSeenFile()), func(f []string) bool { return f[0] == repo })
	return writeLines(rulesSeenFile(), append(lines, []string{repo, sha}))
}

// list is names as prose: "R9", "R9 and R11", "R9, R11 and R14".
func list(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// indexWait is how long snipe may take to refresh its index before a PR
// goes unscored. Only merge, ship and the sweep score; the banner reads the
// rating, so this wait never holds it up.
const indexWait = 60 * time.Second

// risk reads snipe risk's JSON (snipe's docs/contracts/risk-json.md): the
// score, or nil and snipe's note when it is degraded.
func risk(raw string) (*float64, string) {
	var reply struct {
		Results []struct {
			Score    *float64 `json:"score"`
			Degraded bool     `json:"degraded"`
			Note     string   `json:"note"`
		} `json:"results"`
	}
	if err := decode(raw, &reply); err != nil || len(reply.Results) == 0 {
		return nil, "snipe risk gave no result"
	}
	r := reply.Results[0]
	if r.Degraded || r.Score == nil {
		return nil, r.Note
	}
	return r.Score, ""
}

// benchFile is the record of who is out of budget, a line
// "name<TAB>until<TAB>why<TAB>kind" each, written by sdlc when a bot says so
// (benchNotices); a line without why or kind still reads (oldKind). It is outside the plugin,
// whose files every update replaces.
func benchFile() string {
	return filepath.Join(stateDir(), "benched.tsv")
}

// stateDir is where sdlc keeps its state: the bench, the quotas, the logs.
func stateDir() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		dir = filepath.Join(os.Getenv("HOME"), ".local", "state")
	}
	return filepath.Join(dir, "sdlc")
}

// overdue is how long a bot may take to review once asked before sdlc
// benches it (silences). Codex and cubic answer in minutes (dk,
// 2026-10-25: #339 waited on a run that hung).
const overdue = 20 * time.Minute

// reviewNotes is what the banner says about the bots, so a bot that stops
// reviewing is seen the same day and not weeks later: each bot benched
// (benchFile), by its vendor, its limit notice or its silence on one of
// prs, and each bot whose quota check broke (quotaFile). It benches each
// silence on prs first, so the next step and every PR shipped after it
// route around the bot.
//
// Each note is on the first banner that sees its cause, the bot and its
// why, and not after. ack writes seenFile, the causes that still hold, once
// the banner holds them, so one that ends and comes back is shown again;
// it keeps every silence shown, as its why names its ask, so a banner in
// another repo, or one that could not read the PRs, does not show it
// again. A note hidden, behind the short banner's (+N more), is not seen
// and is shown again. forget drops a bot's causes when sdlc benches it anew
// between banners.
func reviewNotes(prs []pr, now time.Time) (notes []string, ack func(hidden []string)) {
	var seen, causes []cause
	for _, f := range readLines(seenFile()) {
		c := cause{name: f[0]}
		if len(f) > 1 {
			c.why = f[1]
		}
		c.kind = oldKind(c.name, c.why)
		if len(f) > 2 {
			c.kind = f[2]
		}
		seen = append(seen, c)
	}
	shown := map[cause]string{} // each new cause's line
	note := func(c cause, line string) {
		causes = append(causes, c)
		if !slices.ContainsFunc(seen, c.is) {
			notes = append(notes, line)
			shown[c] = line
		}
	}
	for _, p := range prs {
		benchSilences(p, now)
	}
	held := benches(now)
	for _, p := range prs {
		for _, s := range silences(p, now) {
			// a bot asked anew the same day holds its first bench; the note
			// names the last ask
			if i := slices.IndexFunc(held, func(h bench) bool {
				return h.name == s.name && h.until == s.until && h.kind == silentBench
			}); i >= 0 {
				held[i] = s
			}
		}
	}
	for _, b := range held {
		line := b.String() + ": it resumes then, or sooner with flex capacity or credits on its plan at " + page(b.name)
		switch {
		case len(rotation) == 0:
			line = b.String() + ": sdlc asks no bot"
		case b.name == pi.name: // not in the rotation: no next bot follows it
			line = b.String() + ": sdlc has no stand-in reviewer until then"
		case b.kind == silentBench || page(b.name) == "":
			line = b.String() + ": sdlc asks the next bot in turn until then"
		case b.kind == unpaidBench:
			line = b.String() // its why says what to do
		}
		note(cause{b.name, cmp.Or(b.why, b.until), b.kind}, line)
	}
	for _, q := range readQuotas() {
		if len(rotation) > 0 && q.state == "unknown" {
			note(cause{q.name, q.why, "unknown"}, q.name+"'s quota check broke ("+q.why+"): sdlc still asks it, and a limit notice in its reply on a PR still benches it")
		}
	}
	for _, c := range seen {
		if c.kind == silentBench && !slices.ContainsFunc(causes, c.is) {
			causes = append(causes, c)
		}
	}
	return notes, func(hidden []string) {
		writeSeen(slices.DeleteFunc(causes, func(c cause) bool {
			line, ok := shown[c]
			return ok && slices.Contains(hidden, line)
		}))
	}
}

// cause is why the banner notes a bot: its bench's or broken check's why,
// and the bench's kind, or "unknown" for a check.
type cause struct{ name, why, kind string }

// is whether c and d are the same cause: a cause seen before it had a kind
// is the same.
func (c cause) is(d cause) bool { return c.name == d.name && c.why == d.why }

// seenFile is the causes the banner has shown, a line
// "name<TAB>why<TAB>kind" each, beside benchFile; a line without kind still
// reads (oldKind).
func seenFile() string {
	return filepath.Join(stateDir(), "seen.tsv")
}

// writeSeen puts causes in seenFile, or removes it when there are none.
func writeSeen(causes []cause) {
	var lines [][]string
	for _, c := range causes {
		lines = append(lines, []string{c.name, c.why, c.kind})
	}
	_ = writeLines(seenFile(), lines)
}

// forget drops name's causes from seenFile, so its next one is shown.
func forget(name string) {
	lines := readLines(seenFile())
	_ = writeLines(seenFile(), slices.DeleteFunc(lines, func(f []string) bool { return f[0] == name }))
}

// readLines is path's lines but the empty ones, each split at its tabs. No
// file, none.
func readLines(path string) [][]string {
	data, _ := os.ReadFile(path)
	var out [][]string
	for line := range strings.SplitSeq(string(data), "\n") {
		if line != "" {
			out = append(out, strings.Split(line, "\t"))
		}
	}
	return out
}

// writeLines puts lines in path, each joined by tabs, or removes it when
// there are none.
func writeLines(path string, lines [][]string) error {
	if len(lines) == 0 {
		if err := os.Remove(path); !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var b strings.Builder
	for _, f := range lines {
		b.WriteString(strings.Join(f, "\t") + "\n")
	}
	return os.WriteFile(path, []byte(b.String()), 0o644)
}

// firstLine is s's first line, cut to n runes.
func firstLine(s string, n int) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	return clip(s, n+1) // n runes and the …
}

// bench is one line of benchFile: a bot out until a day, why, if the line
// says, and its kind.
type bench struct {
	name, until, why, kind string
}

// String is the bench as a PR comment names it: "cubic benched until
// 2026-10-23 (monthly limit)".
func (b bench) String() string {
	s := b.name + " benched until " + b.until
	if b.why != "" {
		s += " (" + b.why + ")"
	}
	return s
}

// benches is the bots benched past now, in the file's order. No file, no one.
func benches(now time.Time) []bench {
	var out []bench
	for _, b := range readBenches() {
		if b.until > now.Local().Format(benchStamp) {
			out = append(out, b)
		}
	}
	return out
}

// readBenches is every line of benchFile, ended or not.
func readBenches() []bench {
	var out []bench
	for _, f := range readLines(benchFile()) {
		if len(f) < 2 {
			continue
		}
		b := bench{name: f[0], until: f[1]}
		if len(f) > 2 {
			b.why = f[2]
		}
		b.kind = oldKind(b.name, b.why)
		if len(f) > 3 {
			b.kind = f[3]
		}
		out = append(out, b)
	}
	return out
}

// writeBenches puts bs in benchFile.
func writeBenches(bs []bench) error {
	var lines [][]string
	for _, b := range bs {
		lines = append(lines, []string{b.name, b.until, strings.NewReplacer("\t", " ", "\n", " ").Replace(b.why), b.kind})
	}
	return writeLines(benchFile(), lines)
}

// benched is the reviewers benched past today, by name.
func benched(now time.Time) map[string]bool {
	out := map[string]bool{}
	for _, b := range benches(now) {
		out[b.name] = true
	}
	return out
}

// benchNotices benches each bot whose own comment or review
// on p is its limit notice, until the day the notice gives (bot.until), with
// the notice's first line as why, and is the benches it wrote. Anyone else
// quoting a notice benches no one, and a notice whose day has come is
// passed by.
func benchNotices(p pr, now time.Time) []bench {
	var out []bench
	for _, s := range append(slices.Clone(p.Comments), p.Reviews...) {
		for _, b := range bots {
			if b.limit == nil || s.Author.Login != b.login || !b.limit.MatchString(s.Body) {
				continue
			}
			n := bench{name: b.name, until: b.until(s.Body, s.At), why: firstLine(s.Body, 200), kind: limitBench}
			if n.until > now.Local().Format(benchStamp) && writeBench(n) {
				out = append(out, n)
			}
		}
	}
	return out
}

// writeBench puts n in benchFile in place of its bot's line, unless that
// line holds n's day or a later one, so a bench is never shortened, and is
// whether it did.
func writeBench(n bench) bool {
	var bs []bench
	for _, b := range readBenches() {
		if b.name == n.name && b.until >= n.until {
			return false
		}
		if b.name != n.name {
			bs = append(bs, b)
		}
	}
	if n.kind != silentBench {
		forget(n.name) // a silence's why names its ask, so a new one is said anyway
	}
	return writeBenches(append(bs, n)) == nil
}

// liftBench drops name's bench from benchFile, unless it is a silence,
// which the bot's quota says nothing about.
func liftBench(name string) {
	_ = writeBenches(slices.DeleteFunc(readBenches(), func(b bench) bool { return b.name == name && b.kind != silentBench }))
}

// unreviewedNote starts the comment that says a PR merged with no bot review.
const unreviewedNote = "Merged with no bot review"

// unreviewed is the comment that says p merges with no bot review, with
// each bench, or "" when p needs none: its rating called for a bot
// (reviewer names one with no bench), none has reviewed, and p does not
// say so already. The merge is never silent, whoever merged it (sdlc-sow,
// story 5).
func unreviewed(p pr, now time.Time) string {
	if settled(p) || reviewer(p, nil) == "" {
		return ""
	}
	var out []string
	for _, b := range benches(now) {
		out = append(out, b.String())
	}
	if len(out) == 0 {
		return unreviewedNote
	}
	return unreviewedNote + ": " + strings.Join(out, ", ")
}

// settled is whether p needs no note whatever its rating: a bot reviewed it,
// or it says so already, at its merge or when no reviewer was free (noneFree).
func settled(p pr) bool {
	return reviewedBy(p) != "" || slices.ContainsFunc(p.Comments, func(c say) bool {
		return strings.HasPrefix(c.Body, unreviewedNote) || strings.HasPrefix(c.Body, noneFreeNote)
	})
}

// sayUnreviewed posts unreviewed's comment on a merged p, if it has one.
func sayUnreviewed(ctx context.Context, p pr) error {
	note := unreviewed(p, time.Now())
	if note == "" {
		return nil
	}
	if _, err := command(ctx, "gh", "pr", "comment", strconv.Itoa(p.Number), "--body", note); err != nil {
		return fmt.Errorf("#%d merged, but its comment that no bot reviewed it is not posted: %w", p.Number, err)
	}
	return nil
}

// reviewStep is the step p's review by bot b needs: ask it, or wait for it.
// The Claude reviewer is not asked: the sweep, or sdlc review --pr, posts
// its review.
func reviewStep(p pr, b bot, asked bool) step {
	n := strconv.Itoa(p.Number)
	if b.name == claude.name {
		why := p.weight() + ", and no bot is free, so a Claude review stands in"
		if p.level() != "high" {
			why = p.weight() + ", so a Claude review: bots review high, and medium only while one is under pace"
		}
		return step{stage: "test", do: "post the Claude review on #" + n + ": sdlc review --pr " + n, why: why}
	}
	if b.mark != "" {
		return step{stage: "test", do: "post " + b.name + "'s review on #" + n + ": sdlc review --pr " + n, why: p.weight() + ", which is worth a review by " + b.name}
	}
	if !asked {
		return step{stage: "test", do: "ask " + b.name + " to review #" + n + ": gh " + shellWords(b.askArgs(n)), why: p.weight() + ", which is worth a review by " + b.name}
	}
	return step{stage: "test", do: "wait for " + b.name + "'s review on #" + n + ": gh pr view " + n + " --comments", why: b.name + " was asked and has left no review; a limit notice from it benches it when the sweep or merge next reads the PR"}
}

// shellWords is args as one shell command line, each word with a space
// quoted.
func shellWords(args []string) string {
	words := make([]string, len(args))
	for i, a := range args {
		if strings.ContainsAny(a, " \t") {
			a = strconv.Quote(a)
		}
		words[i] = a
	}
	return strings.Join(words, " ")
}

// agyModel is the model agy reads a diff on, at every rating.
const agyModel = "gemini-4-argon-high"

// agyQuota is agy's check: it shows tokens, not a quota, and no vendor is
// called, so it says usable even when agy is logged out; a read that fails
// benches it (agyFailed).
func agyQuota(_ context.Context, b bot, now time.Time) quota {
	return quota{name: b.name, state: "usable", at: now, why: b.name + " shows no quota: a read that fails benches it"}
}

// agyReader is agy on the diff of HEAD against r.Base in r.dir. agy's plan
// mode and sandbox change nothing, and it can read files but not run git, so
// the prompt holds the diff and what the review skill's other steps would
// have read. The prompt goes on stdin, as a diff can outgrow an argument. Its
// log is not a .log: claudeQuota reads the newest of those.
func (r Review) agyReader(ctx context.Context) (reader, error) {
	prompt, err := r.toolless()
	if err != nil {
		return reader{}, err
	}
	return r.agyAsked(ctx, prompt, "."+agy.name)
}

// toolless is what a reader that can read files but not run git is told: the
// review skill's rules, the kinds of bug it knows, and what the change means
// to do. The commits and the diff follow it (changed).
func (r Review) toolless() (string, error) {
	skill, err := fs.ReadFile(sdlc.ReviewSkill, "skills/review/SKILL.md")
	if err != nil {
		return "", fmt.Errorf("no review skill: %w", err)
	}
	known, err := fs.ReadFile(sdlc.ReviewSkill, "skills/review/references/findings.md")
	if err != nil {
		return "", fmt.Errorf("no review skill: %w", err)
	}
	const rules = "## A finding"
	_, rest, ok := strings.Cut(string(skill), rules)
	if !ok {
		return "", errors.New("no review skill: it has no section " + rules)
	}
	return "You review a diff you did not write; judge what the code does. This is the review itself, not a plan: " +
		"write no plan, ask for no approval and edit nothing. You can read files in this directory, which is the change's HEAD, " +
		"but run no commands. Read the Review section of AGENTS.md when there is one, and the code a finding turns on.\n\n" +
		rules + rest + "\n## The kinds of bug earlier reviews found\n\n" + string(known) +
		"\n## What the change means to do\n\n" + r.about + "\n", nil
}

// agyCutter is agy on the same diff as agyReader, asked what skills/simplify
// asks. It cannot run snipe, so it leaves out a cut that turns on a caller it
// has not read.
func (r Review) agyCutter(ctx context.Context) (reader, error) {
	const rules = "## A suggestion"
	_, rest, ok := strings.Cut(sdlc.SimplifySkill, rules)
	if !ok {
		return reader{}, errors.New("no simplify skill: it has no section " + rules)
	}
	prompt := "You read a diff you did not write, for what it could cut. This is the read itself, not a plan: " +
		"write no plan, ask for no approval and edit nothing. You can read files in this directory, which is the change's HEAD, " +
		"but run no commands; leave out a cut that turns on a caller you have not read.\n\n" +
		rules + rest + "\n## The commits\n\n"
	return r.agyAsked(ctx, prompt, ".simplify-"+agy.name)
}

// agyAsked is agy given prompt, then the commits and the diff of HEAD against
// r.Base in r.dir, with its log at ext.
func (r Review) agyAsked(ctx context.Context, prompt, ext string) (reader, error) {
	change, err := r.changed(ctx)
	if err != nil {
		return reader{}, err
	}
	in, err := json.Marshal(map[string]any{"event": "user", "message": map[string]string{"role": "user", "content": prompt + change}})
	if err != nil {
		return reader{}, err
	}
	return reader{
		name: agy.name, model: agyModel, mark: agy.mark, ext: ext,
		argv: []string{"agy", "--mode", "plan", "--sandbox", "--input-format", "stream-json", "--output-format", "stream-json", "--model", agyModel},
		in:   string(in) + "\n", answer: agyAnswer,
	}, nil
}

// agyAnswer is what agy's stream-json says last, its result's response, or
// "" when its status is not SUCCESS. agy reports tokens, not dollars.
func agyAnswer(stream io.Reader) (string, float64) {
	var answer string
	sc := bufio.NewScanner(stream)
	sc.Buffer(nil, 64<<20)
	for sc.Scan() {
		var e struct {
			Event  string `json:"event"`
			Result struct {
				Status   string `json:"status"`
				Response string `json:"response"`
			} `json:"result"`
		}
		if json.Unmarshal(sc.Bytes(), &e) == nil && e.Event == "result" && e.Result.Status == "SUCCESS" {
			answer = e.Result.Response
		}
	}
	_, _ = io.Copy(io.Discard, stream) // a line too long to scan must not block it
	return answer, 0
}

// changed is the commits and the diff of HEAD against r.Base in r.dir, for a
// reader that cannot run git.
func (r Review) changed(ctx context.Context) (string, error) {
	log, err := command(ctx, "git", "-C", r.dir, "log", "--format=%s", r.Base+"..HEAD")
	if err != nil {
		return "", err
	}
	diff, err := command(ctx, "git", "-C", r.dir, "diff", r.Base+"...HEAD")
	if err != nil {
		return "", err
	}
	return log + "\n\n## The diff\n\n" + diff + "\n", nil
}

// piModels are who pi reads a diff on, the first and then, if it fails, the
// next, as provider/model (decision 2363449bae7a).
var piModels = []string{"alibaba-cloud/kimi-k3", "alibaba-cloud/deepseek-v4-pro"}

// clientOwners and clientRepos say whose code does not go to a model pi or agy
// reaches (decision 2363449bae7a). An owner covers each repo it holds, so a new
// one needs no change: lifund's and Powerhouse Arts'. A name covers only that
// repo, as dk's account also holds his own: canapay is Canopy Fund's payment
// code.
var (
	clientOwners = []string{"livelihoodimpactfund", "lifundorg", "powerhousearts"}
	clientRepos  = []string{"canapay"}
)

// clientRepo is whether this checkout's origin is a client's: its owner is in
// clientOwners, or its name in clientRepos. A checkout that cannot say counts
// as one, so client code never leaves on a failed read.
func clientRepo(ctx context.Context) bool {
	url, err := command(ctx, "git", "remote", "get-url", "origin")
	if err != nil {
		return true
	}
	parts := strings.FieldsFunc(strings.ToLower(strings.TrimSpace(url)), func(r rune) bool { return r == '/' || r == ':' })
	if len(parts) < 2 {
		return true
	}
	owner, name := parts[len(parts)-2], strings.TrimSuffix(parts[len(parts)-1], ".git")
	return slices.Contains(clientOwners, owner) || slices.Contains(clientRepos, name)
}

// piReader is pi on model on the diff of HEAD against r.Base in r.dir. Its
// tools only read; project-local extensions, which a PR could add, stay
// unloaded, and pi's own session, skills and context files stay out of it. The
// prompt goes on stdin, as a diff can outgrow an argument. Its log is not a
// .log: claudeQuota reads the newest of those.
func (r Review) piReader(ctx context.Context, model string) (reader, error) {
	prompt, err := r.toolless()
	if err != nil {
		return reader{}, err
	}
	change, err := r.changed(ctx)
	if err != nil {
		return reader{}, err
	}
	_, short, _ := strings.Cut(model, "/")
	return reader{
		name: pi.name, model: short, mark: pi.mark, ext: "." + pi.name + "-" + short,
		argv: []string{
			"pi", "-p", "--mode", "json", "--tools", "read,grep,find,ls", "--no-approve", "--no-session", "--no-skills",
			"--no-mcp", "--no-prompt-templates", "--no-context-files", "--model", model,
		},
		in: prompt + change, answer: piAnswer,
	}, nil
}

// piAnswer is what pi's json stream says last, unless that message ended in an
// error, and the dollars of every message it billed.
func piAnswer(stream io.Reader) (string, float64) {
	var answer string
	var cost float64
	sc := bufio.NewScanner(stream)
	sc.Buffer(nil, 64<<20)
	for sc.Scan() {
		var e struct {
			Type    string `json:"type"`
			Message struct {
				Role    string `json:"role"`
				Content []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"content"`
				StopReason string `json:"stopReason"`
				Usage      struct {
					Cost struct {
						Total float64 `json:"total"`
					} `json:"cost"`
				} `json:"usage"`
			} `json:"message"`
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.Type != "message_end" || e.Message.Role != "assistant" {
			continue
		}
		cost += e.Message.Usage.Cost.Total
		answer = ""
		if e.Message.StopReason != "error" {
			for _, c := range e.Message.Content {
				if c.Type == "text" {
					answer += c.Text
				}
			}
		}
	}
	_, _ = io.Copy(io.Discard, stream) // a line too long to scan must not block it
	return answer, cost
}
