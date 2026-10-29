package main

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// The North Star, found through mnemd by kind and project, is shown whole,
// wrapped under its first word, each line a link to its note when styled;
// the epic counts its beads merged, in review and to build, with no stage
// strip; the next step has its stage and why; a bot's pace comes after the
// next step, not in the head; plain output has no escape codes and
// NO_COLOR keeps only bold.
func TestBanner(t *testing.T) {
	star := fakeNorthStar(t)
	e := &epicView{id: "e-1", title: "Ship it", merged: 1, review: 4, build: 5}
	v := view{star: star, epic: e, recap: "Last time: built it", work: work{branch: "main"}, next: step{stage: "build", do: "write x", why: "it is ready", skill: "sdlc:task"}}
	got := banner(v, plain, 24)
	want := "▌ ★ sdlc keeps every\n▌   session and agent\n▌   pointed at dk's goal\n\n◼ Ship it (1 merged · 4 in review · 5 to build) e-1\n  Last time: built it\n\n▶ Next (build): write x · /sdlc:task\n  why: it is ready\n"
	if got != want {
		t.Errorf("plain banner\n got %q\nwant %q", got, want)
	}
	v.pace = []string{"copilot: 50% of quota used, 8% of the month gone; out by about the 6th"}
	if got, want := banner(v, plain, 80), "  why: it is ready\n\n~ copilot: 50% of quota used, 8% of the month gone; out by about the 6th\n"; !strings.HasSuffix(got, want) {
		t.Errorf("pace line\n got %q\nwant suffix %q", got, want)
	}
	v.pace = nil
	// each open epic with the first sentence of its ## Goal, and a bead with
	// no open epic named; an epic with no ## Goal has no line
	v.recap, e.goal = "", "dk sees each epic."
	v.epics = []epicView{
		{id: "e-2", title: "Later", goal: goal("Charter: nug 1a\n\n## Goal\n\ndk can\nfind it. Then more.\n\nNorth Star measure: m\n")},
		{id: "e-3", title: "Bare", goal: goal("Goal: inline, not a heading.\n")},
	}
	v.drift = []bead{{ID: "b-9", Title: "Stray"}}
	if got, want := banner(v, plain, 80), "◼ Ship it (1 merged · 4 in review · 5 to build) e-1\n  dk sees each epic.\n\n◼ Later e-2\n  dk can find it.\n◼ Bare e-3\nOther open work\n○ Stray b-9\n\n▶"; !strings.Contains(got, want) {
		t.Errorf("open epics and drift\n got %q\nwant %q", got, want)
	}
	if got := banner(v, bold, 80); strings.Contains(got, "38;5;") || !strings.Contains(got, "\033[1mNext (build):") {
		t.Errorf("bold banner should only embolden: %q", got)
	}
	if got := banner(v, color, 24); strings.Count(got, "\x1b]8;;"+star.url+"\a") != 3 {
		t.Errorf("each North Star line should link to its note: %q", got)
	}
	// each bead ID links to it in strand, in this repo, as the status line writes it
	t.Setenv("STRAND_URL", "")
	v.repo = "/p/dk/my repo"
	got = banner(v, color, 80)
	for _, id := range []string{"e-1", "e-2", "e-3", "b-9"} {
		if want := "\x1b]8;;http://127.0.0.1:7777/?repo=%2Fp%2Fdk%2Fmy%20repo&bead=" + id + "\a" + id + "\x1b]8;;\a"; !strings.Contains(got, want) {
			t.Errorf("bead %s should link to strand: %q", id, got)
		}
	}
	// & and + in the path stay inside the repo value
	if got, want := strand("/p/a&b+c", "e-1"), "http://127.0.0.1:7777/?repo=%2Fp%2Fa%26b%2Bc&bead=e-1"; got != want {
		t.Errorf("strand should escape the repo as a query value\n got %q\nwant %q", got, want)
	}
	t.Setenv("STRAND_URL", "http://s:1")
	if got := banner(v, color, 80); !strings.Contains(got, "\x1b]8;;http://s:1/?repo=") {
		t.Errorf("STRAND_URL should set strand's address: %q", got)
	}
	if got := banner(v, plain, 80); strings.Contains(got, "\x1b") {
		t.Errorf("plain banner should print no escape: %q", got)
	}
	if got := banner(v, color, 80); !strings.Contains(got, "\033[38;5;179m▶") {
		t.Errorf("color banner should paint the mark gold: %q", got)
	}
}

