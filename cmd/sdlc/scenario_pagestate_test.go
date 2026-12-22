package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// RTM's month nug and as-of nug, as mnemd's sigint-feed writes them, and
// the signal feed, as its signal-feed does (TestFeedShapes holds the shapes
// to dk's own vault).
const (
	rtmMonth = "# acme RTM tasks, 2026-11\n\n" +
		"- 2026-11-03T01:09Z · task · \"Send Acme the draft\" · open · due 2026-11-14 · task 1240000001 (rtm)\n" +
		"- 2026-11-03T05:09Z · task · \"Book the call · with Jane\" · completed 2026-11-20 · no due date · waiting · task 1240000002 (rtm)\n"
	sigintAsOf = "# sigint as of\n\n- mail a@example.com: 2026-11-12T10:00Z\n- rtm: %s\n"
	signalFeed = "---\nid: 'c0ffee5ee456'\n---\n\n# Mail, calendar and RTM tasks that wait on dk\n\n## acme\n\n" +
		"- mail · Jane · \"The logo · which file?\" · 13 d · thread 1a (dk@example.com)\n" +
		"- mail · Bo · \"Today's call\" · 20 h · thread 1b (dk@example.com)\n" +
		"- draft · to jane · \"The price\" · 2 d · draft r1 (dk@example.com)\n" +
		"- event · today 09:30 · \"Prep: Acme\" · event e1 (dk@example.com)\n" +
		"- task · Send the invoice (by mail) · due 2026-11-10 09:00 (2 d overdue) · rtm\n" +
		"- task · Waiting: Jane's reply · due 2026-10-01 (42 d overdue) · waiting · rtm\n" +
		"\n## globex\n\n- mail · Pat · \"Another client's\" · 90 d · thread 1c (dk@example.com)\n\n## As of\n\n- mail dk@example.com: %s\n- drafts dk@example.com: %[2]s\n- rtm: %[2]s\n"
)

