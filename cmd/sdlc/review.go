package main

import (
	"context"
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

// bot is a review bot, and every fact sdlc holds about it, so adding a bot
// is one value in bots: the login its reviews arrive under, and alias, the
// one its inline comments may carry instead, as Copilot's come from
// "Copilot"; how it is asked (REVIEWERS.md, the table): the PR comment that
// asks it, or, with none, a review request for its login. refuses matches
// the body of a review that is a refusal, not a review; nil when the bot
// refuses only in comments. limit matches its notice that it is out of
// quota, in a comment or a review (benchNotices). page
// is its usage page, where its share shows and its plan, flex capacity or
// credits are bought: quota.tsv's last column, and where a bench note sends
// dk. fee is its monthly fee in dollars (REVIEWERS.md, Paid by): a review
// costs the fee over the reviews it posted that month. monthly is whether
// its quota resets on the 1st (until). read is its quota check
// (checkQuotas), given the bot it reads. mark starts the first line of the
// review of a reviewer the engine runs, which posts from dk's login: it has
// no login of its own and is never asked.
type bot struct {
	name, login, alias, ask string
	refuses, limit          *regexp.Regexp
	page, mark              string
	fee                     float64
	monthly                 bool
	read                    func(context.Context, bot, time.Time) quota
}

var (
	cubic = bot{name: "cubic", login: "cubic-dev-ai", ask: "@cubic-dev-ai review this PR",
		limit: regexp.MustCompile(`cubic can.t start this review because (you.ve|your workspace has) reached (its|your) .*review limit`),
		page:  "https://www.cubic.dev/settings/billing", fee: 40, read: cubicQuota}
	copilot = bot{name: "copilot", login: "copilot-pull-request-reviewer", alias: "Copilot",
		refuses: regexp.MustCompile(`Copilot was unable to review this pull request because .* quota|Copilot (encountered an error|was unable to review)`),
		limit:   regexp.MustCompile(`Copilot was unable to review this pull request because .* quota`),
		page:    "https://github.com/settings/copilot/features", fee: 10, monthly: true, read: copilotQuota}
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
		rows := everyone()
		for i := range rows {
			b := &rows[i]
			if b.mark != "" && strings.HasPrefix(body, b.mark) {
				return b.name
			}
		}
	}
	login = strings.TrimSuffix(login, "[bot]")
	for ib := range bots {
		b := &bots[ib]
		if b.login != "" && login == b.login || b.alias != "" && login == b.alias {
			return b.name
		}
	}
	return login
}