// A loose bead with an open PR shows once, carrying the PR, and the PR is
// not listed again; no line says "(no open epic)".
func TestBannerLooseBeadPR(t *testing.T) {
	v := view{star: link{text: "s"}, work: work{branch: "main"}, drift: []bead{{ID: "b-1", Title: "Loose"}, {ID: "b-2", Title: "Bare"}}, prs: []pr{{Number: 155, Title: "feat: loose", Branch: "b-1-loose"}, {Number: 9, Title: "feat: x"}}}
	want := "▌ ★ s\n\nOther open work\n○ Loose b-1 · #155 CI running\n○ Bare b-2\n\n◇ #9 feat: x · CI running\n"
	if got := banner(v, plain, 80); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	v.prs[0].URL = "https://github.com/o/r/pull/155"
	if got := banner(v, color, 80); !strings.Contains(got, " · \x1b]8;;https://github.com/o/r/pull/155\a#155\x1b]8;;\a CI") {
		t.Errorf("the loose bead's PR number should link to GitHub: %q", got)
	}
}

// Open PRs and a source that could not answer sit between the epic and the
// next step; with no epic open, the banner still names the next step.
func TestBannerPRsAndNotes(t *testing.T) {
	v := view{star: link{text: "s"}, work: work{branch: "b", changed: 2, pending: 1}, prs: []pr{{Number: 9, Title: "feat: x"}}, notes: []string{"GitHub unavailable: no answer in 3s"}, next: step{stage: "discover", do: "open an epic", why: "none is open"}}
	want := "▌ ★ s\n\n⎇ b · changed files: 2 · commits not pushed: 1\n◇ #9 feat: x · CI running\n! GitHub unavailable: no answer in 3s\n\n▶ Next (discover): open an epic\n  why: none is open\n"
	if got := banner(v, plain, 80); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	v.work.changed = 0
	if got := banner(v, plain, 80); !strings.Contains(got, "⎇ b · commits not pushed: 1\n") {
		t.Errorf("a zero count should not show: %q", got)
	}
	// Each PR says how long it has been open (sdlc-sow.34).
	v.prs[0].CreatedAt = time.Now().Add(-50 * time.Hour)
	if got := banner(v, plain, 80); !strings.Contains(got, "◇ #9 feat: x · CI running · open 2d\n") {
		t.Errorf("a PR open two days: %q", got)
	}
	now := time.Now()
	for open, want := range map[time.Duration]string{30 * time.Minute: " · open under 1h", 5 * time.Hour: " · open 5h", 49 * time.Hour: " · open 2d"} {
		if got := age(pr{CreatedAt: now.Add(-open)}, now); got != want {
			t.Errorf("open %s: got %q, want %q", open, got, want)
		}
	}
	v.prs[0].URL = "https://github.com/o/r/pull/9"
	if got := banner(v, plain, 80); strings.Contains(got, "\x1b") {
		t.Errorf("plain banner should print no escape: %q", got)
	}
	if got := banner(v, color, 80); !strings.Contains(got, "◇ \x1b]8;;https://github.com/o/r/pull/9\a#9\x1b]8;;\a feat: x") {
		t.Errorf("the PR number should link to GitHub: %q", got)
	}
}

// A repo with no remote has no GitHub to read: no PRs, and no note saying so.
func TestNoRemote(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if _, err := command(t.Context(), "git", "init", "-q", dir); err != nil {
		t.Fatal(err)
	}
	if g := <-readGitHub(t.Context()); g.note != "" || g.mergedNote != "" || g.prs != nil {
		t.Errorf("got %+v, want nothing", g)
	}
}

