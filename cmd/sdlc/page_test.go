package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// The pages the scenarios' mnemd answers with, as the real mnemd page-lines
// prints them for acmeIndex and twinIndex, a %s for the page's path.
const (
	acmeIndex = "---\nid: abc123abc123\n---\n# Acme\n★ Acme ships its draft\n\n## Now\n- **Next** (2026-11-10): send Acme the draft\n- **Owed by dk** (2026-11-09): the logo files\n" +
		"- **Tasks**: what dk owes is in [RTM under +acme](https://www.rememberthemilk.com/app/#search/tag%3A%2Bacme).\n\n" +
		"## Before you act\n- **People**: [[entities/person/jane-doe|Jane]] wants the meaning first; [Bo Ray](entities/person/bo-ray.md) signs.\n- **Read first**: [the brief](projects/acme/brief.md), then [[projects/acme/people#Roles|who is who]], [the board](https://example.com/b) and [the scope](#Scope).\n"
	acmeLines = `{"id":"abc123abc123","path":"%s","star":{"text":"Acme ships its draft"},"next":{"date":"2026-11-10","text":"send Acme the draft"},` +
		`"owed":{"date":"2026-11-09","text":"the logo files"},"readFirst":[{"text":"the brief","target":"projects/acme/brief.md"},` +
		`{"text":"who is who","target":"projects/acme/people#Roles"},{"text":"the board","target":"https://example.com/b"},{"text":"the scope","target":"#Scope"}],` +
		`"tasks":{"text":"what dk owes is in [RTM under +acme](https://www.rememberthemilk.com/app/#search/tag%%3A%%2Bacme).","links":[{"text":"RTM under +acme","target":"https://www.rememberthemilk.com/app/#search/tag%%3A%%2Bacme"}]},` +
		`"people":{"text":"[[entities/person/jane-doe|Jane]] wants the meaning first; [Bo Ray](entities/person/bo-ray.md) signs.","links":[{"text":"Jane","target":"entities/person/jane-doe"},{"text":"Bo Ray","target":"entities/person/bo-ray.md"}]},` +
		`"owedCount":{"count":2,"tag":"+acme","asOf":"2026-11-01T12:00:00Z"}}`
	// RTM's feed, as rtm-feed writes it: two open +acme tasks, one waiting, one not acme's.
	// mnemd finds it by its sourceId in logs/feeds, never by its id.
	rtmFeed   = "---\nid: c0ffee5ee123\nkind: log\nsourceId: rtm-open-tasks\nsource: rtm\n---\n# dk's open RTM tasks\n\n- send the logo; tags: +acme\n- book the call; tags: +acme, -work\n- Acme's reply; tags: +acme, waiting\n- other; tags: +other\n"
	twinIndex = "---\nid: def456def456\n---\n# App\n★ the app twin star\n"
	twinLines = `{"id":"def456def456","path":"%s","star":{"text":"the app twin star"}}`
	// a page not yet rewritten has a Goal bullet for its star; one with neither has none
	goalBulletIndex = "---\nid: aaa111aaa111\n---\n# Goal\n\n## Now\n- **Goal** (2026-11-01): the page aims the work\n"
	goalBulletLines = `{"id":"aaa111aaa111","path":"%s","star":{"date":"2026-11-01","text":"the page aims the work"}}`
	bareIndex       = "---\nid: bbb222bbb222\n---\n# Bare\n\n## Now\n- **Next** (2026-11-10): ship the app\n"
	bareLines       = `{"id":"bbb222bbb222","path":"%s","next":{"date":"2026-11-10","text":"ship the app"}}`
	emptyIndex      = "---\nid: ccc333ccc333\n---\n# Empty\n"
	emptyLines      = `{"id":"ccc333ccc333","path":"%s"}`
)

