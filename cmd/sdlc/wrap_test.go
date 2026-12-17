package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A session starts at its transcript's first entry with a time; with no
// transcript, or no time in it, there is no start.
func TestSessionStart(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "s.jsonl")
	must(t, os.WriteFile(f, []byte("{\"type\":\"summary\"}\nnot json\n{\"timestamp\":\"2026-10-15T09:00:00.123+02:00\"}\n{\"timestamp\":\"2026-10-15T10:00:00Z\"}\n"), 0o644))
	if got, ok := sessionStart(f); !ok || got != "2026-10-15T07:00:00Z" {
		t.Errorf("sessionStart = %q, %v; want the first entry's time in UTC", got, ok)
	}
	if _, ok := sessionStart(filepath.Join(dir, "none.jsonl")); ok {
		t.Error("sessionStart found a start with no transcript")
	}
	must(t, os.WriteFile(f, []byte("{\"type\":\"summary\"}\n"), 0o644))
	if _, ok := sessionStart(f); ok {
		t.Error("sessionStart found a start in a transcript with no time")
	}
}

// Outside a git repo, as in a nugbase with no .git, wrap lists no git
// changes and does not fail; when git itself cannot run, it fails.
func TestSessionChangesOutsideGit(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(t.TempDir()))
	got, err := sessionChanges(t.Context(), "2026-10-24T00:00:00Z")
	if err != nil || got != "" {
		t.Errorf("sessionChanges = %q, %v; want no changes and no error", got, err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := sessionChanges(t.Context(), "2026-10-24T00:00:00Z"); err == nil {
		t.Error("sessionChanges with no git on PATH returned no error")
	}
}

// doctorRemoved names each lock and stamp loto doctor -repair reclaimed and
// nothing else from its report: no stats, guards or stale rows it left alone.
func TestDoctorRemoved(t *testing.T) {
	report := "⚠ enforcement-stats since=24h ref_refused=0\n" +
		"✗ guard=pre-commit-gate unreachable reason=hooksPath-foreign\n" +
		"✗ stale_locks=2 expired_claims=0 stale_worktree_stamps=1 integrity=ok\n" +
		"✗ stale target=cmd/sdlc/wrap.go owner=abc expires_at=2026-10-13T00:00:00Z host=mac pid=1\n" +
		"✗ stale target=docs/release notes.md owner=abc expires_at=2026-10-13T00:00:00Z host=mac pid=1\n" +
		"⚠ stale_worktree_stamp old=/Users/me/My Project locks=1 claims=0 owners=abc\n" +
		"✓ repaired\n" +
		"✓ repaired-worktree-stamps count=1\n"
	got := doctorRemoved(report)
	want := []string{"lock cmd/sdlc/wrap.go", "lock docs/release notes.md", "stamp /Users/me/My Project"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := doctorRemoved("✓ healthy\n✓ repaired\n"); len(got) != 0 {
		t.Errorf("a healthy report removes nothing; got %q", got)
	}
	if got := doctorRemoved("⚠ stale_worktree_stamp old=/tmp/old locks=1 claims=0 owners=abc\n✓ repaired\n"); len(got) != 0 {
		t.Errorf("a stamp doctor did not repair is not removed; got %q", got)
	}
}

// howItWent measures a transcript of Claude Code's shape: context at the
// first reply and at most, a reply written over two lines counting once; the
// start-up text before the first reply, the text and not its JSON, with no
// copy or hook echo; the largest results, a repeated call or result counting
// once; failed calls by tool, a hook's refusal not also a failure, each hook
// by its command or, with none, its event; and every call made three times
// or more. A missing, unreadable or foreign transcript
// prints nothing, and so does one with nothing to report.
func TestHowItWent(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "s.jsonl")
	big := strings.Repeat("x", 3000)
	call := func(id, desc string) string {
		return `{"type":"assistant","message":{"id":"m-` + id + `","model":"m","content":[{"type":"tool_use","id":"` + id + `","name":"Bash","input":{"command":"go test","description":"` + desc + `"}}]}}`
	}
	result := func(id, text string, isErr bool) string {
		return fmt.Sprintf(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":%q,"content":%q,"is_error":%v}]}}`, id, text, isErr)
	}
	lines := []string{
		`{"type":"attachment","attachment":{"type":"skill_listing","content":"` + strings.Repeat("s", 4000) + `","contentWithoutServedSkills":"` + strings.Repeat("s", 4000) + `"}}`,
		`{"type":"attachment","attachment":{"type":"deferred_tools_delta","addedNames":["a"],"addedLines":["` + strings.Repeat("t", 1500) + `","` + strings.Repeat("t", 1400) + `"],"surfacedDefinitions":[{"name":"x","listing":"` + strings.Repeat("l", 2000) + `","definition":{"d":"` + strings.Repeat("d", 92) + `"}}]}}`,
		`{"type":"attachment","attachment":{"type":"hook_additional_context","content":["` + strings.Repeat("h", 1000) + `"]}}`,
		`{"type":"attachment","attachment":{"type":"instructions","files":[{"path":"AGENTS.md","content":"` + strings.Repeat("i", 2000) + `"}]}}`,
		`{"type":"attachment","attachment":{"type":"prompt_snapshot","systemPrompt":"` + big + big + `"}}`,
		`{"type":"attachment","attachment":{"type":"hook_success","content":"` + big + big + `"}}`,
		`{"type":"assistant","message":{"id":"r1","model":"m","usage":{"input_tokens":2,"cache_read_input_tokens":20000,"cache_creation_input_tokens":30000},"content":[{"type":"text","text":"hi"}]}}`,
		`{"type":"attachment","attachment":{"type":"mcp_instructions_delta","addedBlocks":["` + big + big + `"]}}`,
		call("a", "Run the tests"), result("a", big, false), result("a", big, false), call("a", "Run the tests"), result("a", "FAIL", true),
		call("b", "Run the tests"), result("b", "FAIL: got PreToolUse:Bash hook error: Blocked", true),
		call("c", "Run the tests"), result("c", `PreToolUse:Bash hook error: [python3 "/home/x/hooks/guard.py" 2>/dev/null]: Blocked`, true),
		call("d", "Wait"), result("d", `PreToolUse:Bash hook error: [\"/p/bin/sdlc\" --hook delegate]: Blocked`, true),
		call("e", "Look"), result("e", `PreToolUse:Bash hook error: [\"/p/bin/sdlc\" --hook wip]: Blocked`, true),
		call("f", "Look"), result("f", "PreToolUse:Bash hook error: Blocked without a command", true),
		call("g", "Look"), call("h", "Wait"), call("i", "Wait"), call("j", "Step"), call("k", "Step"), call("l", "Step"),
		call("m", "List"), call("n", "List"), call("o", "List"),
		`{"type":"assistant","message":{"id":"r2","model":"m","usage":{"input_tokens":1,"cache_read_input_tokens":90000,"cache_creation_input_tokens":0}}}`,
		`{"type":"assistant","message":{"id":"r2","model":"m","usage":{"input_tokens":1,"cache_read_input_tokens":99000,"cache_creation_input_tokens":0}}}`,
	}
	must(t, os.WriteFile(f, []byte(strings.Join(lines, "\n")+"\n"), 0o644))
	want := "how the session went:\n" +
		"  context: 50k tokens at the first reply, 99k at most\n" +
		"  largest at start: skill list 4 KB, tool list 3 KB, instruction files 2 KB\n" +
		"  largest results: 3 KB Bash: Run the tests\n" +
		"  failed calls: 1 Bash\n" +
		"  hook refusals: 1 PreToolUse:Bash hook, 1 guard.py, 1 sdlc --hook delegate, 1 sdlc --hook wip\n" +
		"  repeated calls: 3 times Bash: List, 3 times Bash: Look, 3 times Bash: Run the tests, 3 times Bash: Step, 3 times Bash: Wait\n"
	if got := howItWent(f); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	for name, content := range map[string]string{
		"other shape":       "not json\n{\"type\":\"assistant\",\"message\":\"x\"}\n{\"type\":\"attachment\",\"attachment\":{\"type\":\"skill_listing\",\"content\":7}}\n",
		"nothing to report": `{"type":"assistant","message":{"id":"r1","model":"m","content":[{"type":"text","text":"hi"}]}}` + "\n",
	} {
		must(t, os.WriteFile(f, []byte(content), 0o644))
		if got := howItWent(f); got != "" {
			t.Errorf("%s: got\n%s", name, got)
		}
	}
	must(t, os.Chmod(f, 0))
	if got := howItWent(f) + howItWent(filepath.Join(dir, "none.jsonl")) + howItWent(""); got != "" {
		t.Errorf("unreadable, missing or no transcript: got\n%s", got)
	}
}