// With no epic open, the banner still shows the last session's recap.
func TestBannerRecapWithoutEpic(t *testing.T) {
	v := view{star: link{text: "s"}, recap: "Last time (10-09): shipped", work: work{branch: "main"}, next: step{stage: "discover", do: "dk names the next epic's goal", why: "no epic is open"}}
	want := "▌ ★ s\n\n  Last time (10-09): shipped\n\n▶ Next (discover): dk names the next epic's goal\n  why: no epic is open\n"
	if got := banner(v, plain, 80); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// The banner dk sees is at most seven lines, each clipped to the width: the
// other epics and loose beads are left to the session's context, the PRs
// that do not fit are counted, and every note after the first is counted.
func TestShortBanner(t *testing.T) {
	long := strings.Repeat("word ", 40)
	v := view{
		star:  link{text: long},
		epic:  &epicView{id: "e-1", title: long, merged: 13, build: 2},
		recap: "Last time (10-18): " + long,
		epics: []epicView{{id: "e-2", title: "Later"}},
		drift: []bead{{ID: "b-9", Title: "Stray"}},
		work:  work{branch: "b", pending: 1},
		prs:   []pr{{Number: 231}, {Number: 9}, {Number: 10}, {Number: 11}, {Number: 12}},
		notes: []string{long, "#219 merged with a finding unanswered"},
		pace:  []string{"copilot: out by the 6th"},
		stale: "sdlc was updated",
		next:  step{stage: "build", do: long, why: long},
	}
	for _, width := range []int{34, 50} { // termWidth is never under 34
		for _, l := range strings.Split(short(v, plain, width), "\n") {
			if n := utf8.RuneCountInString(l); n > width {
				t.Errorf("line of %d runes is wider than %d: %q", n, width, l)
			}
		}
	}
	got := short(v, plain, 60)
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 7 {
		t.Errorf("want 7 lines, got %d: %q", len(lines), got)
	}
	for _, l := range lines {
		if n := utf8.RuneCountInString(l); n > 60 {
			t.Errorf("line of %d runes is wider than 60: %q", n, l)
		}
	}
	for _, want := range []string{"◼ word", "… (13 merged · 0 in review · 2 to build) e-1\n", "⎇ b · 0 changed · 1 not pushed · #231 CI ", " PRs\n", "! sdlc was updated (+3 more)\n", "▶ Next (build): word"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	if strings.Contains(got, "Later") || strings.Contains(got, "Stray") {
		t.Errorf("other epics and loose beads are for the context only: %q", got)
	}
	if got, want := short(view{star: link{text: "s"}, work: work{branch: "main"}}, plain, 80), "▌ ★ s\n"; got != want {
		t.Errorf("empty view\n got %q\nwant %q", got, want)
	}
	// a branch name too long for the line leaves room for the PR count
	v.work.branch = strings.Repeat("b", 80)
	if got := strings.Split(short(v, plain, 60), "\n")[3]; utf8.RuneCountInString(got) > 60 || !strings.HasSuffix(got, " · +5 PRs") {
		t.Errorf("long branch line: %q", got)
	}
	if got := short(v, color, 60); strings.Count(got, "\n") != 7 {
		t.Errorf("styled banner should keep 7 lines: %q", got)
	}
}

// The plugin's hook runs in every session; outside a git repo, or in one bd
// does not track, it prints nothing.
func TestHookWithoutBeads(t *testing.T) {
	for _, git := range []bool{false, true} {
		dir := t.TempDir()
		t.Chdir(dir)
		if git {
			if _, err := command(t.Context(), "git", "init", "-q", dir); err != nil {
				t.Fatal(err)
			}
		}
		var out strings.Builder
		err := run(t.Context(), CLI{Hook: true}, &out)
		got := out.String()
		if err != nil || got != "" {
			t.Errorf("git=%v: run = %v, printed %q; want nothing", git, err, got)
		}
	}
}

// In a repo bd tracks, dk sees the styled report and the session's context
// is the plain one.
func TestHookSplitsReport(t *testing.T) {
	var out strings.Builder
	if err := writeHook(&out, "shown", "report"); err != nil {
		t.Fatal(err)
	}
	var h struct {
		SystemMessage string `json:"systemMessage"`
		Specific      struct {
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out.String()), &h); err != nil {
		t.Fatal(err)
	}
	if h.SystemMessage != "shown" || h.Specific.Context != "report" {
		t.Errorf("hook = %+v, want the report shown and in context", h)
	}
}

// A report slower than the hook's deadline still answers, in one line, before
// Claude Code kills the hook and shows nothing.
func TestHookTimesOut(t *testing.T) {
	var out strings.Builder
	slow := func() (string, string, error) { time.Sleep(time.Second); return "banner", "report", nil }
	if err := hook(&out, 10*time.Millisecond, slow); err != nil {
		t.Fatal(err)
	}
	var h struct {
		SystemMessage string `json:"systemMessage"`
	}
	if err := json.Unmarshal([]byte(out.String()), &h); err != nil {
		t.Fatal(err)
	}
	if want := "sdlc banner timed out after 10ms; ! sdlc prints it"; h.SystemMessage != want {
		t.Errorf("systemMessage = %q, want %q", h.SystemMessage, want)
	}
}

// At the vault root the ★ line links today's journal page and the hook
// tells the agent to read the daily brief spec first; a missing page is said.
// A nug link goes through strand's /nug route, under $STRAND_URL when it is set.
func TestNugLink(t *testing.T) {
	t.Setenv("STRAND_URL", "")
	if got, want := nugLink("/v/my notes/a.md"), "http://127.0.0.1:7777/nug?path=%2Fv%2Fmy%20notes%2Fa.md"; got != want {
		t.Errorf("default: got %q, want %q", got, want)
	}
	t.Setenv("STRAND_URL", "http://strand.local:9000/")
	if got, want := nugLink("/a.md"), "http://strand.local:9000/nug?path=%2Fa.md"; got != want {
		t.Errorf("STRAND_URL: got %q, want %q", got, want)
	}
}

func TestDailyBrief(t *testing.T) {
	vault := t.TempDir()
	now := time.Date(2026, 10, 12, 7, 0, 0, 0, time.Local)
	page := filepath.Join(vault, "journal", "2026", "2026-10-12.md")
	star, say := dailyBrief(vault, now)
	if star.text != "dk: daily brief" || star.url != nugLink(page) || !strings.Contains(say, "projects/dk/daily-brief.md") || !strings.Contains(say, "missing") {
		t.Errorf("missing page: got %q, %q", star, say)
	}
	if err := os.MkdirAll(filepath.Dir(page), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(page, []byte("# 2026-10-12\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, say := dailyBrief(vault, now); strings.Contains(say, "missing") || !strings.Contains(say, "no nug id") {
		t.Errorf("page without id: got %q", say)
	}
	if err := os.WriteFile(page, []byte("---\nid: '43f8e8c37982'\nkind: log/day\n---\n# 2026-10-12\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, say := dailyBrief(vault, now); strings.Contains(say, "missing") || !strings.Contains(say, "nug 43f8e8c37982") || strings.Contains(say, page) {
		t.Errorf("got %q", say)
	}
	if got := banner(view{star: star}, plain, 80); strings.Contains(got, "Next") {
		t.Errorf("vault banner has a Next line: %q", got)
	}
	if !isVault(vault, vault+"/") || isVault(vault, t.TempDir()) {
		t.Error("isVault")
	}
}

// At the vault root the session's context is the report and then the daily
// brief's instruction; in a repo it is the report alone (R12).
func TestVaultHookAddsDailyBrief(t *testing.T) {
	vault := t.TempDir()
	t.Chdir(vault)
	t.Setenv("HOME", t.TempDir())
	if _, err := command(t.Context(), "git", "init", "-q", "-b", "main", vault); err != nil {
		t.Fatal(err)
	}
	fakeBins(t, t.TempDir(), map[string]string{"bd": "echo '[]'", "claude": "echo '[]'", "mnemd": "exit 1"})
	_, say := dailyBrief(vault, time.Now())
	for _, c := range []struct {
		vault string
		brief bool
	}{{vault, true}, {t.TempDir(), false}} {
		var out strings.Builder
		if err := hook(&out, hookWait, func() (string, string, error) { return reports(t.Context(), CLI{Vault: c.vault}, vault) }); err != nil {
			t.Fatal(err)
		}
		var h struct {
			Specific struct {
				Context string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		if err := json.Unmarshal([]byte(out.String()), &h); err != nil {
			t.Fatal(err)
		}
		if got := h.Specific.Context; strings.HasSuffix(got, say) != c.brief || strings.Contains(got, "daily-brief.md") != c.brief {
			t.Errorf("vault root %v: additionalContext = %q", c.brief, got)
		}
	}
}

// fakeNorthStar puts a fake mnemd on PATH that finds two North Stars, and
// returns the line northStar reads for the one whose project is sdlc: its
// headline, linked to its note. Without mnemd, or without one for the
// project, the line says it is missing.
func fakeNorthStar(t *testing.T) link {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("STRAND_URL", "")
	if got := northStar(context.Background(), "/p/dk/sdlc"); got != (link{text: "north star missing!"}) {
		t.Errorf("without mnemd: %q", got)
	}
	files := map[string]string{
		"other.md": "---\nproject: mnemd\n---\n★ **not this one**\n",
		"ns.md":    "---\nkind: project/north-star\nproject: 'sdlc'\n---\n# SDLC\n\n★ **sdlc keeps every session and agent pointed at dk's goal**\n",
		"mnemd":    "#!/bin/sh\n[ \"$*\" = \"--json recall --kind project/north-star --limit 0\" ] || exit 2\necho '{\"path\":\"" + dir + "/other.md\"}'\necho '{\"path\":\"" + dir + "/ns.md\"}'\n",
	}
	for name, src := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got := northStar(context.Background(), "/p/dk/snipe"); got != (link{text: "north star missing!"}) {
		t.Errorf("no North Star for the project: %q", got)
	}
	star := northStar(context.Background(), "/p/dk/sdlc")
	if want := "http://127.0.0.1:7777/nug?path=" + strings.ReplaceAll(url.QueryEscape(dir+"/ns.md"), "+", "%20"); star.url != want {
		t.Errorf("link: got %q, want %q", star.url, want)
	}
	return star
}

// The banner shows the newest recap by its own time, from any transcript
// but the current session's, and says so when there is none.
func TestLastRecap(t *testing.T) {
	folder := t.TempDir()
	if got := lastRecap(folder, ""); got != "Last time: no recap found" {
		t.Errorf("no transcripts: got %q", got)
	}
	recap := func(text, at string) string {
		return `{"type":"system","subtype":"away_summary","content":"` + text + `","timestamp":"` + at + `"}` + "\n"
	}
	at := time.Date(2026, 10, 9, 15, 0, 0, 0, time.UTC)
	for i, f := range []struct{ name, body string }{
		{"old", recap("old session", "2026-10-08T15:00:00Z")},
		{"prior", `{"type":"user"}` + "\n" + recap("built it", "2026-10-09T14:00:00Z") + recap("shipped it (disable recaps in /config)", "2026-10-09T15:00:00Z")},
		{"side", recap("a side session's older recap", "2026-10-09T12:00:00Z")}, // written to last, recapped earlier
		{"none", `{"type":"user","content":"no recap here"}` + "\n"},
		{"now", recap("this session", "2026-10-10T15:00:00Z")},
	} {
		p := filepath.Join(folder, f.name+".jsonl")
		if err := os.WriteFile(p, []byte(f.body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, at, at.Add(time.Duration(i)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	want := "Last time (" + at.Local().Format("01-02") + "): shipped it"
	if got := lastRecap(folder, "now"); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := transcripts("/h", "/Users/dk/Projects/dk/sdlc.x"); got != "/h/.claude/projects/-Users-dk-Projects-dk-sdlc-x" {
		t.Errorf("transcripts = %q", got)
	}
}

// The rules changed on main since dk last looked end the banner he sees,
// whole or short, a line each cut to the width; with none, nothing (R12).
func TestBannerRules(t *testing.T) {
	v := view{star: link{text: "s"}, work: work{branch: "main"}, rules: []ruleChange{
		{what: "R16 in SPEC.md", prs: []string{"#396", "#398"}, text: "How hard: each PR MUST be rated high, medium, low or none"},
		{what: "R9 in SPEC.md", prs: []string{"#397"}, text: "removed"},
	}}
	want := "\nRules changed since you last looked\nR16 in SPEC.md, #396, #398: How hard: each PR MUST be r…\nR9 in SPEC.md, #397: removed\n"
	for name, got := range map[string]string{"banner": banner(v, plain, 56), "short": short(v, plain, 56)} {
		if !strings.HasSuffix(got, want) {
			t.Errorf("%s\n got %q\nwant suffix %q", name, got, want)
		}
	}
	v.rules = nil
	if got := banner(v, plain, 56); strings.Contains(got, "Rules changed") {
		t.Errorf("no rule changed, yet a section: %q", got)
	}
}

// rulesSince reads main's commits since the one dk saw: each rule changed
// once, with each PR that changed it and its line now; a bullet under its
// rule, before or after; a rule cut as removed; an AGENTS.md bullet by its
// words, a rewrite as its old line removed and its new one. A seen commit the repo lacks lists none;
// a read that fails is an error, so seen is kept. rulesSeen keeps a commit
// per repo.
func TestRulesSince(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	git := func(args ...string) string {
		t.Helper()
		out, err := command(t.Context(), "git", args...)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	commit := func(subject string, files map[string]string) string {
		t.Helper()
		for name, body := range files {
			must(t, os.WriteFile(name, []byte(body), 0o644))
		}
		git("add", "-A")
		git("commit", "-q", "-m", subject)
		return git("rev-parse", "HEAD")
	}
	git("init", "-q", "-b", "main")
	seen := commit("one", map[string]string{
		"SPEC.md":   "# S\n\n**R1.** One.\n\n- a: old.\n\n**R2.** Two.\n\n- b.\n\nCheck: `TestA`.\n",
		"AGENTS.md": "# A\n\n- Be brief.\n- Never push to main.\n",
	})
	commit("feat: R1's bullet (#7)", map[string]string{"SPEC.md": "# S\n\n**R1.** One.\n\n- a: new.\n\n**R2.** Two.\n\n- b.\n\nCheck: `TestA` and `TestB`.\n"})
	commit("feat: R1 reworded, R2 cut (#8)", map[string]string{"SPEC.md": "# S\n\n**R1.** One, reworded.\n\n- a: new.\n"})
	tip := commit("docs: agents (#9)", map[string]string{"AGENTS.md": "# A\n\n- Be very brief.\n", "README.md": "x\n"})
	must(t, os.Mkdir("sub", 0o755))
	t.Chdir("sub") // a session in a subdirectory reads the root's files
	got, err := rulesSince(t.Context(), seen, tip)
	must(t, err)
	want := []ruleChange{
		{what: "R1 in SPEC.md", prs: []string{"#7", "#8"}, text: "One, reworded."},
		{what: "R2 in SPEC.md", prs: []string{"#8"}, text: "removed"},
		{what: "AGENTS.md", prs: []string{"#9"}, text: "removed: Be brief."},
		{what: "AGENTS.md", prs: []string{"#9"}, text: "removed: Never push to main."},
		{what: "AGENTS.md", prs: []string{"#9"}, text: "Be very brief."},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	t.Chdir(dir)
	// R1's last bullet cut in one hunk with the rule after it: both named
	mid := commit("feat: R5 (#10)", map[string]string{"SPEC.md": "# S\n\n**R1.** One, reworded.\n\n- a: new.\n\n**R5.** Five.\n\n- e.\n"})
	end := commit("feat: cut (#11)", map[string]string{"SPEC.md": "# S\n\n**R1.** One, reworded.\n"})
	got, err = rulesSince(t.Context(), mid, end)
	must(t, err)
	if want := []ruleChange{{what: "R1 in SPEC.md", prs: []string{"#11"}, text: "One, reworded."}, {what: "R5 in SPEC.md", prs: []string{"#11"}, text: "removed"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("one hunk\ngot  %+v\nwant %+v", got, want)
	}
	if got, err := rulesSince(t.Context(), tip, tip); got != nil || err != nil {
		t.Errorf("nothing since tip: %+v %v", got, err)
	}
	if got, err := rulesSince(t.Context(), "0000000000000000000000000000000000000000", tip); got != nil || err != nil {
		t.Errorf("a commit the repo lacks lists none: %+v %v", got, err)
	}
	done, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := rulesSince(done, seen, tip); err == nil {
		t.Error("a read that fails should be an error, so seen is kept")
	}
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if rulesSeen("/a/.git") != "" {
		t.Error("no file: nothing seen")
	}
	must(t, markRulesSeen("/a/.git", seen))
	must(t, markRulesSeen("/b/.git", "bbb"))
	must(t, markRulesSeen("/a/.git", tip))
	if rulesSeen("/a/.git") != tip || rulesSeen("/b/.git") != "bbb" {
		t.Errorf("seen: %q", readLines(rulesSeenFile()))
	}
}
