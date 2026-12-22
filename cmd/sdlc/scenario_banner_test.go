package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"unicode/utf8"
)

func TestScenarioBanner(t *testing.T) {
	w := newWorld(t)
	epic, bead := w.epic()
	loose := w.bd("create", "Loose", "--silent")
	w.env = append(w.env, "COLUMNS=86") // the report wraps at the context's width, 80
	// no GitHub to read: its reads each end at sourceWait, and on a loaded
	// runner one that ran out added a ! line to the banner (sdlc-s6ky)
	w.git("remote", "remove", "origin")
	if got, err := w.sdlc("", "--version"); err != nil || got != "dev" {
		t.Errorf("--version: got %v %q", err, got)
	}
	report, err := w.sdlc("")
	if want := "Ship it (0 merged · 0 in review · 1 to build) " + epic + "\n  Last time: no recap found\n\nOther open work\n○ Loose " + loose + "\n\n▶ build · nothing in progress, " + bead + " is ready  →  start " + bead; err != nil || !strings.Contains(report, want) {
		t.Fatalf("got %v\n%s\nwant %q", err, report, want)
	}
	hook, err := w.sdlc("", "--hook")
	var h struct {
		SystemMessage      string `json:"systemMessage"`
		HookSpecificOutput struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err != nil || json.Unmarshal([]byte(hook), &h) != nil {
		t.Fatalf("--hook is not JSON: %v\n%s", err, hook)
	}
	// dk sees the short banner; the context gets the whole report
	if shown := strings.TrimSpace(h.SystemMessage); strings.Count(shown, "\n") > 6 || !strings.Contains(shown, "nothing in progress, "+bead+" is ready") || strings.Contains(shown, "Ship it") || strings.Contains(shown, "Loose") || strings.TrimSpace(h.HookSpecificOutput.AdditionalContext) != strings.TrimSpace(report) {
		t.Errorf("--hook: systemMessage %q, context %q", h.SystemMessage, h.HookSpecificOutput.AdditionalContext)
	}
	// a headless session, a sweep's builder or claude -p, starts without it
	for _, env := range []string{"SDLC_HEADLESS=1", "CLAUDE_CODE_ENTRYPOINT=sdk-cli"} {
		w.env = append(w.env, env)
		if hook, err := w.sdlc("", "--hook"); err != nil || hook != "" {
			t.Errorf("--hook with %s: %v\n%s", env, err, hook)
		}
		w.env = w.env[:len(w.env)-1]
	}
	// the ★ is the North Star nug's headline; a repo with no nug gets the star
	// mnemd page-lines reads from its page, linked to the page in strand, and
	// still has its North Star drafted (b17cd7dba038); a page with no star
	// says the North Star is missing (sdlc-e940.2)
	if !strings.Contains(report, "▌ ★ the work ships\n\n") {
		t.Errorf("the North Star nug's headline, with no paragraph under it:\n%s", report)
	}
	// the paragraph between the ★ and the next heading prints under the
	// headline, in its marked block, wrapped and in plain weight, and the
	// session's context holds it too (sdlc-2ers)
	w.write("north-star.md", "---\nkind: project/north-star\nproject: work\n---\n# Work\n\n★ **the work ships**\n\nEach change reaches dk whole, tested and\nexplained, so that he reads what it does before he reads how it does it and merges it the same day.\n\n**Measures**\n\n| m | d |\n")
	para := "▌ ★ the work ships\n▌   Each change reaches dk whole, tested and explained, so that he reads what it\n▌   does before he reads how it does it and merges it the same day.\n"
	if report, _ := w.sdlc(""); !strings.Contains(report, para) || strings.Contains(report, "Measures") {
		t.Errorf("a North Star with a paragraph: want it under the headline, wrapped, up to the next heading:\n%s", report)
	}
	if _, agent := w.hook(); !strings.Contains(agent, para) {
		t.Errorf("a North Star with a paragraph: want it in the session's context:\n%s", agent)
	}
	w.env = append(w.env, "NO_COLOR=")
	shown, _ := w.hook()
	w.env = w.env[:len(w.env)-1]
	for l := range strings.Lines(shown) {
		if strings.HasPrefix(strings.TrimLeft(l, "\n"), "▌") && strings.Contains(l, "the work ships") != strings.Contains(l, "\x1b[1m") {
			t.Errorf("want the headline bold and the paragraph plain: %q", l)
		}
	}
	w.write("north-star.md", "---\nkind: project/north-star\nproject: work\n---\n★ **the work ships**\n\n**Measures**\n\n| m | d |\n")
	if report, _ := w.sdlc(""); !strings.Contains(report, "▌ ★ the work ships\n\n") {
		t.Errorf("a North Star with a label and no paragraph: want the headline alone:\n%s", report)
	}
	w.write("north-star.md", "---\nkind: project/north-star\nproject: work\n---\n★ **the work ships**\n\n**Whole** changes reach dk, **tested**\n\n**Measures**\n")
	if report, _ := w.sdlc(""); !strings.Contains(report, "▌ ★ the work ships\n▌   **Whole** changes reach dk, **tested**\n") {
		t.Errorf("a paragraph that starts and ends in bold: want it shown, not taken for a label:\n%s", report)
	}
	w.write("north-star.md", "---\nkind: project/north-star\nproject: work\n---\n★ **the work ships**\n\n**Whole changes reach dk, tested**\n\n**Measures**\n\n| m | d |\n")
	if report, _ := w.sdlc(""); !strings.Contains(report, "▌ ★ the work ships\n▌   **Whole changes reach dk, tested**\n") {
		t.Errorf("a paragraph bold all through: want it shown, not taken for a label:\n%s", report)
	}
	page := w.dir + "/vault/projects/work/_index.md"
	w.write("north-star.md", "---\nkind: project/north-star\nproject: other\n---\n★ **not this repo's**\n")
	w.write("pages"+w.work+".json", fmt.Sprintf(goalBulletLines, page))
	w.env = append(w.env, "NO_COLOR=", "STRAND_URL=")
	shown, _ = w.hook()
	w.env = w.env[:len(w.env)-2]
	if want := "\x1b]8;;" + nugLink(page) + "\athe page aims the work\x1b]8;;\a"; !strings.Contains(shown, want) {
		t.Errorf("no North Star nug: want the page's star linked to it, %q:\n%q", want, shown)
	}
	if report, _ := w.sdlc(""); !strings.Contains(report, "▌ ★ the page aims the work\n") || !strings.Contains(report, "▶ plan · the repo has no North Star  →  North Star is missing: draft one") {
		t.Errorf("a page's star with no nug: want it shown and the draft step:\n%s", report)
	}
	w.write("pages"+w.work+".json", fmt.Sprintf(bareLines, page))
	if report, _ := w.sdlc(""); !strings.Contains(report, "▌ ★ north star missing!\n") {
		t.Errorf("a page with no star:\n%s", report)
	}
	// a bead under a closed parent still serves the epic above it
	mid := w.bd("create", "Mid", "--parent", epic, "--silent")
	w.bd("create", "Deep", "--parent", mid, "--silent")
	w.bd("close", mid, "--force")
	if deep, _ := w.sdlc(""); strings.Contains(deep, "○ Deep") {
		t.Errorf("a bead under a closed parent is not drift:\n%s", deep)
	}
	// the last health run and its questions for dk, among the notices of
	// both banners; none with no run and no question (sdlc-6oce.3, R59)
	w.env = append(w.env, "COLUMNS=160") // each health line fits unclipped
	both := func() string {
		t.Helper()
		shown, _ := w.hook()
		report, _ := w.sdlc("")
		return escapes.ReplaceAllString(shown, "") + "\n---\n" + report
	}
	if got := both(); strings.Contains(got, "! health") {
		t.Errorf("no health run and no question: want no health line:\n%s", got)
	}
	now := time.Now()
	w.write("state/sdlc/health/log.tsv", now.AddDate(0, 0, -7).Format(time.DateOnly)+"\t"+w.work+"\tan older run\n"+
		now.Format(time.DateOnly)+"\t"+w.work+"\t2 findings filed\n"+
		now.Format(time.DateOnly)+"\t"+w.work+"\tcleared 3 worktrees, 2 branches, 1 stash and 1 folder\n"+
		now.Format(time.DateOnly)+"\t/elsewhere\tnot this repo\n")
	ran := "! health (" + now.Format("01-02") + "): 2 findings filed; cleared 3 worktrees, 2 branches, 1 stash and 1 folder\n"
	if got := both(); strings.Count(got, ran) != 2 || strings.Contains(got, "older run") || strings.Contains(got, "not this repo") {
		t.Errorf("a health run: want %q in both banners:\n%s", ran, got)
	}
	health := w.bd("create", healthEpic, "-t", "epic", "--silent")
	asks := make([]string, 0, 3)
	for _, name := range []string{"old-spike", "b", "c"} {
		asks = append(asks, w.bd("create", name+": keep or delete? It holds 2 files that are not on GitHub", "--parent", health, "--labels", "needs-dk", "--silent"))
	}
	w.bd("create", "not a question", "--parent", health, "--silent")
	wait := "! health waits on you: " + asks[0] + " old-spike: keep or delete? It holds 2 files that are not on GitHub"
	if got := both(); strings.Count(got, wait+" (and 2 more: sdlc status)\n") != 2 || strings.Count(got, ran) != 2 {
		t.Errorf("three questions: want %q and its count in both banners:\n%s", wait, got)
	}
	w.bd("close", asks[1], asks[2])
	if got := both(); strings.Count(got, wait+"\n") != 2 {
		t.Errorf("one question: want %q with no count in both banners:\n%s", wait, got)
	}
	w.bd("close", asks[0])
	w.write("state/sdlc/health/log.tsv", now.AddDate(0, 0, -15).Format(time.DateOnly)+"\t"+w.work+"\ta stale run\n")
	if got := both(); strings.Contains(got, "! health") {
		t.Errorf("a run 15 days old and no open question: want no health line:\n%s", got)
	}
	// each line of a repo's nightly notes file, after the failing jobs; an
	// empty file says nothing; one unwritten 36 hours says its check stopped
	// instead; one that cannot be read says nothing (sdlc-jiyn, R59c)
	job := "! com.mnemd.nightly failing since 2026-11-26: exit 1\n"
	w.write("state/sdlc/health/jobs.tsv", "com.mnemd.nightly\t2026-11-26\t2026-11-26\texit 1\n")
	// a line far wider than the banner, with no count: the session banner wraps it whole
	line := "mnemd loops: the sample-nightly job ran last night and wrote nothing. Its log says the input folder it reads from is missing (is the sync that fills it still running? That one is yours to check.) It writes nothing until that folder fills."
	note := "! " + line + "\n"
	w.write("state/sdlc/health/notes/mnemd.txt", line+"\n")
	w.write("state/sdlc/health/notes/pick.txt", "")
	if got := both(); strings.Count(strings.ReplaceAll(got, "\n  ", " "), job+note) != 2 || strings.Count(got, "! ") != 4 {
		t.Errorf("a notes line: want %q whole after %q in both banners, and nothing for an empty file:\n%s", note, job, got)
	}
	notes := filepath.Join(w.dir, "state", "sdlc", "health", "notes")
	// another repo's file gives its first line alone, the repo's own gives
	// each (sdlc-2mgb)
	count := "mnemd: 2 health notes, 1 of them failures. A session in the mnemd repo lists them."
	w.write("state/sdlc/health/notes/mnemd.txt", count+"\nmnemd loops: a job failed.\nmnemd loops: a playbook has no tag.\n")
	own := filepath.Join(notes, filepath.Base(w.work)+".txt")
	must(t, os.WriteFile(own, []byte("own: 2 health notes\nown: a job failed\n"), 0o644))
	if got := both(); strings.Count(got, "! "+count+"\n") != 2 || strings.Contains(got, "mnemd loops") || strings.Count(got, "! own: 2 health notes\n! own: a job failed\n") != 2 {
		t.Errorf("want another repo's first line alone and each of this repo's own:\n%s", got)
	}
	must(t, os.Remove(own))
	w.write("state/sdlc/health/notes/mnemd.txt", line+"\n")
	old := now.Add(-49 * time.Hour)
	must(t, os.Chtimes(filepath.Join(notes, "mnemd.txt"), old, old))
	stale := "! mnemd's nightly check last ran on " + old.Format(time.DateOnly) + ", two days ago, so these notes may be out of date. Ask Claude to look into it.\n"
	if got := both(); strings.Count(got, job+stale) != 2 || strings.Contains(got, "sample-nightly") {
		t.Errorf("a notes file 2 days old: want %q in place of its lines:\n%s", stale, got)
	}
	must(t, os.Chmod(filepath.Join(notes, "mnemd.txt"), 0))
	if got := both(); strings.Contains(got, "mnemd's nightly") || strings.Count(got, job) != 2 || !strings.Contains(got, "▶ ") {
		t.Errorf("an unreadable notes file: want no note and the other lines:\n%s", got)
	}
	must(t, os.Chmod(filepath.Join(notes, "mnemd.txt"), 0o644))
	must(t, os.Chmod(notes, 0))
	t.Cleanup(func() { _ = os.Chmod(notes, 0o755) })
	if got := both(); strings.Contains(got, "mnemd's nightly") || strings.Count(got, job) != 2 || !strings.Contains(got, "▶ ") {
		t.Errorf("an unreadable notes directory: want no note and the other lines:\n%s", got)
	}
	must(t, os.Chmod(notes, 0o755))
	must(t, os.Remove(filepath.Join(w.dir, "state", "sdlc", "health", "jobs.tsv")))
	// with no epic open, the step names the worst measure the last health
	// run read for the repo, and its two readings (sdlc-h97f.9)
	w.write("north-star.md", "---\nkind: project/north-star\nproject: work\n---\n★ **the work ships**\n")
	w.bd("close", epic, bead, health, "--force")
	// a repo with the target that health has yet to read is not told to add it
	w.write("work/Makefile", "northstar-readings:\n\t@true\n")
	if want := "▶ plan · no epic is open  →  pick the next goal"; strings.Count(both(), want) != 2 {
		t.Errorf("the target and no readings yet: want %q in both banners:\n%s", want, both())
	}
	w.write("state/sdlc/health/readings.tsv", days(7)+"\t"+w.work+"\t"+starLine("lands as meant (%)", "5491", dirDown, days(7))+
		days(0)+"\t"+w.work+"\t"+starLine("lands as meant (%)", "12244", dirDown, ""))
	if want := "▶ plan · no epic is open; worst measure: lands as meant (%), 5491 to 12244  →  write the epic against it (/sdlc:epic)"; strings.Count(both(), want) != 2 {
		t.Errorf("no epic and a worst measure: want %q in both banners:\n%s", want, both())
	}
}

// At session start dk sees the ★, the recap and one ▶ line that reads as a
// calculation: the stage and the state sdlc saw, an arrow and the step. The
// epic, branch and PR lines stay in the whole report, whose ▶ lines are the
// same, and no output holds a why line. With no recap the page's Standing
// line stands in, and with neither the line is left out (sdlc-e940.3); with
// a recap it does not show (sdlc-e940.13). Under the ▶ lines, what waits on dk: "Todo: 2", linked to the RTM address
// on the page's Tasks line (sdlc-e940.6), and today's meeting that names
// the page's RTM tag, not its Prep line or an italic one (sdlc-e940.7).
func TestScenarioBannerStart(t *testing.T) {
	w, today := newWorld(t), time.Now()
	golden, err := os.ReadFile("testdata/banner-start.golden")
	must(t, err)
	w.env = append(w.env, "COLUMNS=126") // the ▶ lines fit on one line
	w.write("north-star.md", "---\nkind: project/north-star\nproject: work\n---\n★ **Acme pays every vendor once, on time.**\n")
	w.bd("create", "Pay each vendor once", "-t", "epic", "--id", "acme-1", "--force", "--description", "Goal: x.\nNorth Star measure: m", "--silent")
	w.bd("update", "acme-1", "--status", "in_progress")
	w.bd("create", "ledger check runs nightly", "--id", "acme-12", "--force", "--silent")
	w.bd("dep", "add", "acme-12", "acme-1", "--type", "parent-child") // bd takes no --parent beside --id
	prior := strings.TrimPrefix(transcripts(w.dir, w.work), w.dir+"/") + "/prior.jsonl"
	w.write(prior, `{"type":"system","subtype":"away_summary","content":"moved the ledger check to the nightly run.","timestamp":"2026-11-10T12:00:00Z"}`+"\n")
	pr7 := func(files, ci string) {
		view := fmt.Sprintf(`{"number":7,"title":"feat: x","headRefName":"feat","baseRefName":"main","statusCheckRollup":%s,"files":%s,"body":""}`, ci, files)
		w.write("gh/pr-view-7", view)
		w.write("gh/pr-list-open", "["+view+"]")
	}
	pr7(`[{"path":"cmd/x.go","additions":10}]`, `[{"status":"IN_PROGRESS","conclusion":""}]`)
	w.git("switch", "-q", "-c", "wip")
	w.write("work/main.go", "package main\n// wip\n")
	rtm := "https://www.rememberthemilk.com/app/#search/tag%3A%2Bacme"
	// with a recap, the page's Standing line does not show (sdlc-e940.13)
	w.write("pages"+w.work+".json", `{"path":"`+w.dir+`/vault/projects/work/_index.md","standing":{"date":"`+today.Format(time.DateOnly)+`","text":"the ledger runs nightly."},"tasks":{"text":"in [RTM](`+rtm+`)","links":[{"text":"RTM","target":"`+rtm+`"}]},`+
		`"owedCount":{"count":2,"tag":"+acme","asOf":"`+time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)+`"}}`)
	// today's Schedule names the client by the page's RTM tag, +acme, beside lines that are not its meetings
	w.write(strings.TrimPrefix(journalPage(w.dir+"/vault", time.Now()), w.dir+"/"), schedule("- **06:56** *Sunrise over Acme*\n- **09:00** Prep: Check-in with Acme\n- **11:00** Call with Globex\n- **14:00** Check-in with Acme\n"))
	steps := func(s string) []string {
		var out []string
		for l := range strings.Lines(s) {
			if strings.HasPrefix(l, "▶") {
				out = append(out, strings.TrimSpace(l))
			}
		}
		return out
	}
	// start sees the hook's shown banner and the whole report, and holds the
	// first ▶ line to want, the shown ▶ lines to the report's, and each
	// output to no why line
	start := func(state, want string) string {
		t.Helper()
		shown, agent := w.hook()
		shown = strings.TrimPrefix(escapes.ReplaceAllString(shown, ""), "\n")
		report, _ := w.sdlc("")
		if got := steps(shown); len(got) == 0 || got[0] != want || !slices.Equal(got, steps(report)) {
			t.Errorf("%s: want the first ▶ line %q, and the report's ▶ lines; shown:\n%s\nreport:\n%s", state, want, shown, report)
		}
		for _, out := range []string{shown, agent, report} {
			if strings.Contains(out, "why:") {
				t.Errorf("%s: a why line:\n%s", state, out)
			}
		}
		return shown
	}
	if shown := start("an open epic, PR and dirty branch", "▶ build · nothing in progress, acme-12 is ready  →  start acme-12: ledger check runs nightly"); shown != string(golden) {
		t.Errorf("want the golden banner:\n%s\ngot:\n%s", golden, shown)
	}
	if shown, agent := w.hook(); !strings.Contains(shown, "\n  \x1b]8;;"+rtm+"\aTodo: 2\x1b]8;;\a · 14:00 Check-in with Acme\n") || !strings.Contains(agent, "nightly\n  Todo: 2 · 14:00 Check-in with Acme\n") {
		t.Errorf("two open tasks and a meeting: want Todo: 2 linked to RTM under the ▶ line, the meeting beside it, and in the context:\n%q\ncontext:\n%s", shown, agent)
	}
	if report, _ := w.sdlc(""); !strings.Contains(report, "◼ Pay each vendor once") || !strings.Contains(report, "⎇ wip") || !strings.Contains(report, "◇ #7") {
		t.Errorf("the whole report lost its epic, branch or PR line:\n%s", report)
	}
	pr7(`[{"path":"CLAUDE.md","additions":1}]`, green) // CLAUDE.md, green: merged like any PR
	start("a green PR that changes CLAUDE.md", "▶ ship · #7 is green, no review pending  →  merge #7: sdlc merge 7")
	w.write("gh/pr-list-open", `[]`)
	w.bd("update", "acme-12", "--status", "in_progress", "--assignee", "other")
	start("a claimed bead", "▶ build · acme-12 is claimed by an agent  →  wait for acme-12: ledger check runs nightly")
	w.write("gh/run-list", `[{"databaseId":41,"conclusion":"failure"}]`)
	w.write("gh/run-view-41", `{"jobs":[{"name":"TestLedger","conclusion":"failure"}]}`)
	start("a red main", "▶ build · main is red  →  fix main: TestLedger fails")
	w.write("gh/run-list", `[]`)
	w.bd("close", "acme-12", "acme-1", "--force")
	// one health run, nothing a month old to compare: the step names no measure
	w.write("state/sdlc/health/readings.tsv", days(0)+"\t"+w.work+"\t"+starLine("lands as meant (%)", "5491", dirDown, ""))
	if _, agent := w.hook(); !strings.Contains(agent, "The next step's skill: /sdlc:epic\n") {
		t.Errorf("no epic: the context lost the step's skill:\n%s", agent)
	}
	start("no epic", "▶ plan · no epic is open  →  pick the next goal")
	// with no recap, the page's Standing line; with neither, no line
	must(t, os.Remove(filepath.Join(w.dir, prior)))
	w.write("pages"+w.work+".json", `{"path":"`+w.dir+`/vault/projects/work/_index.md","standing":{"date":"`+today.Format(time.DateOnly)+`","text":"the ledger runs nightly. Two epics are open."}}`)
	if shown := start("no recap", "▶ plan · no epic is open  →  pick the next goal"); !strings.Contains(shown, "★ Acme pays every vendor once, on time.\n  Standing ("+today.Format("01-02")+"): the ledger runs nightly.\n▶") {
		t.Errorf("no recap: want the Standing line second:\n%s", shown)
	}
	// a link in it shows its text, linked to the nug in strand (sdlc-e940.12)
	w.write("pages"+w.work+".json", `{"path":"`+w.dir+`/vault/projects/work/_index.md","standing":{"date":"`+today.Format(time.DateOnly)+`","text":"the ledger runs [nightly](projects/work/ledger.md). Two epics are open.","links":[{"text":"nightly","target":"projects/work/ledger.md"}]}}`)
	w.env = append(w.env, "STRAND_URL=")
	if shown, _ := w.hook(); !strings.Contains(shown, "Standing ("+today.Format("01-02")+"): the ledger runs \x1b]8;;"+nugLink(w.dir+"/vault/projects/work/ledger.md")+"\anightly\x1b]8;;\a.\n") {
		t.Errorf("a link in the Standing line: want its text linked to the nug:\n%q", shown)
	}
	w.env = w.env[:len(w.env)-1]
	w.write("pages"+w.work+".json", `{"path":"`+w.dir+`/vault/projects/work/_index.md"}`)
	if shown := start("no recap or standing", "▶ plan · no epic is open  →  pick the next goal"); strings.Count(shown, "\n") != 2 {
		t.Errorf("no recap or Standing line: want the ★ and ▶ lines alone:\n%s", shown)
	}
}

