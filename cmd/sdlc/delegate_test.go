package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fable is the line R60 has a Fable lead read before its ninth call.
const fable = "You run on Fable, the costliest model, and made 8 tool calls this turn without an Agent call. If more than two calls remain, hand them to a background agent: Sonnet for mechanical work, opus for prose, design and nug edits."

// tooMuch is the line R60 has a Fable lead read once its tool results this
// turn reach 40,000 bytes; read is the 45,000-byte result that takes it there.
const tooMuch = "Tool results this turn have put 45 KB into your context with no Agent call. Hand the remaining reading to one background Sonnet agent and ask for a report of 30 lines or fewer."

// turnLog builds a session's transcript, one JSON line an entry.
type turnLog struct {
	lines []string
	n     int
}

func (s *turnLog) add(e map[string]any) {
	b, err := json.Marshal(e)
	if err != nil {
		panic(err)
	}
	s.lines = append(s.lines, string(b))
}

// prompt is dk typing a prompt.
func (s *turnLog) prompt() *turnLog {
	s.add(map[string]any{"type": "user", "isSidechain": false, "origin": map[string]string{"kind": "human"}, "message": map[string]any{"role": "user", "content": "do the thing"}})
	return s
}

// notify is a task-notification, which does not start a turn.
func (s *turnLog) notify() *turnLog {
	s.add(map[string]any{"type": "user", "isSidechain": false, "origin": map[string]string{"kind": "task-notification"}, "message": map[string]any{"role": "user", "content": "<task-notification>\n<task-id>b1</task-id>"}})
	return s
}

// calls is n tool calls by model, each followed by its result; sidechain
// marks a subagent's own entries.
func (s *turnLog) calls(model, tool string, n int, sidechain bool) *turnLog {
	for range n {
		s.n++
		id := fmt.Sprintf("toolu_%d", s.n)
		s.add(map[string]any{"type": "assistant", "isSidechain": sidechain, "message": map[string]any{"role": "assistant", "model": model, "content": []any{map[string]any{"type": "tool_use", "id": id, "name": tool, "input": map[string]any{}}}}})
		s.add(map[string]any{"type": "user", "isSidechain": sidechain, "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": "ok"}}}})
	}
	return s
}