// schedule is a journal page whose Schedule holds lines, as the daily
// brief writes it.
func schedule(lines string) string {
	return "---\nid: eee555eee555\n---\n# Today\n\n## Schedule\n<!-- brief: schedule -->\n- 🎂 Someone\n" + lines + "<!-- /brief -->\n\n- **16:00** Check-in with Acme, after the brief\n"
}

// The scenarios' fake mnemd answers page-lines as the real one does: a
// folder two below a page gets that page, a repo with a twin folder gets
// the twin's, and a folder with no page at or above it, up to the vault
// root, gets {}. A page with a Goal bullet and no ★ line gets the bullet as
// its star, and one with neither gets no star, and an empty page its path.
// A page's Owed by dk line and its Read first links, a wikilink's target
// with no .md and with its heading, and a link to a heading on the page
// itself, come whole, and its Tasks line with how many open tasks its RTM
// tag holds in RTM's feed, waiting ones left out, as of the feed's stamp.
// CI installs no mnemd, so there it is skipped.
func TestPageLinesContract(t *testing.T) {
	mnemd, err := exec.LookPath("mnemd")
	if err != nil {
		t.Skip("no mnemd on PATH: CI does not install it")
	}
	dir, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	vault, code := dir+"/vault", dir+"/code"
	acme, twin := vault+"/projects/acme/_index.md", vault+"/projects/acme/app/_index.md"
	deep, repo, bare := vault+"/projects/acme/notes/deep", code+"/acme/app", vault+"/elsewhere"
	for _, d := range []string{deep, repo, bare, filepath.Dir(twin)} {
		must(t, os.MkdirAll(d, 0o755))
	}
	must(t, os.WriteFile(acme, []byte(acmeIndex), 0o644))
	cache := dir + "/cache"
	must(t, os.MkdirAll(vault+"/logs/feeds", 0o755))
	must(t, os.MkdirAll(cache, 0o755))
	must(t, os.WriteFile(vault+"/logs/feeds/rtm-open-tasks.md", []byte(rtmFeed), 0o644))
	must(t, os.WriteFile(cache+"/rtm-feed-last-ok", []byte("2026-11-01T12:00:00Z\n"), 0o644))
	must(t, os.WriteFile(twin, []byte(twinIndex), 0o644))
	goalPage, barePage, emptyPage := vault+"/projects/goal/_index.md", vault+"/projects/nostar/_index.md", vault+"/projects/empty/_index.md"
	for page, src := range map[string]string{goalPage: goalBulletIndex, barePage: bareIndex, emptyPage: emptyIndex} {
		must(t, os.MkdirAll(filepath.Dir(page), 0o755))
		must(t, os.WriteFile(page, []byte(src), 0o644))
	}
	gitIn(t, repo, "init", "-q")
	for _, c := range []struct{ folder, want string }{
		{deep, fmt.Sprintf(acmeLines, acme)},
		{repo, fmt.Sprintf(twinLines, twin)},
		{bare, "{}"},
		{filepath.Dir(goalPage), fmt.Sprintf(goalBulletLines, goalPage)},
		{filepath.Dir(barePage), fmt.Sprintf(bareLines, barePage)},
		{filepath.Dir(emptyPage), fmt.Sprintf(emptyLines, emptyPage)},
	} {
		cmd := exec.Command(mnemd, "page-lines", "--", c.folder)
		cmd.Env = append(os.Environ(), "MNEMD_NUGBASE="+vault, "MNEMD_PROJECTS="+code, "MNEMD_CACHE_DIR="+cache)
		out, err := cmd.Output()
		var got, want subject
		if err == nil {
			err = json.Unmarshal(out, &got)
		}
		must(t, json.Unmarshal([]byte(c.want), &want))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("mnemd page-lines %s = %v %s, want the fake's %s", c.folder, err, out, c.want)
		}
	}
}