// A session's banner never shows a line of its subject page as current when
// it is not, and never drops one without saying so (sdlc-nryk): a Standing
// or Next line over 7 days old gives its age and the word stale; a Next
// line whose RTM task or bead is closed gives way to that fact; with no
// Next line, the longest wait on dk from the client's part of the signal
// feed shows with its age; and a line, or a whole page, mnemd could not
// read is named.
func TestScenarioBannerPageState(t *testing.T) {
	w := newWorld(t)
	now := time.Date(2026, 11, 12, 12, 0, 0, 0, time.UTC)
	w.env = append(w.env, "SDLC_NOW="+now.Format(time.RFC3339), "COLUMNS=250")
	folder := w.dir + "/vault/projects/acme"
	page := folder + "/_index.md"
	w.write("vault/projects/acme/_index.md", "---\nid: abc123abc123\n---\n")
	w.write("vault/logs/feeds/sigint/acme/sigint-acme-rtm-2026-11.md", rtmMonth)
	asOf := func(at string) { w.write("vault/logs/feeds/sigint/sigint-as-of.md", fmt.Sprintf(sigintAsOf, at)) }
	asOf("2026-11-12T10:00Z")
	signal := func(mail, rest string) { w.write("vault/logs/feeds/signal.md", fmt.Sprintf(signalFeed, mail, rest)) }
	const today = "2026-11-12T10:00Z"
	signal(today, today)
	repo := w.dir + "/Projects/acme/app"
	w.must(w.dir, "mkdir", "-p", filepath.Dir(repo))
	w.must(w.dir, "cp", "-R", bdTemplate, repo)
	bead := func() string { return w.must(repo, "bd", "create", "a step", "--silent") }
	openBead, shutBead := bead(), bead()
	w.must(repo, "bd", "close", shutBead, "--force")
	other := w.dir + "/Projects/acme/other" // its prefix is in its config, not its database's name
	w.must(w.dir, "cp", "-R", bdTemplate, other)
	w.must(other, "bd", "rename-prefix", "zz-")
	w.write("Projects/acme/other/.beads/config.yaml", "issue-prefix: \"zz\"\n")
	w.must(other, "bd", "create", "a step", "--id", "zz-nryk", "--force", "--silent")
	w.must(other, "bd", "close", "zz-nryk", "--force")
	hook := func() (shown, agent string) {
		t.Helper()
		out, err := w.run(folder, "", sdlcBin, "--hook")
		var h struct {
			SystemMessage      string `json:"systemMessage"`
			HookSpecificOutput struct {
				AdditionalContext string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		if err != nil || json.Unmarshal([]byte(out), &h) != nil {
			t.Fatalf("--hook: %v\n%s", err, out)
		}
		return escapes.ReplaceAllString(h.SystemMessage, ""), h.HookSpecificOutput.AdditionalContext
	}
	line := func(label, date, text string) string {
		return fmt.Sprintf(`,%q:{"date":%q,"text":%q}`, label, date, text)
	}
	const unsure = "whose state could not be read"
	for _, c := range []struct{ name, lines, want, not, context string }{
		{"a Standing line 7 days old", line("standing", "2026-11-05", "the draft is out."), "\n  Standing (11-05): the draft is out.\n", "stale", ""},
		{"a Standing line 8 days old", line("standing", "2026-11-04", "the draft is out."), "\n  Standing (11-04, stale: 8 days old): the draft is out.\n", "", ""},
		{"a Standing line with a short date", line("standing", "", "(11-04): the draft is out."), "\n  Standing (no date): (11-04): the draft is out.\n", "", ""},
		{"a Next line 12 days old", line("next", "2026-10-31", "send it"), "▶ page · Next line of 10-31, stale: 12 days old  →  send it\n", "", ""},
		{"an open task", line("next", "2026-11-10", "send it (RTM task 1240000001)"), "▶ page · Next line of 11-10  →  send it (RTM task 1240000001)\n", "", ""},
		{"a closed task", line("next", "2026-11-10", "book it (RTM task 1240000002, due 11-14)"), "▶ page · Next line of 11-10: RTM task 1240000002 was completed 11-20  →  write the page's next step\n", "book it", ""},
		{"a closed task by its link", line("next", "2026-11-10", "book it ([RTM](https://www.rememberthemilk.com/app/#list/28/1240000002))"), ": RTM task 1240000002 was completed 11-20  →", "book it", ""},
		{"a closed task and an open one", line("next", "2026-11-10", "book it (RTM task 1240000002), send it (RTM task 1240000001)"), "→  book it", "completed", ""},
		{"a task the feed does not hold", line("next", "2026-11-10", "call (RTM task 1240000009)"), "→  call", "", "RTM task 1240000009, " + unsure},
		{"an open bead", line("next", "2026-11-10", "decide "+openBead), "→  decide " + openBead + "\n", "", ""},
		{"a closed bead", line("next", "2026-11-10", "decide (bead "+shutBead+")"), "▶ page · Next line of 11-10: bead " + shutBead + " was closed ", "decide", ""},
		{"a closed bead by its id alone, of a repo whose database has another name", line("next", "2026-11-10", "decide zz-nryk"), "Next line of 11-10: bead zz-nryk was closed ", "decide", ""},
		{"a word with a hyphen", line("next", "2026-11-10", "a follow-up"), "→  a follow-up\n", "", ""},
		{"a bead in no repo here", line("next", "2026-11-10", "decide (bead qq-abc), a one-off"), "→  decide", "", "bead qq-abc, " + unsure},
		{"no Next line", "", "▶ page · no Next line; longest wait on dk: 13 d  →  mail from Jane, \"The logo · which file?\"\n", "Another client", ""},
	} {
		w.write("pages"+folder+".json", `{"id":"abc123abc123","path":"`+page+`","star":{"text":"Acme ships"}`+c.lines+`}`)
		shown, agent := hook()
		if !strings.Contains(shown, c.want) || c.not != "" && strings.Contains(shown+agent, c.not) || !strings.Contains(agent, c.context) || c.context == "" && strings.Contains(agent, unsure) {
			t.Errorf("%s: want %q shown, not %q, and %q in context:\n%s\ncontext:\n%s", c.name, c.want, c.not, c.context, shown, agent)
		}
	}

	// an account that could not be read keeps its old lines and ages: the
	// days since are added, and the banner says when it was last read
	signal("not read at "+today+" (gog: login expired); lines kept from 2026-11-07T10:00Z", today)
	if shown, _ := hook(); !strings.Contains(shown, "longest wait on dk: 18 d, if still open: last read 11-07  →  mail from Jane") {
		t.Errorf("mail last read 5 days ago: want 13 d and 5 more, and the date:\n%s", shown)
	}
	// so an item read today can have waited longer than its line's rank says
	signal(today, "2026-10-31T10:00Z")
	if shown, _ := hook(); !strings.Contains(shown, "longest wait on dk: 14 d, if still open: last read 10-31  →  draft to jane") {
		t.Errorf("a 2-day-old draft last read 12 days ago: want 14 d, over the mail's 13:\n%s", shown)
	}
	// a task's age is from its due day, however old RTM's stamp is
	w.write("vault/logs/feeds/signal.md", "## acme\n\n- task · Send the invoice · due 2026-11-01 (11 d overdue) · rtm\n\n## As of\n\n- rtm: 2026-11-07T10:00Z\n")
	if shown, _ := hook(); !strings.Contains(shown, "longest wait on dk: 11 d overdue, if still open: last read 11-07  →  task: Send the invoice\n") {
		t.Errorf("a task due 11 days ago, RTM last read 5 days ago: want 11 d overdue:\n%s", shown)
	}
	// a repo whose prefix is renamed is found by the new one
	w.write("Projects/acme/other/.beads/config.yaml", "issue-prefix: \"yy\"\n")
	w.must(other, "bd", "rename-prefix", "yy-")
	w.write("pages"+folder+".json", `{"path":"`+page+`"`+line("next", "2026-11-10", "decide yy-nryk")+`}`)
	if shown, _ := hook(); !strings.Contains(shown, "bead yy-nryk was closed ") {
		t.Errorf("a closed bead of a renamed prefix: want it said closed:\n%s", shown)
	}
	// a prefix neither the config nor bd gives: the id may be that repo's bead
	mute := w.dir + "/Projects/acme/mute"
	w.must(w.dir, "mkdir", "-p", mute+"/.beads")
	w.must(mute, "git", "init", "-q")
	w.write("pages"+folder+".json", `{"path":"`+page+`"`+line("next", "2026-11-10", "decide mu-nryk")+`}`)
	if _, agent := hook(); !strings.Contains(agent, "bead mu-nryk, "+unsure) {
		t.Errorf("a repo whose prefix cannot be read: want the id's state unsure:\n%s", agent)
	}
	must(t, os.RemoveAll(mute))
	w.write("pages"+folder+".json", `{"path":"`+page+`"}`)
	must(t, os.Remove(w.dir+"/vault/logs/feeds/signal.md"))
	if shown, agent := hook(); strings.Contains(shown, "▶") || !strings.Contains(agent, "could not be read from the signal feed") {
		t.Errorf("no signal feed: want no ▶ line and why in context:\n%s\ncontext:\n%s", shown, agent)
	}
	asOf("2026-11-09T10:00Z")
	w.write("pages"+folder+".json", `{"path":"`+page+`"`+line("next", "2026-11-10", "send it (RTM task 1240000001)")+`}`)
	if _, agent := hook(); !strings.Contains(agent, "RTM task 1240000001, "+unsure) {
		t.Errorf("a task open when RTM was last read, 3 days ago: want its state unsure:\n%s", agent)
	}

	// the lines mnemd passed over, then a page it could not read at all
	w.write("vault/projects/acme/_index.md", "# Acme\n\n## Now\n- **Standing** (2026-11-10): one\n- **Standing** (2026-11-11): two\n- **Next** (2026-11-10): send it\n- **owed** (2026-11-10): the logo\n- **Next check-in** (Thu 11-19): ask\n\n## Threads\n- **Elsewhere**: x\n")
	w.write("pages"+folder+".json", `{"path":"`+page+`"`+line("standing", "2026-11-11", "two")+line("next", "2026-11-10", "send it")+line("owed", "2026-11-10", "the logo")+`}`)
	if shown, agent := hook(); !strings.Contains(shown, "\n! the page's Now has lines the banner cannot read: a second Standing, Next check-in\n") || !strings.Contains(agent, "a second Standing, Next\n  check-in") {
		t.Errorf("a second Standing and an unknown label: want both named:\n%s\ncontext:\n%s", shown, agent)
	}
	w.write("pages"+folder+".json", `{}`)
	if shown, agent := hook(); !strings.Contains(shown, "! the subject's page could not be read") || !strings.Contains(agent, "! the subject's page could not be read") {
		t.Errorf("a page mnemd gives nothing of: want that said:\n%s\ncontext:\n%s", shown, agent)
	}
	w.write("pages"+folder+".fail", "")
	if shown, _ := hook(); !strings.Contains(shown, "! the subject's page could not be read: ") || !strings.Contains(shown, "broken") {
		t.Errorf("a mnemd that fails: want why:\n%s", shown)
	}
	w.write("pages"+w.work+".fail", "") // a repo's page too
	if shown, agent := w.hook(); !strings.Contains(shown, "! the subject's page could not be read") || !strings.Contains(agent, "! the subject's page could not be read") {
		t.Errorf("a repo whose page mnemd fails to read: want that said:\n%s\ncontext:\n%s", shown, agent)
	}
}

// The feeds' lines the scenarios fake have the shapes mnemd's feeds write:
// each RTM line of the newest month nugs, the as-of line, and each mail,
// draft and overdue task under a client's heading in the signal feed parse.
// The feeds read RTM and mail with dk's own logins, so the test reads what
// they last wrote in his vault; with no vault, as in CI, it is skipped.
func TestFeedShapes(t *testing.T) {
	feeds := filepath.Join(os.Getenv("MNEMD_NUGBASE"), "logs", "feeds")
	months, _ := filepath.Glob(feeds + "/sigint/*/sigint-*-rtm-*.md")
	if _, err := exec.LookPath("mnemd"); err != nil || os.Getenv("MNEMD_NUGBASE") == "" || len(months) == 0 {
		t.Skip("no vault with mnemd's feeds here")
	}
	task := regexp.MustCompile(`^- \S+ · task · ".*" · (open|completed \d{4}-\d\d-\d\d) · .* · task \d{6,} \(rtm\)$`)
	for _, month := range months {
		src, err := os.ReadFile(month)
		must(t, err)
		for l := range strings.Lines(string(src)) {
			if l = strings.TrimSpace(l); strings.HasPrefix(l, "- ") && !task.MatchString(l) && !strings.HasPrefix(l, "- '") {
				t.Errorf("%s: a line of another shape: %d characters", filepath.Base(month), len(l))
			}
		}
	}
	asOf, err := os.ReadFile(feeds + "/sigint/sigint-as-of.md")
	must(t, err)
	if !regexp.MustCompile(`(?m)^- rtm: `).Match(asOf) {
		t.Error("sigint-as-of.md has no rtm line")
	}
	src, err := os.ReadFile(feeds + "/signal.md")
	must(t, err)
	body, reads, _ := strings.Cut(string(src), "\n## As of")
	for l := range strings.Lines(reads) {
		if l = strings.TrimSpace(l); strings.HasSuffix(l, "Z") && !strings.HasPrefix(l, "- calendar ") && !signalRead.MatchString(l) {
			t.Errorf("signal.md: an As of line of another shape, %d characters", len(l))
		}
	}
	for l := range strings.Lines(body) {
		l = strings.TrimSpace(l)
		mail := strings.HasPrefix(l, "- mail · ") || strings.HasPrefix(l, "- draft · ")
		if mail && !signalItem.MatchString(l) || strings.HasPrefix(l, "- task · ") && strings.Contains(l, " overdue)") && !signalTask.MatchString(l) {
			t.Errorf("signal.md: a line of another shape: %.20s…, %d characters", l, len(l))
		}
	}
}