// read is one Bash call by model whose result holds size bytes of text,
// as a list of text blocks.
func (s *turnLog) read(model string, size int, sidechain bool) *turnLog {
	s.n++
	id := fmt.Sprintf("toolu_%d", s.n)
	s.add(map[string]any{"type": "assistant", "isSidechain": sidechain, "message": map[string]any{"role": "assistant", "model": model, "content": []any{map[string]any{"type": "tool_use", "id": id, "name": "Bash", "input": map[string]any{}}}}})
	s.add(map[string]any{"type": "user", "isSidechain": sidechain, "message": map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": []any{map[string]any{"type": "text", "text": strings.Repeat("x", size)}}}}}})
	return s
}

// compact is Claude Code's summary of the session so far, written mid-turn.
func (s *turnLog) compact() *turnLog {
	s.add(map[string]any{"type": "user", "isSidechain": false, "isCompactSummary": true, "message": map[string]any{"role": "user", "content": "This session is being continued from a previous conversation."}})
	return s
}

// told is the hook's line, as Claude Code records it in the transcript.
func (s *turnLog) told() *turnLog { return s.toldLine(fable) }

// toldLine is the hook's line, either one, as the transcript records it.
func (s *turnLog) toldLine(line string) *turnLog {
	s.add(map[string]any{"type": "attachment", "isSidechain": false, "attachment": map[string]any{"type": "hook_additional_context", "content": []string{line}, "hookEvent": "PreToolUse"}})
	return s
}

// delegateHook runs sdlc --hook delegate on PreToolUse input naming path,
// and returns what it printed and its exit code.
func delegateHook(t *testing.T, input map[string]any) (string, int) {
	t.Helper()
	b, err := json.Marshal(input)
	must(t, err)
	cmd := exec.Command(sdlcBin, "--hook", "delegate")
	cmd.Stdin = bytes.NewReader(b)
	cmd.Env = append(os.Environ(), "SDLC_HEADLESS=")
	out, err := cmd.Output()
	code := 0
	if e := (*exec.ExitError)(nil); errors.As(err, &e) {
		code = e.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return string(out), code
}

// R60: a Fable lead with eight tool calls, or 40,000 bytes of tool results,
// since dk's last prompt and no Agent call reads one line once, before its
// next call; anyone else reads nothing, and the hook never blocks a call.
func TestDelegateHook(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the built sdlc")
	}
	const fableModel, opus, sonnet = "claude-fable-5-2", "claude-opus-5-5", "claude-sonnet-5-5"
	for _, c := range []struct {
		name    string
		s       *turnLog
		agentID string
		want    string
	}{
		{"fable, 8 calls, no Agent", new(turnLog).prompt().calls(fableModel, "Bash", 8, false), "", fable},
		{"fable, 8 calls and one Agent", new(turnLog).prompt().calls(fableModel, "Bash", 7, false).calls(fableModel, "Agent", 1, false), "", ""},
		{"fable, 7 calls", new(turnLog).prompt().calls(fableModel, "Bash", 7, false), "", ""},
		{"opus, 20 calls", new(turnLog).prompt().calls(opus, "Bash", 20, false), "", ""},
		{"sonnet, 20 calls", new(turnLog).prompt().calls(sonnet, "Bash", 20, false), "", ""},
		{"a subagent's own transcript", new(turnLog).prompt().calls(fableModel, "Bash", 20, true), "", ""},
		{"a subagent's call in the lead's session", new(turnLog).prompt().calls(fableModel, "Bash", 20, false), "a2fa7a88d368db7fc", ""},
		{"a notification does not start a turn", new(turnLog).prompt().calls(fableModel, "Bash", 5, false).notify().calls(fableModel, "Bash", 3, false), "", fable},
		{"an earlier turn's calls do not count", new(turnLog).prompt().calls(fableModel, "Bash", 20, false).prompt().calls(fableModel, "Bash", 3, false), "", ""},
		{"a compaction does not start a turn", new(turnLog).prompt().calls(fableModel, "Bash", 5, false).compact().calls(fableModel, "Bash", 3, false), "", fable},
		{"told before a compaction, not again", new(turnLog).prompt().calls(fableModel, "Bash", 8, false).told().compact().calls(fableModel, "Bash", 8, false), "", ""},
		{"once in a turn", new(turnLog).prompt().calls(fableModel, "Bash", 8, false).told().calls(fableModel, "Bash", 1, false), "", ""},
		{"told last turn, told again", new(turnLog).prompt().calls(fableModel, "Bash", 8, false).told().prompt().calls(fableModel, "Bash", 8, false), "", fable},
		{"results under 40,000 bytes", new(turnLog).prompt().read(fableModel, 20000, false).read(fableModel, 19999, false), "", ""},
		{"results over 40,000 bytes", new(turnLog).prompt().read(fableModel, 30000, false).read(fableModel, 15000, false), "", tooMuch},
		{"results over budget with an Agent call", new(turnLog).prompt().calls(fableModel, "Agent", 1, false).read(fableModel, 45000, false), "", ""},
		{"results over budget, told this turn", new(turnLog).prompt().read(fableModel, 45000, false).toldLine(tooMuch).read(fableModel, 1000, false), "", ""},
		{"results over budget, told of calls this turn", new(turnLog).prompt().calls(fableModel, "Bash", 8, false).told().read(fableModel, 45000, false), "", ""},
		{"a subagent's results do not count", new(turnLog).prompt().read(fableModel, 1000, false).read(fableModel, 90000, true), "", ""},
		{"a new prompt resets the results", new(turnLog).prompt().read(fableModel, 90000, false).prompt().read(fableModel, 1000, false), "", ""},
		{"opus, results over budget", new(turnLog).prompt().read(opus, 90000, false), "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "s.jsonl")
			must(t, os.WriteFile(path, []byte(strings.Join(c.s.lines, "\n")+"\n"), 0o600))
			input := map[string]any{"hook_event_name": "PreToolUse", "transcript_path": path, "tool_name": "Bash", "tool_use_id": "toolu_next"}
			if c.agentID != "" {
				input["agent_id"] = c.agentID
			}
			out, code := delegateHook(t, input)
			if code != 0 {
				t.Fatalf("exit %d, want 0", code)
			}
			if c.want == "" && out != "" {
				t.Fatalf("printed %q, want nothing", out)
			}
			if c.want != "" {
				var h struct {
					Specific struct {
						Event   string `json:"hookEventName"`
						Context string `json:"additionalContext"`
					} `json:"hookSpecificOutput"`
				}
				must(t, json.Unmarshal([]byte(out), &h))
				if h.Specific.Event != "PreToolUse" || h.Specific.Context != c.want {
					t.Fatalf("printed %q, want PreToolUse context %q", out, c.want)
				}
			}
		})
	}
	// it never blocks a call: a missing or bad transcript prints nothing and exits 0
	bad := filepath.Join(t.TempDir(), "bad.jsonl")
	must(t, os.WriteFile(bad, []byte(strings.Join(new(turnLog).prompt().calls(fableModel, "Bash", 8, false).lines, "\n")+"\n{not json\n"), 0o600))
	for name, input := range map[string]map[string]any{
		"missing transcript": {"transcript_path": filepath.Join(t.TempDir(), "gone.jsonl")},
		"no transcript":      {},
		"a bad line":         {"transcript_path": bad},
	} {
		if out, code := delegateHook(t, input); out != "" || code != 0 {
			t.Errorf("%s: printed %q, exit %d; want nothing, exit 0", name, out, code)
		}
	}
	cmd := exec.Command(sdlcBin, "--hook", "delegate")
	cmd.Stdin = strings.NewReader("not json")
	if out, err := cmd.Output(); len(out) != 0 || err != nil {
		t.Errorf("bad input: printed %q, err %v; want nothing, exit 0", out, err)
	}
}

// R60: on the session that showed the need, the 00:53 UTC turn of
// 2026-11-18 (transcript eb367696, its text cut out), the line comes
// before the ninth call.
func TestDelegateHookOnRecordedTurn(t *testing.T) {
	if testing.Short() {
		t.Skip("needs the built sdlc")
	}
	path, err := filepath.Abs("testdata/delegate-eb367696.jsonl")
	must(t, err)
	out, code := delegateHook(t, map[string]any{"hook_event_name": "PreToolUse", "transcript_path": path, "tool_name": "Bash", "tool_use_id": "toolu_01PGuEFCtqgJv6iYADcAX6XD"})
	if code != 0 || !strings.Contains(out, fable) {
		t.Fatalf("before the ninth call: printed %q, exit %d; want the line", out, code)
	}
}

// R60: hooks/hooks.json runs the hook before every tool call.
func TestDelegateHookInstalled(t *testing.T) {
	var h struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	must(t, json.Unmarshal([]byte(readRepoFile(t, "hooks/hooks.json")), &h))
	for _, e := range h.Hooks["PreToolUse"] {
		for _, c := range e.Hooks {
			if strings.HasSuffix(c.Command, "--hook delegate") && (e.Matcher == "" || e.Matcher == "*") {
				return
			}
		}
	}
	t.Fatal("hooks/hooks.json runs no sdlc --hook delegate on every PreToolUse")
}