// A Standing line can run to a paragraph: the banner shows its first
// sentence, whole, so a period inside a link, before no space, after a
// single letter, or after a number with no capital after it does not end
// it (sdlc-e940.13).
func TestFirstSentence(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"the draft is with Acme. They answer Friday.", "the draft is with Acme."},
		{"one sentence, no period", "one sentence, no period"},
		{"ends here.", "ends here."},
		{"v1.2 ships. Then v1.3.", "v1.2 ships."},
		{"PR #565. 11-10 it merged. Then more.", "PR #565. 11-10 it merged."},
		{"dk lifted it on 11-12. Since 11-08 one hook runs.", "dk lifted it on 11-12."},
		{"Merged #598. Merged #599.", "Merged #598."},
		{"dk lifted it on 11-12. **Next** is the bots.", "dk lifted it on 11-12."},
		{"ask e.g. Acme for the logo. Then more.", "ask e.g. Acme for the logo."},
		{"dk met J. Smith on the draft. Then more.", "dk met J. Smith on the draft."},
		{"due 11-10. then Acme signs. Then more.", "due 11-10. then Acme signs."},
		{"wait for e.g. the logo. Then more.", "wait for e.g. the logo."},
		{"the vote was 3. They answer Friday.", "the vote was 3."},
		{"see [the brief. v2](https://x.example/a. b) first. Then more.", "see [the brief. v2](https://x.example/a. b) first."},
		{"see [[notes/a. b|the notes. v2]] first. Then more.", "see [[notes/a. b|the notes. v2]] first."},
	} {
		if got := firstSentence(c.in); got != c.want {
			t.Errorf("firstSentence(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// A mnemd that hangs costs the session-start banner its Standing line, not
// the banner: standing gives up at sourceWait (sdlc-e940.3).
func TestStandingGivesUpOnHungMnemd(t *testing.T) {
	fakeBins(t, t.TempDir(), map[string]string{"mnemd": "sleep 8"})
	shorten(t, &sourceWait, 200*time.Millisecond)
	start := time.Now()
	if got := standing(context.Background(), t.TempDir(), t.TempDir(), plain); got != "" || time.Since(start) > sourceWait+2*time.Second {
		t.Errorf("got %q after %s, want nothing within sourceWait", got, time.Since(start))
	}
}

// The scenarios' fake mnemd answers recall --tag to/bruce with one JSON line
// a nug, its id and path among the fields, as the real one does; and a nug
// Bruce has handled, re-tagged seen/bruce as his skill says, is no longer
// among them (sdlc-d8t5). CI installs no mnemd, so there it is skipped.
func TestRecallTagContract(t *testing.T) {
	mnemd, err := exec.LookPath("mnemd")
	if err != nil {
		t.Skip("no mnemd on PATH: CI does not install it")
	}
	env := append(os.Environ(), "MNEMD_NUGBASE="+t.TempDir(), "MNEMD_HOST=contract-test")
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(mnemd, append([]string{"--json"}, args...)...)
		cmd.Env = env
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("mnemd %v: %v %s", args, err, out)
		}
		return string(out)
	}
	type nug struct {
		ID   string `json:"id"`
		Path string `json:"path"`
		Hash string `json:"hash"`
	}
	var kept, handled nug
	must(t, json.Unmarshal([]byte(run("capture", "--kind", "log", "--meta", "tags=to/bruce", "--meta", "tags=from/trixi", "sdlc ship names the PR")), &kept))
	must(t, json.Unmarshal([]byte(run("capture", "--kind", "log", "--meta", "tags=to/bruce", "mnemd recall finds more")), &handled))
	run("correct", "--if-hash", handled.Hash, "--meta", "tags-=to/bruce", "--meta", "tags+=seen/bruce", handled.ID)
	var got nug
	lines := run("recall", "--tag", "to/bruce", "--limit", "0")
	if err := json.Unmarshal([]byte(lines), &got); err != nil || got.ID != kept.ID || filepath.Base(got.Path) != "sdlc-ship-names-the-pr.md" {
		t.Errorf("mnemd recall --tag to/bruce = %v %s, want only %s, at sdlc-ship-names-the-pr.md", err, lines, kept.ID)
	}
}
