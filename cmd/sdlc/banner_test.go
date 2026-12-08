package main

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// The North Star, found through mnemd by kind and project, is shown whole,
// wrapped under its first word, each line a link to its note when styled;
// the epic counts its beads merged, in review and to build, with no stage
// strip; the next step is one line, its stage and state, an arrow and the step; plain output has no escape codes and
// NO_COLOR keeps only bold.
func TestBanner(t *testing.T) {
	star := fakeNorthStar(t)
	e := &epicView{id: "e-1", title: "Ship it", merged: 1, review: 4, build: 5}
	v := view{star: star, epic: e, recap: "Last time: built it", work: work{branch: "main"}, next: step{stage: "build", do: "write x", why: "it is ready", skill: "sdlc:task"}}
	got := banner(v, plain, 24)
	want := "▌ ★ sdlc keeps every\n▌   session and agent\n▌   pointed at dk's goal\n\n◼ Ship it (1 merged · 4 in review · 5 to build) e-1\n  Last time: built it\n\n▶ build · it is ready  →\n  write x\n"
	if got != want {
		t.Errorf("plain banner\n got %q\nwant %q", got, want)
	}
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
	if got := banner(v, bold, 80); strings.Contains(got, "38;5;") || !strings.Contains(got, "\033[1mbuild · it is ready\033[0m  →  ") {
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
	want := "▌ ★ s\n\n  Last time (10-09): shipped\n\n▶ discover · no epic is open  →  dk names the next epic's goal\n"
	if got := banner(v, plain, 80); got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// The banner dk sees has four parts, none wider than the width: the North
// Star, recap and ▶ lines wrap, the note is clipped and every note after
// the first is counted; the epics, loose beads, branch and PRs are left to
// the session's context (sdlc-e940.3).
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
		stale: "sdlc was updated",
		next:  step{stage: "build", do: long, why: long},
	}
	for _, width := range []int{34, 50} { // termWidth is never under 34
		for l := range strings.SplitSeq(short(v, plain, width), "\n") {
			if n := utf8.RuneCountInString(l); n > width {
				t.Errorf("line of %d runes is wider than %d: %q", n, width, l)
			}
		}
	}
	got := short(v, plain, 60)
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) <= 5 {
		t.Errorf("the star, recap and next step wrap, so want more than 5 lines, got %d: %q", len(lines), got)
	}
	for _, l := range lines {
		if strings.HasSuffix(l, "…") && (strings.HasPrefix(l, "▌") || strings.HasPrefix(l, "  ")) {
			t.Errorf("a wrapped part is clipped: %q", l)
		}
	}
	if !strings.HasPrefix(lines[1], "▌   word") {
		t.Errorf("the star's second line keeps the bar, indented under the star: %q", lines[1])
	}
	for _, l := range lines {
		if n := utf8.RuneCountInString(l); n > 60 {
			t.Errorf("line of %d runes is wider than 60: %q", n, l)
		}
	}
	for _, want := range []string{"! sdlc was updated (+2 more)\n", "▶ build · word"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	for _, not := range []string{"◼", "⎇", "◇", "#231", "Later", "Stray", "why:"} {
		if strings.Contains(got, not) {
			t.Errorf("%q is for the context only: %q", not, got)
		}
	}
	if got, want := short(view{star: link{text: "s"}, work: work{branch: "main"}}, plain, 80), "▌ ★ s\n"; got != want {
		t.Errorf("empty view\n got %q\nwant %q", got, want)
	}
	if styled := short(v, color, 60); strings.Count(styled, "\n") != strings.Count(got, "\n") {
		t.Errorf("styled banner should keep the plain one's lines: %q", styled)
	}
}

// The plugin's hook runs in every session; outside a git repo, or in one bd
// does not track, with no page at or above it, it prints nothing.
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
		err := runReport(t.Context(), CLI{Hook: true}, &out)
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

// fakeNorthStar puts a fake mnemd on PATH that finds two North Stars, and
// returns the line northStar reads for the one whose project is sdlc: its
// headline, linked to its note. Without mnemd the line says it is unread;
// without one for the project, missing.
func fakeNorthStar(t *testing.T) link {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("STRAND_URL", "")
	if got := northStar(context.Background(), "/p/dk/sdlc"); got != starUnread {
		t.Errorf("without mnemd: %+v", got)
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
		t.Errorf("no North Star for the project: %+v", got)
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

// A detailed health-run note over healthRunMax runes gets the pointer to
// sdlc status: dk's banner shows it as one line ending in the pointer, the
// agent's copy clips it to healthRunMax runes before the pointer, and a
// shorter note keeps no tail.
func TestLongHealthNoteClipped(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", dir)
	must(t, os.MkdirAll(dir+"/sdlc/health", 0o755))
	now, _ := time.ParseInLocation(time.DateOnly, "2026-11-25", time.Local)
	note := func(said string) [2]string {
		t.Helper()
		must(t, os.WriteFile(healthLogFile(), []byte("2026-11-22\t/r\t"+said+"\n"), 0o600))
		notes := healthNotes("/r", nil, now)
		if len(notes) != 1 {
			t.Fatalf("want one note, got %q", notes)
		}
		return notes[0]
	}
	long := note("review escapes " + strings.Repeat("set aside as not in its diff: x; ", 100))
	if long[1] != healthMore {
		t.Fatalf("a long note's tail is %q, want %q", long[1], healthMore)
	}
	v := view{health: [][2]string{long}}
	noteLine := func(report string) string {
		var kept []string
		for l := range strings.SplitSeq(report, "\n") {
			if strings.HasPrefix(l, "! ") {
				kept = append(kept, l)
			}
		}
		if len(kept) != 1 {
			t.Fatalf("want one note line, got %q in %q", kept, report)
		}
		return kept[0]
	}
	if l := noteLine(short(v, plain, 80)); utf8.RuneCountInString(l) > 80 || !strings.HasSuffix(l, healthMore) {
		t.Errorf("short prints %q, want one line of at most 80 runes ending in the tail", l)
	}
	kept := noteLine(banner(v, plain, 80))
	if n := utf8.RuneCountInString(kept); n != len("! ")+healthRunMax+utf8.RuneCountInString(healthMore) || !strings.HasSuffix(kept, healthMore) {
		t.Errorf("banner prints %d runes of the note: %q", n, kept)
	}
	if n := note("active, 300 code lines changed"); n[1] != "" {
		t.Errorf("a short note has the tail %q", n[1])
	}
}
