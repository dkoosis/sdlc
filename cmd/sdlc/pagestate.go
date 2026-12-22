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

// lineFresh is how many days old a page's Standing or Next line may be
// before the banner calls it stale.
const lineFresh = 7

// lineDate is a page line's date as the banner shows it, "11-10", with its
// age once it is over lineFresh days old, "11-10, stale: 12 days old"; and
// "no date" when the line has none mnemd can read, so its age is not known.
func lineDate(date string, now time.Time) string {
	d, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return "no date"
	}
	today, _ := time.Parse(time.DateOnly, now.Format(time.DateOnly))
	s := d.Format("01-02")
	if days := int(today.Sub(d).Hours() / 24); days > lineFresh {
		s += fmt.Sprintf(", stale: %d days old", days)
	}
	return s
}

// stateWait is how long nextState may take: a bead's database is locked
// while dueContext, which runs beside it, reads it, for up to dueHookWait.
func stateWait() time.Duration { return dueHookWait + sourceWait }

// rtmTask is an RTM task a page line names, "RTM task 1249506979" or a link
// to the task in RTM's app, and its id.
var rtmTask = regexp.MustCompile(`(?i)(?:\bRTM(?: task)? |rememberthemilk\.com/app/#list/\d+/)(\d{6,})\b`)

// nextState is what the RTM tasks and beads text, a Next line, names say of
// it: done, "RTM task 1249506979 was completed 12-22", when every one it
// names is closed, so the step is taken; and unsure, a line for the
// context, naming each whose state could not be read. homes is beadHomes,
// asked only when text holds what may be a bead id of no repo in databases.
func nextState(ctx context.Context, text, vault string, homes func() map[string]string, now time.Time) (done, unsure string) {
	var closed, unread []string
	open := false
	add := func(name, end string, known bool) {
		switch {
		case !known:
			unread = append(unread, name)
		case end == "":
			open = true
		default:
			closed = append(closed, name+" was "+end)
		}
	}
	seen := map[string]bool{}
	for _, m := range rtmTask.FindAllStringSubmatch(text, -1) {
		if id := m[1]; !seen[id] {
			seen[id] = true
			end, known := rtmEnd(vault, id, now)
			add("RTM task "+id, end, known)
		}
	}
	for _, id := range beadIDInProse.FindAllString(text, -1) {
		if seen[id] {
			continue
		}
		seen[id] = true
		// one not called a bead may be a word with a hyphen: with no digit,
		// "follow-up", it is not worth asking every repo's bd, which takes seconds
		called := strings.Contains(text, "bead "+id) || strings.Contains(text, "bead="+id)
		dir := homeOf(databases(), id)
		if dir == "" && (called || strings.ContainsAny(id, "0123456789")) {
			dir = homeOf(homes(), id)
		}
		if dir == "" {
			if called {
				add("bead "+id, "", false)
			}
			continue
		}
		var bs []bead
		err := bdJSON(ctx, &bs, "-C", dir, "show", id)
		switch {
		case err != nil && !called && notHere.MatchString(err.Error()):
		case err != nil || len(bs) == 0:
			add("bead "+id, "", false)
		case bs[0].Status != statusClosed:
			add("bead "+id, "", true)
		default:
			end := "closed"
			if at, err := time.Parse(time.RFC3339, bs[0].ClosedAt); err == nil {
				end += " " + at.Local().Format("01-02")
			}
			add("bead "+id, end, true)
		}
	}
	if len(unread) > 0 {
		unsure = "The Next line names " + strings.Join(unread, " and ") + ", whose state could not be read: check that before you take the step.\n"
	}
	if open || len(unread) > 0 {
		return "", unsure
	}
	return strings.Join(closed, " and "), ""
}

// rtmEnd is how RTM task id ended, "completed 12-22", or "" while it is
// open, as mnemd's sigint feed last read RTM; not known when the feed does
// not hold the task (it keeps clients' tasks alone), or holds it as open
// but last read RTM over owedFresh ago.
func rtmEnd(vault, id string, now time.Time) (end string, known bool) {
	feed := filepath.Join(vault, "logs", "feeds", "sigint")
	months, _ := filepath.Glob(filepath.Join(feed, "*", "sigint-*-rtm-*.md"))
	for _, month := range months {
		src, _ := os.ReadFile(month)
		for line := range strings.Lines(string(src)) {
			if !strings.HasSuffix(strings.TrimSpace(line), " · task "+id+" (rtm)") {
				continue
			}
			if m := rtmCompleted.FindStringSubmatch(line); m != nil {
				return "completed " + m[1], true
			}
			asOf, _ := os.ReadFile(filepath.Join(feed, "sigint-as-of.md"))
			m := rtmAsOf.FindStringSubmatch(string(asOf))
			if m == nil {
				return "", false
			}
			at, err := time.Parse("2006-01-02T15:04Z", m[1])
			return "", err == nil && now.Sub(at) <= owedFresh
		}
	}
	return "", false
}

// rtmCompleted is the state of a completed task on its line of the sigint
// feed, after the task's name, which ends in a quote, and its month and day.
var rtmCompleted = regexp.MustCompile(`" · completed \d{4}-(\d\d-\d\d) · `)

// rtmAsOf is when the sigint feed last read RTM.
var rtmAsOf = regexp.MustCompile(`(?m)^- rtm: (\S+)$`)

