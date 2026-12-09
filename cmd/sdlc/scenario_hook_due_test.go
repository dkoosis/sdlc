package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// At session start, in a repo, a folder bd does not track, the vault root
// and the home dir, the context gets what sdlc status --due prints, under
// one heading, at most 8 lines, then how many more; nothing when none is
// due. A session in a client's folder gets dk's own repos and its client's,
// never another client's. dk's banner does not change, and a due read that
// fails adds nothing (R83, sdlc-jg91.4).
func TestHookListsDue(t *testing.T) {
	w := newWorld(t)
	vault, lifund := w.dir+"/vault", w.dir+"/vault/projects/lifund"
	must(t, os.MkdirAll(lifund, 0o755))
	w.write("vault/projects/lifund/_index.md", "---\nid: aaa111aaa111\n---\n")
	w.write("pages"+lifund+".json", `{"id":"aaa111aaa111","path":"`+lifund+`/_index.md","star":{"text":"lifund ships"}}`)
	hook := func(dir string) (shown, agent string, printed bool) {
		t.Helper()
		cmd := exec.Command(sdlcBin, "--hook")
		cmd.Dir, cmd.Env = dir, slices.Clone(w.env)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("--hook in %s: %v\n%s", dir, err, out)
		}
		if len(out) == 0 {
			return "", "", false
		}
		var h struct {
			SystemMessage      string `json:"systemMessage"`
			HookSpecificOutput struct {
				AdditionalContext string `json:"additionalContext"`
			} `json:"hookSpecificOutput"`
		}
		must(t, json.Unmarshal(out, &h))
		return h.SystemMessage, h.HookSpecificOutput.AdditionalContext, true
	}
	folders := map[string]string{"a repo": w.work, "a folder bd does not track": lifund, "the vault root": vault, "the home dir": w.dir}
	before := map[string]string{}
	for name, dir := range folders {
		shown, agent, printed := hook(dir)
		if strings.Contains(agent, "Open work due") {
			t.Errorf("%s, none due: the context has the heading:\n%s", name, agent)
		}
		if name == "the home dir" && printed {
			t.Errorf("the home dir, none due and no Next line: printed %q", agent)
		}
		before[name] = shown
	}

	day := func(d int) string { return time.Now().AddDate(0, 0, d).Format(time.DateOnly) }
	bet := func(repo string, d int) string {
		return w.must(repo, "bd", "create", "a bet", "--silent", "-l", "bet", "--defer", day(d),
			"--metadata", `{"replay":"echo 1","baseline":"1","expected":"2"}`)
	}
	repo := func(client string) string {
		dir := w.dir + "/Projects/" + client + "/app"
		w.must(w.dir, "mkdir", "-p", w.dir+"/Projects/"+client)
		w.must(w.dir, "cp", "-R", bdTemplate, dir)
		return dir
	}
	own, ours, theirs := bet(repo("dk"), -3), bet(repo("lifund"), -2), bet(repo("acme"), -1)
	for name, dir := range folders {
		shown, agent, _ := hook(dir)
		if shown != before[name] {
			t.Errorf("%s: dk's banner changed\nbefore %q\nafter  %q", name, before[name], shown)
		}
		want, heading := []string{own}, "\nOpen work due (1 of 1; sdlc status --due):\n  "+own+" · bet due "
		if dir == lifund {
			want, heading = []string{own, ours}, "\nOpen work due (2 of 2; sdlc status --due):\n  "+own+" · bet due "
		}
		if !strings.Contains(agent, heading) || strings.Contains(agent, theirs) {
			t.Errorf("%s: want %v under %q and not %s:\n%s", name, want, heading, theirs, agent)
		}
		for _, id := range want {
			if !strings.Contains(agent, "  "+id+" · bet due ") {
				t.Errorf("%s: no line for %s:\n%s", name, id, agent)
			}
		}
	}

	for range 11 {
		bet(w.dir+"/Projects/dk/app", -1)
	}
	_, agent, _ := hook(w.dir)
	_, section, _ := strings.Cut(agent, "Open work due")
	if lines := strings.Split(strings.TrimSpace(section), "\n"); !strings.HasPrefix(section, " (8 of 12; sdlc status --due):\n") || len(lines) != 10 || lines[9] != "  4 more: sdlc status --due" {
		t.Errorf("with 12 due: want 8 lines, then 4 more:\n%s", agent)
	}

	w.script("bd", "exit 1")
	if _, agent, printed := hook(w.dir); printed {
		t.Errorf("a due read that fails: printed %q", agent)
	}
}

// A due read that runs past its wait adds nothing, at the wait: an
// injected fault, since a real bd answers or is cut off at 3 s.
func TestDueReadStopsAtWait(t *testing.T) {
	start := time.Now()
	got := dueRead(t.Context(), 20*time.Millisecond, func(context.Context) []owed {
		time.Sleep(time.Second)
		return []owed{{line: "late"}}
	})
	if got != nil || time.Since(start) > 500*time.Millisecond {
		t.Errorf("dueRead = %v after %s, want nothing at the wait", got, time.Since(start))
	}
	if section := dueSection(got); section != "" {
		t.Errorf("nothing due: section %q, want none", section)
	}
}