// A session in a folder bd does not track gets its page's banner (R52,
// R54): the ★ and the Next line, its date where a repo's stage goes, from
// what mnemd page-lines answers there. A nugbase folder answers from the
// page two folders up and a repo from its twin's; a folder with no page,
// or a headless session, prints nothing (sdlc-e940.1). Under the ▶ line,
// "Todo: N" when the page's RTM count is fresh and not zero; a count over
// 36 h old, or none for a Tasks line, is said to be unavailable, and why
// (sdlc-e940.6, sdlc-nryk). Beside it, today's meeting for the page's client
// (sdlc-e940.7). Between the ★ and the ▶ line, the folder's last recap,
// else the page's Standing line, else nothing (sdlc-e940.13).
func TestScenarioBannerFromPage(t *testing.T) {
	w := newWorld(t)
	now := time.Date(2026, 11, 12, 12, 0, 0, 0, time.Local) // the pages' lines are 2 days old
	w.env = append(w.env, "SDLC_NOW="+now.Format(time.RFC3339))
	folder, repo, bare := w.dir+"/vault/projects/acme/notes/deep", w.dir+"/code/acme/app", w.dir+"/vault/elsewhere"
	for _, d := range []string{folder, repo, bare} {
		must(t, os.MkdirAll(d, 0o755))
	}
	w.must(repo, "git", "init", "-q")
	w.write("pages"+folder+".json", fmt.Sprintf(acmeLines, w.dir+"/vault/projects/acme/_index.md"))
	w.write("pages"+repo+".json", fmt.Sprintf(twinLines, w.dir+"/vault/projects/acme/app/_index.md"))
	hook := func(dir string) (shown, agent string, printed bool) {
		t.Helper()
		out, err := w.run(dir, "", sdlcBin, "--hook")
		if err != nil || out == "" {
			if err != nil {
				t.Fatalf("--hook in %s: %v\n%s", dir, err, out)
			}
			return "", "", false
		}
		var h struct {
			SystemMessage      string `json:"systemMessage"`
			HookSpecificOutput struct {
				AdditionalContext string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		must(t, json.Unmarshal([]byte(out), &h))
		return escapes.ReplaceAllString(h.SystemMessage, ""), h.HookSpecificOutput.AdditionalContext, true
	}
	shown, agent, _ := hook(folder)
	for _, want := range []string{"★ Acme ships its draft", "▶ page · Next line of 11-10  →  send Acme the draft"} {
		if !strings.Contains(shown, want+"\n") || !strings.Contains(agent, want+"\n") {
			t.Errorf("a nugbase folder: want %q shown and in context:\n%s\ncontext:\n%s", want, shown, agent)
		}
	}
	if strings.Contains(shown, "Next (") {
		t.Errorf("a page has no stage:\n%s", shown)
	}
	// the context, not dk's banner, gets the page's read-first links, each a
	// file under the vault, and what dk owes (R55)
	if !strings.HasSuffix(agent, acmeNotes(w.dir+"/vault")) || strings.Contains(shown, "Read first") || strings.Contains(shown, "logo") {
		t.Errorf("a page with a Before you act section: want its links and Owed line in context only:\n%s\ncontext:\n%s", shown, agent)
	}
	if want := "  Todo: count unavailable (RTM's count is stamped " + time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC).Local().Format("01-02 15:04") + ", over 36 h old)\n"; !strings.Contains(shown, want) || !strings.Contains(agent, want) {
		t.Errorf("a count over 36 h old: want it unavailable and why:\n%s\ncontext:\n%s", shown, agent)
	}
	acme := fmt.Sprintf(acmeLines, w.dir+"/vault/projects/acme/_index.md")
	// between the ★ and the ▶ line, where the work stands: the folder's last
	// recap, else the first sentence of the page's Standing line; with
	// neither, no line (sdlc-e940.13)
	w.write("pages"+folder+".json", strings.Replace(acme, `"next":`, `"standing":{"date":"2026-11-10","text":"the draft is with Acme. They answer Friday."},"next":`, 1))
	if shown, agent, _ := hook(folder); !strings.Contains(shown, "★ Acme ships its draft\n  Standing (11-10): the draft is with Acme.\n▶ page · ") || !strings.Contains(agent, "\n  Standing (11-10): the draft is with Acme.\n▶") {
		t.Errorf("no recap and a Standing line: want its first sentence between the ★ and the ▶ line:\n%s\ncontext:\n%s", shown, agent)
	}
	away := strings.TrimPrefix(transcripts(w.dir, folder), w.dir+"/") + "/prior.jsonl"
	w.write(away, `{"type":"system","subtype":"away_summary","content":"sent Acme the draft.","timestamp":"2026-11-11T12:00:00Z"}`+"\n")
	if shown, _, _ := hook(folder); !strings.Contains(shown, "★ Acme ships its draft\n  Last time (11-11): sent Acme the draft.\n▶ page · ") || strings.Contains(shown, "Standing") {
		t.Errorf("a recap and a Standing line: want the recap alone:\n%s", shown)
	}
	must(t, os.Remove(filepath.Join(w.dir, away)))
	w.write("pages"+folder+".json", acme)
	if shown, _, _ := hook(folder); !strings.Contains(shown, "★ Acme ships its draft\n▶ page · ") {
		t.Errorf("neither a recap nor a Standing line: want no line between the ★ and the ▶ line:\n%s", shown)
	}
	// under it, today's meeting that names the client, by the page's folder
	// or its RTM tag, its end time dropped; a Prep line, an italic line, a
	// done one (✓), another client's meeting or no journal page leaves it
	// out (sdlc-e940.7)
	day := strings.TrimPrefix(journalPage(w.dir+"/vault", now), w.dir+"/")
	fresh := func(n string) string {
		return `"count":` + n + `,"tag":"+acme","asOf":"` + now.UTC().Format(time.RFC3339) + `"`
	}
	meeting := "- **10:19** Sent Acme the notes ✓ #client/acme\n- **15:00** Gym\n- **14:00–14:45** Check-in with [[entities/organization/acme|Acme]] #client/acme\n"
	for _, c := range []struct{ name, owed, day, line, note string }{
		{"two open tasks and a meeting", `"count":2,"tag":"+acme","asOf":"` + now.Add(-35*time.Hour).UTC().Format(time.RFC3339) + `"`, meeting, "send Acme the draft\n  Todo: 2 · 14:00 Check-in with Acme\n", ""},
		{"a meeting and no open task", fresh("0"), meeting, "send Acme the draft\n  14:00 Check-in with Acme\n", ""},
		{"no open task or meeting", fresh("0"), "- **15:00** Gym\n", "", ""},
		{"another client's meeting", fresh("0"), "- **14:00** Check-in with Globex\n", "", ""},
		// a person on the page's People line, by the name their nug gives or the short name the page gives, names the client; another subject's person or part of a name does not (sdlc-9jgy)
		{"a meeting with a person on the People line", fresh("0"), "- **13:00** Call with Doe\n- **14:00** Call with Jane Doe\n", "send Acme the draft\n  14:00 Call with Jane Doe\n", ""},
		{"a meeting by the page's short name", fresh("0"), "- **14:00** Lunch with [[entities/person/jane-doe|Jane]]\n", "send Acme the draft\n  14:00 Lunch with Jane\n", ""},
		{"a meeting with Bo Ray", fresh("0"), "- **14:00** Bo Ray: sign-off\n", "send Acme the draft\n  14:00 Bo Ray: sign-off\n", ""},
		{"another subject's person", fresh("0"), "- **14:00** Call with [[entities/person/pat-lee|Pat]]\n- **15:00** Bo's party\n- **16:00** Call with Jane Smith\n- **17:00** Call with Mary Jane\n- **18:00** Order a plain jane salad\n", "", ""},
		{"a Prep line and an italic line", fresh("0"), "- **06:56** *Sunrise over Acme*\n- **09:00** Prep: Check-in with Acme\n", "", ""},
		{"no journal page", fresh("0"), "", "", ""},
		{"no count", "", "", "send Acme the draft\n  Todo: count unavailable (mnemd could not read RTM's feed or its stamp)\n", ""},
		{"no tag, a meeting named by the folder", "", meeting, "send Acme the draft\n  14:00 Check-in with Acme\n", "Todo line left out: the page's Tasks line has no RTM link that names a tag"},
	} {
		page := strings.Replace(acme, `"count":2,"tag":"+acme","asOf":"2026-11-01T12:00:00Z"`, c.owed, 1)
		if c.owed == "" {
			page = strings.Replace(acme, `,"owedCount":{"count":2,"tag":"+acme","asOf":"2026-11-01T12:00:00Z"}`, "", 1)
		}
		if strings.HasPrefix(c.name, "no tag") {
			page = strings.ReplaceAll(page, "#search/tag%3A%2Bacme", "#list/1")
		}
		w.write("pages"+folder+".json", page)
		_ = os.Remove(w.dir + "/" + day)
		if c.day != "" {
			w.write(day, schedule(c.day))
		}
		shown, agent, _ := hook(folder)
		under := !strings.HasSuffix(shown, "draft\n") || strings.Contains(agent, "draft\n  ") // a line under the ▶ line
		if c.line != "" && (!strings.Contains(shown, c.line) || !strings.Contains(agent, c.line)) || c.line == "" && under || c.note != "" && !strings.Contains(agent, c.note) || c.note == "" && strings.Contains(agent, "Todo line left out") {
			t.Errorf("%s: want the line %q and the note %q:\n%s\ncontext:\n%s", c.name, c.line, c.note, shown, agent)
		}
	}
	_ = os.Remove(w.dir + "/" + day)
	// a link in the Next line shows its text as a link, a file under the
	// vault opening in strand as the ★ does, each whole on one wrapped line
	// that counts no escape; the context keeps the markdown (sdlc-e940.12)
	next := "dk sends [one note](https://example.com/x), then reads [the brief](projects/acme/brief.md) and [[projects/acme/people#Roles|who is who]]"
	w.write("pages"+folder+".json", strings.Replace(acme, `"text":"send Acme the draft"}`, `"text":"`+next+`","links":[{"text":"one note","target":"https://example.com/x"},{"text":"the brief","target":"projects/acme/brief.md"},{"text":"who is who","target":"projects/acme/people#Roles"}]}`, 1))
	w.env = append(w.env, "STRAND_URL=", "COLUMNS=46")
	out, err := w.run(folder, "", sdlcBin, "--hook")
	w.env = w.env[:len(w.env)-2]
	var h struct {
		SystemMessage      string `json:"systemMessage"`
		HookSpecificOutput struct {
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err == nil {
		err = json.Unmarshal([]byte(out), &h)
	}
	must(t, err)
	brief := nugLink(w.dir + "/vault/projects/acme/brief.md")
	people := nugLink(w.dir + "/vault/projects/acme/people.md")
	for _, want := range []string{"\x1b]8;;https://example.com/x\aone note\x1b]8;;\a", "\x1b]8;;" + brief + "\athe brief\x1b]8;;\a", "\x1b]8;;" + people + "\awho is who\x1b]8;;\a"} {
		if !strings.Contains(h.SystemMessage, want) || strings.Contains(h.SystemMessage, "](") || strings.Contains(h.SystemMessage, "[[") {
			t.Errorf("a link in the Next line: want %q whole and no markdown:\n%q", want, h.SystemMessage)
		}
	}
	for l := range strings.Lines(escapes.ReplaceAllString(h.SystemMessage, "")) {
		if n := utf8.RuneCountInString(strings.TrimSuffix(l, "\n")); n > 40 {
			t.Errorf("a line with a link is %d runes, wider than 40: %q", n, l)
		}
	}
	if !strings.Contains(h.HookSpecificOutput.AdditionalContext, "[one note](https://example.com/x)") {
		t.Errorf("the context keeps the Next line's markdown:\n%s", h.HookSpecificOutput.AdditionalContext)
	}
	// a page with neither adds nothing
	if shown, agent, _ := hook(repo); !strings.Contains(shown, "★ the app twin star\n") || strings.Contains(shown, "▶") || strings.Contains(agent, "Read first") || strings.Contains(agent, "Owed") {
		t.Errorf("a repo with a twin and no Next line: want its ★ and no ▶ line:\n%s\ncontext:\n%s", shown, agent)
	}
	w.write("pages"+repo+".json", fmt.Sprintf(bareLines, w.dir+"/vault/projects/acme/app/_index.md"))
	if shown, _, _ := hook(repo); !strings.Contains(shown, "★ north star missing!\n") || !strings.Contains(shown, "ship the app") {
		t.Errorf("a page with a Next line and no star: want north star missing!:\n%s", shown)
	}
	w.write("pages"+repo+".json", fmt.Sprintf(emptyLines, w.dir+"/vault/projects/acme/app/_index.md"))
	if shown, _, _ := hook(repo); !strings.Contains(shown, "★ north star missing!\n") {
		t.Errorf("a page with neither a star nor a Next line: want north star missing!:\n%s", shown)
	}
	if shown, _, printed := hook(bare); printed {
		t.Errorf("a folder with no page printed:\n%s", shown)
	}
	for _, env := range []string{"SDLC_HEADLESS=1", "CLAUDE_CODE_ENTRYPOINT=sdk-cli"} {
		w.env = append(w.env, env)
		if shown, _, printed := hook(folder); printed {
			t.Errorf("a headless session with %s printed:\n%s", env, shown)
		}
		w.env = w.env[:len(w.env)-1]
	}
}

// acmeNotes is what the context gets from acmeLines' page beside the
// report: its read-first links, under the vault or on the page itself,
// and what dk owes.
func acmeNotes(vault string) string {
	return "\nRead first, as the subject's page says:\n" +
		"- the brief: " + vault + "/projects/acme/brief.md\n" +
		"- who is who: " + vault + "/projects/acme/people.md\n" +
		"- the board: https://example.com/b\n" +
		"- the scope: " + vault + "/projects/acme/_index.md\n" +
		"Owed by dk (2026-11-09): the logo files\n"
}

// With a bot benched and a worktree holding unpushed commits, the banner
// dk is shown names neither and the session's context names both, on every
// session start, and nothing records what was shown (sdlc-kmjg.5). With no
// bot benched it says nothing of bots (sdlc-sow.6).
func TestScenarioBannerAsideForAgent(t *testing.T) {
	w := newWorld(t)
	w.epic()
	if quiet, err := w.sdlc(""); err != nil || strings.Contains(quiet, "cubic") || strings.Contains(quiet, "copilot") {
		t.Errorf("no bot benched: %v\n%s", err, quiet)
	}
	w.write("state/sdlc/benched.tsv", "cubic\t2999-10-23\tmonthly limit\n")
	w.git("worktree", "add", "-q", w.dir+"/held", "-b", "held", "main")
	w.must(w.dir+"/held", "git", "commit", "-q", "--allow-empty", "-m", "built, not shipped")
	bot := "cubic benched until 2999-10-23 (monthly limit): it resumes then, or sooner with flex capacity or credits on its plan at https://www.cubic.dev/settings/billing"
	held := "Not shipped: " + w.dir + "/held on held"
	// the repo's page has read-first links: the context gets the whole report, then them (R55)
	w.write("pages"+w.work+".json", fmt.Sprintf(acmeLines, w.dir+"/vault/projects/acme/_index.md"))
	ago := regexp.MustCompile(`last commit [^.]* ago`) // the clock moves between the two runs
	for _, at := range []string{"first", "again"} {
		shown, agent := w.hook()
		if strings.Contains(shown, "cubic") || strings.Contains(shown, "besides main") || strings.Contains(shown, "Read first") {
			t.Errorf("%s: dk's banner names a bot, a leftover or the page's links:\n%s", at, shown)
		}
		if !strings.Contains(agent, bot) || !strings.Contains(agent, held) {
			t.Errorf("%s: the context lacks the bot or the worktree:\n%s\nwant %q and %q", at, agent, bot, held)
		}
		words := func(s string) string { return strings.Join(strings.Fields(ago.ReplaceAllString(s, "")), " ") } // the context wraps at 80, the report at the terminal's width
		if report, _ := w.sdlc(""); !strings.HasPrefix(words(agent), words(report)) || !strings.HasSuffix(agent, acmeNotes(w.dir+"/vault")) {
			t.Errorf("%s: want the whole report, then the page's links:\n%s\nreport:\n%s", at, agent, report)
		}
	}
	if _, err := os.Stat(w.dir + "/state/sdlc/seen.tsv"); !os.IsNotExist(err) {
		t.Errorf("seen.tsv written: %v", err)
	}
}

// A session start files no item a PR. Once a week it files one digest in
// dk's review queue, written by a model over the PRs merged since the last
// that change a rule, each sentence linked to its PR; none when the model
// keeps no change. No banner, nor the session's context, lists a rule line.
// A digest that fails files nothing and marks nothing seen, is named in
// the context and is filed at the next session start (R12). The next digest
// run deletes each digest dk ticked or declined, keeps one he has not
// touched, and a session start shows him a declined one and his reason,
// once.
func TestScenarioBannerRules(t *testing.T) {
	w := newWorld(t)
	w.epic()
	state, queue := w.dir+"/state/sdlc/", w.dir+"/vault/logs/review/"
	tip := func() string { return strings.TrimSpace(w.git("rev-parse", "origin/main")) }
	marked := func() string { b, _ := os.ReadFile(state + "rules.seen"); return string(b) }
	items := func() []string { e, _ := filepath.Glob(queue + "*.md"); return e }
	push := func(msg string, files map[string]string) {
		t.Helper()
		for path, body := range files {
			w.write("work/"+path, body)
		}
		w.git("add", "-A")
		w.git("commit", "-q", "-m", msg)
		w.git("push", "-q", "origin", "main")
	}
	pr := func(n int, body string) {
		w.write(fmt.Sprintf("gh/pr-view-%d", n), fmt.Sprintf(`{"url":"https://github.com/o/work/pull/%d","title":"feat: rule %d","body":%q}`, n, n, body))
	}
	// the model answers $WORLD/digest-reply, keeps its prompt, and fails with $WORLD/model-fails
	w.script("claude", noPlugins+`[ "$1" = "-p" ] || exit 0
cat > "$WORLD/digest-prompt"
[ -e "$WORLD/model-fails" ] && exit 1
cat "$WORLD/digest-reply"`)
	reply := func(sentences map[int]string) {
		c := make([]string, 0, len(sentences))
		for n, s := range sentences {
			c = append(c, fmt.Sprintf(`{"pr":"https://github.com/o/work/pull/%d","sentence":%q}`, n, s))
		}
		w.write("digest-reply", "Here it is:\n{\"changes\":["+strings.Join(c, ",")+"]}\n")
	}
	due := func() {
		w.write("state/sdlc/rules.digest", time.Now().Add(-8*24*time.Hour).UTC().Format(time.RFC3339)+"\n")
	}
	// digest is a session start a week after the last digest, and the
	// digest it starts, run to its end: the digest's time moved on, or why
	// it failed written down anew
	digest := func() (agent string) {
		t.Helper()
		due()
		start := time.Now()
		was, _ := os.ReadFile(state + "rules.digest")
		_, agent = w.hook()
		for end := time.Now().Add(40 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			now, _ := os.ReadFile(state + "rules.digest")
			if f, err := os.Stat(state + "rules.digest.failed"); err == nil && f.ModTime().After(start) || !bytes.Equal(now, was) {
				if l, err := os.Open(state + "locks/rules-digest.lock"); err == nil { // wait for the digest to let go
					_ = syscall.Flock(int(l.Fd()), syscall.LOCK_EX)
					_ = l.Close()
				}
				return agent
			}
		}
		t.Fatalf("the digest did not end")
		return ""
	}
	if shown, _ := w.hook(); len(items()) > 0 || strings.Contains(shown, "Merge what is green") {
		t.Errorf("no seen commit yet, yet an item filed: %v\n%s", items(), shown)
	}
	if !strings.HasSuffix(marked(), "\t"+tip()+"\n") || !exists(state+"rules.digest") {
		t.Fatalf("session start did not record main and the digest's start: %q", marked())
	}
	before := tip()
	push("feat: R1 says merge what is green (#7)", map[string]string{"SPEC.md": "# S\n\n**R1.** Merge what is green.\n"})
	push("docs: prose (#17)", map[string]string{"README.md": "prose\n"})
	pr(7, "Merging now waits for green CI, so a red PR stays open.\n\nMeets: R1.")
	// a week not yet out: nothing filed, nothing marked, no rule line shown
	shown, agent := w.hook()
	for _, s := range []string{shown, agent} {
		if strings.Contains(s, "Merge what is green") || strings.Contains(s, "R1") {
			t.Errorf("session start lists a rule line:\n%s", s)
		}
	}
	if len(items()) > 0 || !strings.HasSuffix(marked(), "\t"+before+"\n") {
		t.Errorf("a digest not due filed %v or marked %q", items(), marked())
	}
	reply(map[int]string{7: "Claude now merges a change only once its checks pass, so a broken change stays open."})
	digest()
	got := items()
	if len(got) != 1 || !strings.HasSuffix(marked(), "\t"+tip()+"\n") || exists(state+"rules.digest.failed") {
		t.Fatalf("the digest: %v, seen %q", got, marked())
	}
	item, _ := os.ReadFile(got[0])
	_, body, _ := strings.Cut(string(item), "\n## What changes")
	body = strings.ReplaceAll("## What changes"+body, time.Now().Format("Jan 2"), "<date>")
	golden, err := os.ReadFile("testdata/review-item.golden")
	must(t, err)
	if body != string(golden) {
		t.Errorf("the digest:\n%s\nwant testdata/review-item.golden:\n%s", body, golden)
	}
	prompt, _ := os.ReadFile(w.dir + "/digest-prompt")
	if !strings.Contains(string(prompt), "Merging now waits for green CI") || !strings.Contains(string(prompt), "+**R1.** Merge what is green.") || strings.Contains(string(prompt), "pull/17") {
		t.Errorf("the model was not given the rule PR alone:\n%s", prompt)
	}
	must(t, os.Remove(got[0]))
	// each failure files nothing, keeps seen, is named at the next session
	// start, and that start files the digest
	for i, c := range []struct {
		name string
		fail func(n int) (undo func())
	}{
		{"the model fails", func(int) func() {
			w.write("model-fails", "")
			return func() { must(t, os.Remove(w.dir+"/model-fails")) }
		}},
		{"the model's JSON holds no changes", func(int) func() {
			w.write("digest-reply", `{"error":"unable to summarize"}`)
			return func() {}
		}},
		{"GitHub hangs", func(n int) func() {
			w.script("gh", fmt.Sprintf(`[ "$1 $2 $3" = "pr view %d" ] && sleep 30`, n)+"\n"+fakes["gh"])
			env := w.env
			w.env = append(slices.Clone(env), "SDLC_SOURCE_WAIT=3s") // the digest's wait for one PR, 9s, runs out
			return func() { w.script("gh", fakes["gh"]); w.env = env }
		}},
		{"the write refused", func(int) func() {
			w.write("refine-refuses", "")
			return func() { must(t, os.Remove(w.dir+"/refine-refuses")) }
		}},
		{"the PR unread", func(n int) func() {
			must(t, os.Remove(fmt.Sprintf("%s/gh/pr-view-%d", w.dir, n)))
			return func() {}
		}},
	} {
		n := 8 + i
		push(fmt.Sprintf("feat: bullet %d is a rule (#%d)", n, n), map[string]string{"AGENTS.md": fmt.Sprintf("# A\n\n- Bullet %d.\n", n)})
		pr(n, fmt.Sprintf("Bullet %d is a rule now.", n))
		reply(map[int]string{n: fmt.Sprintf("Claude now does thing %d, so you see it.", n)})
		was := marked()
		undo := c.fail(n)
		digest()
		undo()
		if !digestDueIn(t, state) {
			t.Errorf("%s: a failed digest is not due at the next session start", c.name)
		}
		if len(items()) > 0 || marked() != was || !exists(state+"rules.digest.failed") {
			t.Errorf("%s: want no item, seen kept and the failure kept: %v, seen %q", c.name, items(), marked())
		}
		pr(n, fmt.Sprintf("Bullet %d is a rule now.", n))
		reply(map[int]string{n: fmt.Sprintf("Claude now does thing %d, so you see it.", n)})
		agent := digest()
		if !strings.Contains(agent, "The weekly digest of rule changes for dk failed") {
			t.Errorf("%s: the next session start does not say the digest failed:\n%s", c.name, agent)
		}
		got := items()
		if len(got) != 1 || !strings.HasSuffix(marked(), "\t"+tip()+"\n") || exists(state+"rules.digest.failed") {
			t.Fatalf("%s: the next digest: %v, seen %q", c.name, got, marked())
		}
		if b, _ := os.ReadFile(got[0]); !strings.Contains(string(b), fmt.Sprintf("thing %d, so you see it. ([work PR %d](https://github.com/o/work/pull/%d))", n, n, n)) {
			t.Errorf("%s: the item:\n%s", c.name, b)
		}
		must(t, os.Remove(got[0]))
	}
	// a sentence with jargon, or for a PR not given, is dropped; the rest are filed
	push("feat: bullet 30 is a rule (#30)", map[string]string{"AGENTS.md": "# A\n\n- Bullet 30.\n"})
	push("feat: bullet 31 is a rule (#31)", map[string]string{"AGENTS.md": "# A\n\n- Bullet 31.\n"})
	push("feat: bullet 32 is a rule (#32)", map[string]string{"AGENTS.md": "# A\n\n- Bullet 32.\n"})
	for _, n := range []int{30, 31, 32} {
		pr(n, fmt.Sprintf("Bullet %d is a rule now.", n))
	}
	w.write("digest-reply", `{"changes":[{"pr":"https://github.com/o/work/pull/30","sentence":"Answers now list the top-3 hits, in utf-8."},`+
		`{"pr":"https://github.com/o/work/pull/31","sentence":"R1 now says so."},{"pr":"https://github.com/o/work/pull/32","sentence":"Bead sdlc-o26h shipped."},`+
		`{"pr":"https://github.com/o/work/pull/99","sentence":"Something new."}]}`)
	digest()
	got = items()
	if len(got) != 1 || !strings.HasSuffix(marked(), "\t"+tip()+"\n") {
		t.Fatalf("a reply with bad sentences: %v, seen %q", got, marked())
	}
	if b, _ := os.ReadFile(got[0]); !strings.Contains(string(b), "top-3 hits, in utf-8.") || strings.Contains(string(b), "R1") || strings.Contains(string(b), "sdlc-o26h") || strings.Contains(string(b), "Something new") {
		t.Errorf("the bad sentences are not dropped, or the good one with them:\n%s", b)
	}
	must(t, os.Remove(got[0]))
	// a repo whose PR cannot be read is skipped and named; the others are filed
	other := w.dir + "/other"
	w.must(w.dir, "git", "init", "-q", "--bare", "-b", "main", other+".git")
	w.must(w.dir, "git", "clone", "-q", other+".git", other)
	w.write("other/SPEC.md", "# S\n\n**R1.** Old.\n")
	w.must(other, "git", "add", "-A")
	w.must(other, "git", "commit", "-q", "-m", "first")
	w.must(other, "git", "push", "-q", "origin", "main")
	otherSeen := strings.TrimSpace(w.must(other, "git", "rev-parse", "HEAD"))
	w.write("other/SPEC.md", "# S\n\n**R1.** New.\n")
	w.must(other, "git", "commit", "-q", "-am", "feat: R1 changes (#99)")
	w.must(other, "git", "push", "-q", "origin", "main")
	w.write("state/sdlc/rules.seen", marked()+other+"/.git\t"+otherSeen+"\n")
	push("feat: bullet 21 is a rule (#21)", map[string]string{"AGENTS.md": "# A\n\n- Bullet 21.\n"})
	pr(21, "Bullet 21 is a rule now.")
	reply(map[int]string{21: "Claude now does thing 21, so you see it."})
	digest()
	agent = digest() // a week on, the other repo is still unread
	if got := items(); len(got) != 1 || !strings.Contains(marked(), other+"/.git\t"+otherSeen+"\n") || !strings.Contains(marked(), w.work+"/.git\t"+tip()+"\n") {
		t.Errorf("one unreadable repo: %v, seen %q", got, marked())
	}
	if !strings.Contains(agent, "The weekly digest of rule changes for dk failed: other: PR #99") {
		t.Errorf("the unreadable repo is not named:\n%s", agent)
	}
	for _, f := range items() {
		must(t, os.Remove(f))
	}
	w.write("state/sdlc/rules.seen", w.work+"/.git\t"+tip()+"\n")
	// a week whose changes dk would not notice files nothing, and marks them read
	push("feat: bullet 20 is a rule (#20)", map[string]string{"AGENTS.md": "# A\n\n- Bullet 20.\n"})
	pr(20, "Bullet 20 is a rule now.")
	reply(nil)
	digest()
	if len(items()) > 0 || !strings.HasSuffix(marked(), "\t"+tip()+"\n") || exists(state+"rules.digest.failed") {
		t.Errorf("a digest the model keeps nothing of: %v, seen %q", items(), marked())
	}
	question := func(title, accept, reason string) {
		w.write("vault/logs/review/"+title+".md", "---\nfiler: 'sdlc'\naccept: "+accept+"\nreason: '"+reason+"'\n---\n")
	}
	question("week one", "true", " ")
	question("week two", "false", "undo the green CI wait")
	question("week three", "false", " ")
	digest()
	if got := items(); len(got) != 1 || got[0] != queue+"week three.md" || exists(state+"rules.digest.failed") {
		t.Errorf("after the next digest run, want the untouched question alone: %v", got)
	}
	want := `You declined "week two", which asks for an undo: undo the green CI wait`
	shown, agent = w.hook()
	for _, s := range []string{shown, agent} {
		if !strings.Contains(strings.Join(strings.Fields(s), " "), want) || strings.Contains(s, "week one") {
			t.Errorf("want %s in:\n%s", want, s)
		}
	}
	if shown, _ := w.hook(); strings.Contains(shown, "week two") {
		t.Errorf("the decline is shown twice:\n%s", shown)
	}
}

// digestDueIn reports whether the digest recorded in state is a week old.
func digestDueIn(t *testing.T, state string) bool {
	t.Helper()
	b, _ := os.ReadFile(state + "rules.digest")
	last, err := time.Parse(time.RFC3339, strings.TrimSpace(string(b)))
	return err == nil && time.Since(last) >= digestEvery
}

// --vault names the vault: a session at its root opens on dk's daily brief.
func TestScenarioVaultOpensOnDailyBrief(t *testing.T) {
	w := newWorld(t)
	w.env = append(w.env, "SDLC_NOW="+time.Date(2026, 11, 12, 12, 0, 0, 0, time.Local).Format(time.RFC3339)) // the Next line is 2 days old
	const brief = "If dk says good morning or this is the day's first session, read projects/dk/daily-brief.md"
	// a vault bd tracks lists each subject's Next too (sdlc-fvs1)
	w.write("work/projects/acme/_index.md", "---\nid: abc123abc123\n---\n")
	w.write("pages"+w.work+"/projects/acme.json", `{"id":"abc123abc123","path":"`+w.work+`/projects/acme/_index.md","next":{"date":"2026-11-10","text":"send Acme the draft"}}`)
	if got, err := w.sdlc("", "--hook", "--vault", w.work); err != nil || !strings.Contains(got, brief) || !strings.Contains(got, "- acme (page abc123abc123), Next dated 11-10: send Acme the draft") {
		t.Errorf("at the vault's root: got %v\n%s", err, got)
	}
	if got, err := w.sdlc("", "--hook", "--vault", w.dir); err != nil || strings.Contains(got, brief) {
		t.Errorf("away from the vault: got %v\n%s", err, got)
	}
}

// A session at the vault root or in the home dir gets, in its context,
// each subject page's Next line, newest date first, at most 14 under one
// heading; the vault root also shows the daily brief's ★ and gives its
// instruction (R12). A face page, a page under archive/ or inquiries/, one
// with no Next is left out, and one whose page-lines fails or hangs is
// named as not read; a line over 7 days old gives its age, and one whose
// task is closed says so (sdlc-nryk); a headless run gets nothing
// (sdlc-fvs1).
func TestScenarioStartListsNext(t *testing.T) {
	w := newWorld(t)
	w.env = append(w.env, "SDLC_NOW="+time.Date(2026, 11, 24, 12, 0, 0, 0, time.Local).Format(time.RFC3339))
	vault := w.dir + "/vault"
	page := func(folder, id, date, next string) {
		t.Helper()
		must(t, os.MkdirAll(vault+"/"+folder, 0o755))
		w.write("vault/"+folder+"/_index.md", "---\nid: "+id+"\n---\n")
		lines := `{"id":"` + id + `","path":"` + vault + "/" + folder + `/_index.md"`
		if next != "" {
			lines += `,"next":{"date":"` + date + `","text":"` + next + `"}`
		}
		w.write("pages"+vault+"/"+folder+".json", lines+"}")
	}
	hook := func(dir string, env ...string) (shown, agent, raw string) {
		t.Helper()
		cmd := reaped(t, exec.Command(sdlcBin, "--hook"))
		cmd.Dir, cmd.Env = dir, append(slices.Clone(w.env), env...)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("--hook in %s: %v\n%s", dir, err, out)
		}
		if len(out) == 0 {
			return "", "", ""
		}
		var h struct {
			SystemMessage      string `json:"systemMessage"`
			HookSpecificOutput struct {
				AdditionalContext string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		must(t, json.Unmarshal(out, &h))
		return escapes.ReplaceAllString(h.SystemMessage, ""), h.HookSpecificOutput.AdditionalContext, string(out)
	}
	const brief = "If dk says good morning or this is the day's first session, read projects/dk/daily-brief.md"
	// no subject page holds a Next: the vault root gets R12's star and
	// instruction alone, and the home dir nothing
	page("projects/quiet", "aaa000aaa000", "", "")
	shown, agent, _ := hook(vault)
	if shown != "\n▌ ★ dk: daily brief\n" || !strings.HasPrefix(agent, "▌ ★ dk: daily brief\n\n"+brief) || strings.Contains(agent, "Next steps") || strings.Contains(shown+agent, "▶") {
		t.Errorf("vault root, no Next: want the daily brief's ★ and instruction alone:\n%q\ncontext:\n%s", shown, agent)
	}
	if _, _, raw := hook(w.dir); raw != "" {
		t.Errorf("home dir, no Next: want nothing, got %s", raw)
	}
	page("projects/dk/sdlc", "ecc0b3aa662b", "2026-11-22", "dk decides whether to keep or cut the two review bots on GitHub, cubic and copilot. Then the sweep resumes.")
	page("projects/lifund", "dc1f03a6b1d6", "2026-11-17", "Start with the plankton plan: read the spec draft (written 11-17, not yet read by dk; vendor status is not in it yet), then run the sign-in and Neon test on Cloudflare Workers.")
	page("areas/mom", "9ddd0388bf12", "2026-11-13", "dk retries Vrbo support (RTM task 1240000002).")
	w.write("vault/logs/feeds/sigint/acme/sigint-acme-rtm-2026-11.md", rtmMonth)
	page("projects/acme/archive/old", "bbb000bbb000", "2026-11-30", "an archived Next")
	page("projects/acme/inquiries/q", "ccc000ccc000", "2026-11-30", "an inquiry's Next")
	page("projects/broken", "ddd000ddd000", "2026-11-30", "a page mnemd cannot read")
	w.write("pages"+vault+"/projects/broken.fail", "")
	page("projects/slow", "eee000eee000", "2026-11-30", "a page mnemd takes too long to read")
	w.write("pages"+vault+"/projects/slow.hang", "")
	w.env = append(w.env, "SDLC_SOURCE_WAIT=3s") // the hung page's 6s runs past the wait
	w.write("pages"+vault+"/projects.json", `{"id":"fff000fff000","path":"`+vault+`/projects/_index.md","next":{"date":"2026-11-30","text":"the face page's Next"}}`)
	w.write("vault/projects/_index.md", "---\nid: fff000fff000\n---\n")
	w.write("pages"+vault+"/areas.json", `{"id":"fff111fff111","path":"`+vault+`/areas/_index.md","next":{"date":"2026-11-30","text":"the face page's Next"}}`)
	w.write("vault/areas/_index.md", "---\nid: fff111fff111\n---\n")
	const lines = "\nNext steps from dk's subject pages, newest date first (3 of 3 shown). Open a page with mnemd recall --id <id>.\n" +
		"- dk/sdlc (page ecc0b3aa662b), Next dated 11-22: dk decides whether to keep or cut the two review bots on GitHub, cubic and copilot.\n" +
		"- lifund (page dc1f03a6b1d6), Next dated 11-17: Start with the plankton plan: read the spec draft (written 11-17, not yet read by dk; vendor status is not in it yet), then run the sign-in and Neon test on Cloudflare Workers.\n" +
		"- mom (page 9ddd0388bf12), Next dated 11-13, stale: 11 days old: RTM task 1240000002 was completed 11-20, so the page needs its next step.\n" +
		"Subject pages that could not be read: broken, slow.\n"
	shown, agent, _ = hook(vault)
	if !strings.HasSuffix(agent, lines) || !strings.Contains(agent, brief) || shown != "\n▌ ★ dk: daily brief\n" {
		t.Errorf("vault root: want the daily brief and the subjects' Next lines:\n%q\ncontext:\n%s\nwant suffix:\n%s", shown, agent, lines)
	}
	if shown, agent, _ := hook(w.dir); shown != "" || agent != lines {
		t.Errorf("home dir: want the same lines in context alone:\n%q\ncontext:\n%s", shown, agent)
	}
	if _, _, raw := hook(vault, "SDLC_HEADLESS=1"); raw != "" {
		t.Errorf("headless at the vault root: want nothing, got %s", raw)
	}
	must(t, os.Remove(w.dir+"/pages"+vault+"/projects/slow.hang")) // its wait is shown; the rest need not pay it
	w.env = w.env[:len(w.env)-1]
	// 20 subjects with a Next: the 14 newest, ties by folder name
	for i := range 16 {
		page(fmt.Sprintf("areas/s%02d", i), fmt.Sprintf("%012d", i), fmt.Sprintf("2026-10-%02d", 10+i/2), "step.")
	}
	_, agent, _ = hook(w.dir)
	var got []string
	for l := range strings.SplitSeq(strings.TrimSpace(agent), "\n") {
		if strings.HasPrefix(l, "Subject pages") {
			continue
		}
		got = append(got, strings.SplitN(l, " (", 2)[0])
	}
	want := []string{"Next steps from dk's subject pages, newest date first", "- slow", "- dk/sdlc", "- lifund", "- mom",
		"- s14", "- s15", "- s12", "- s13", "- s10", "- s11", "- s08", "- s09", "- s06", "- s07"}
	if !slices.Equal(got, want) || !strings.Contains(agent, "(14 of 20 shown)") {
		t.Errorf("20 subjects: want the heading, 14 of 20, and the 14 newest:\n%s", agent)
	}
}