// named is the bot, or claude, named name, and whether there is one.
func named(name string) (bot, bool) {
	all := everyone()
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

// resumes is the date a notice says reviews resume on, as cubic's does.
var resumes = regexp.MustCompile(`[Rr]esume on (\d{1,2} [A-Z][a-z]+ \d{4})`)

// until is the day b, whose limit notice body was posted at at, may review
// again: the day the notice names, or with none, the 1st of next month for
// a bot whose quota resets then (monthly), and a week on for any other.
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

// bots is every review bot whose reviews and notices sdlc reads.
var bots = []bot{cubic, copilot}

// rotation is the bots that take turns on the PRs that get one, in order:
// those rotationFile names, read once as sdlc starts.
var rotation = readRotation()

// readRotation is the bots rotationFile names, in its order, each once,
// so no bot takes more turns than another; a line that names no bot is
// skipped.
func readRotation() []bot {
	data, _ := os.ReadFile(rotationFile())
	var out []bot
	for line := range strings.Lines(string(data)) {
		name := strings.TrimSpace(line)
		if i := slices.IndexFunc(bots, func(b bot) bool { return b.name == name }); i >= 0 && !slices.ContainsFunc(out, func(b bot) bool { return b.name == name }) {
			out = append(out, bots[i])
		}
	}
	return out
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

// reviewer is the bot that reviews p: no one at none. At high and medium
// a bot asked keeps the PR, until it is benched; else the PR number's turn
// among the bots not benched, so PR n takes the (n mod their count)th. With
// every bot benched, high gets the Claude reviewer, so no PR waits on a
// bench, and medium no one when sdlc ship's pre-push review ran
// (prePushed), as it stands as the review (R35), else the Claude reviewer.
// Otherwise, at low, no one when the pre-push review ran, else the Claude
// reviewer. One reviewer per PR. dk reviews a high PR after its bot; a high
// PR that changes no code gets no bot.
func reviewer(p pr, benched map[string]bool) string {
	level := p.level()
	if level == levelNone || level == levelHigh && p.linesIn(code) == 0 && !p.cutsTests() {
		return ""
	}
	if level == levelHigh || level == levelMedium {
		var free []bot
		for ib := range rotation {
			b := &rotation[ib]
			if benched[b.name] {
				continue
			}
			if b.asked(p) {
				return b.name
			}
			free = append(free, *b)
		}
		if len(free) > 0 {
			return free[p.Number%len(free)].name
		}
	}
	if level == levelHigh {
		return claude.name
	}
	if prePushed(p) {
		return ""
	}
	return claude.name
}

// prePushed is whether p's body has the line a pre-push review that ran
// writes (prePush, Ship.review), with no finding left open past the cap
// (capOpen). A PR opened by hand has none, nor does one whose review did not run.
func prePushed(p pr) bool {
	return prePush.MatchString(p.Body) && !strings.Contains(p.Body, capOpen)
}

// awaits is the bot p still needs a review from, and whether it has been
// asked. A review is a review object from the bot's login that is not a
// refusal; its comments are not read. One reviewer per PR: once any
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
	for ib := range bots {
		b := &bots[ib]
		if dated, _ := askedAt(p, *b); dated && !skip[b.name] {
			return *b, true, true
		}
	}
	name := reviewer(p, skip)
	switch name {
	case "": // a medium PR whose bot fell silent, with none other free: its pre-push review stands
		return bot{}, false, false
	case claude.name:
		return claude, false, true
	}
	i := slices.IndexFunc(bots, func(b bot) bool { return b.name == name })
	return bots[i], bots[i].asked(p), true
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
	return "", say{}
}

// uncommented is body without its leading HTML comments, such as a
// bot's receipt marker.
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

// reviewNotes is what the agent's banner says about the bots, so a bot that
// stops reviewing is seen the same day and not weeks later: each bot benched
// (benchFile), by its vendor, its limit notice or its silence on one of
// prs, and each bot whose quota check broke (quotaFile), on every banner
// while its cause holds. It benches each silence on prs first, so the next
// step and every PR shipped after it route around the bot.
func reviewNotes(prs []pr, now time.Time) (notes []string) {
	for ip := range prs {
		p := &prs[ip]
		benchSilences(*p, now)
	}
	held := benches(now)
	for ip := range prs {
		p := &prs[ip]
		for _, s := range silences(*p, now) {
			// a bot asked anew the same day holds its first bench; the note
			// names the last ask
			if i := slices.IndexFunc(held, func(h bench) bool {
				return h.name == s.name && h.until == s.until && h.kind == silentBench
			}); i >= 0 && i < len(held) {
				held[i] = s
			}
		}
	}
	for _, b := range held {
		line := b.String() + ": it resumes then, or sooner with flex capacity or credits on its plan at " + page(b.name)
		switch {
		case len(rotation) == 0:
			line = b.String() + ": sdlc asks no bot"
		case b.kind == silentBench || page(b.name) == "":
			line = b.String() + ": sdlc asks the next bot in turn until then"
		case b.kind == unpaidBench:
			line = b.String() // its why says what to do
		}
		notes = append(notes, line)
	}
	rows := readQuotas()
	for i := range rows {
		q := &rows[i]
		if len(rotation) > 0 && q.state == stateUnknown {
			notes = append(notes, q.name+"'s quota check broke ("+q.why+"): sdlc still asks it, and a limit notice in its reply on a PR still benches it")
		}
	}
	return notes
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
// or it says so already, at its merge.
func settled(p pr) bool {
	return reviewedBy(p) != "" || slices.ContainsFunc(p.Comments, func(c say) bool {
		return strings.HasPrefix(c.Body, unreviewedNote)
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
		if l := p.level(); l != levelHigh && l != levelMedium {
			why = p.weight() + ", so a Claude review: bots review medium and high, not low"
		}
		return step{stage: stageTest, do: "post the Claude review on #" + n + ": sdlc review --pr " + n, why: why}
	}
	if b.mark != "" {
		return step{stage: stageTest, do: "post " + b.name + "'s review on #" + n + ": sdlc review --pr " + n, why: p.weight() + ", which is worth a review by " + b.name}
	}
	if !asked {
		return step{stage: stageTest, do: "ask " + b.name + " to review #" + n + ": gh " + shellWords(b.askArgs(n)), why: p.weight() + ", which is worth a review by " + b.name}
	}
	return step{stage: stageTest, do: "wait for " + b.name + "'s review on #" + n + ": gh pr view " + n + " --comments", why: b.name + " was asked and has left no review; a limit notice from it benches it when the sweep or merge next reads the PR"}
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