// beadHomes is each of dk's repos with beads, ~/Projects/*/*, by its prefix.
func beadHomes(ctx context.Context) map[string]string {
	return prefixes(ctx, beadRepos(filepath.Join(os.Getenv("HOME"), "Projects")))
}

// databases is the same repos by the name of their beads database, which bd
// init makes the prefix and most repos keep. It is a file's to say, where
// asking 20 repos' bd for a prefix took 5 s beside dueContext's reads.
func databases() map[string]string {
	homes := map[string]string{}
	for _, dir := range beadRepos(filepath.Join(os.Getenv("HOME"), "Projects")) {
		var meta struct {
			Database string `json:"dolt_database"`
		}
		if readJSON(filepath.Join(dir, ".beads", "metadata.json"), &meta) == nil && meta.Database != "" {
			homes[meta.Database] = dir
		}
	}
	return homes
}

// waited is what has waited on dk longest: what it is and for how long.
type waited struct{ what, age string }

// signalItem is a mail or a draft in the signal feed: its kind, who it is
// from or to, its subject and its age.
var signalItem = regexp.MustCompile(`^- (mail|draft) · (.+?) · (".*") · ((\d+) (min|h|d)) · `)

// signalTask is an overdue RTM task in the signal feed: its name, how long
// it is overdue, and whether it waits on someone else.
var signalTask = regexp.MustCompile(`^- task · (.+) · due [^(]*\(((\d+) d overdue)\)( · waiting)? · rtm$`)

// longestWait is what has waited on dk longest under client's heading in
// the signal feed, logs/feeds/signal.md in the vault: a mail, a draft not
// sent or an overdue task, not an event or a task that waits on someone
// else. None when the client has no heading there or nothing waits; err
// when the feed cannot be read. A feed over owedFresh old gives the ages it
// had then, and the age says so.
func longestWait(vault, client string, now time.Time) (waited, error) {
	path := filepath.Join(vault, "logs", "feeds", "signal.md")
	src, err := os.ReadFile(path)
	if err != nil {
		return waited{}, err
	}
	var longest waited
	most, in := time.Duration(-1), false
	for line := range strings.Lines(string(src)) {
		line = strings.TrimSpace(line)
		if head, ok := strings.CutPrefix(line, "## "); ok {
			in = strings.EqualFold(head, client)
		}
		if !in {
			continue
		}
		var w waited
		var n, unit string
		if m := signalItem.FindStringSubmatch(line); m != nil {
			who := " from " + m[2]
			if m[1] == "draft" {
				who = " " + m[2] // the feed writes "to jane"
			}
			w, n, unit = waited{m[1] + who + ", " + m[3], m[4]}, m[5], m[6]
		} else if m := signalTask.FindStringSubmatch(line); len(m) == 5 && m[4] == "" {
			w, n, unit = waited{"task: " + m[1], m[2]}, m[3], "d"
		} else {
			continue
		}
		count, _ := strconv.Atoi(n)
		if d := time.Duration(count) * map[string]time.Duration{"min": time.Minute, "h": time.Hour, "d": 24 * time.Hour}[unit]; d > most {
			longest, most = w, d
		}
	}
	if at, err := time.Parse(time.RFC3339, frontmatter(path)["dateModified"]); longest.what != "" && (err != nil || now.Sub(at) > owedFresh) {
		longest.age += " when the feed was last written"
		if err == nil {
			longest.age += ", " + at.Local().Format("01-02")
		}
	}
	return longest, nil
}

// nowLabel is a bullet on a page and its bold label, "" with none.
var nowLabel = regexp.MustCompile(`^- (?:\*\*([^*]+?):?\*\*)?`)

// unreadLines names the bullets under p's ## Now that mnemd page-lines did
// not hand over, "a second Standing" or "Next check-in", or "" with none:
// it keeps one bullet for each label it knows and passes over the rest
// without a word.
func unreadLines(p subject) string {
	src, _ := os.ReadFile(p.Path) // a page gone since mnemd read it names nothing
	_, section, _ := strings.Cut("\n"+string(src), "\n## Now")
	section, _, _ = strings.Cut(section, "\n## ")
	read := map[string]bool{"Standing": p.Standing.Text != "", "Next": p.Next.Text != "", "Owed by dk": p.Owed.Text != "", "Tasks": p.Tasks.Text != "", "Goal": true}
	seen := map[string]bool{}
	var unread []string
	for line := range strings.Lines(section) {
		m := nowLabel.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		name := m[1]
		switch {
		case name == "":
			name = "a line with no label"
		case seen[name]:
			name = "a second " + name
		case read[name]:
			name = ""
		}
		seen[m[1]] = true
		if name != "" && !slices.Contains(unread, name) {
			unread = append(unread, name)
		}
	}
	return strings.Join(unread, ", ")
}

// pageAbove says whether a page, an _index.md, sits in dir or above it in
// the vault: mnemd page-lines answers the same for a folder with no page
// and for one whose page it cannot read, and this tells them apart.
func pageAbove(dir, vault string) bool {
	found := false
	for ; !isVault(vault, dir); dir = filepath.Dir(dir) {
		if dir == filepath.Dir(dir) {
			return false // not in the vault
		}
		found = found || exists(filepath.Join(dir, "_index.md"))
	}
	return found
}
