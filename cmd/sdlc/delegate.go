package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// Delegate is `sdlc --hook delegate`, run before each tool call (R60): it
// tells a Fable lead that has made eight tool calls since dk's last prompt,
// none of them Agent, to hand the rest to a background agent.
type Delegate struct{}

// delegateAfter is how many of its own tool calls a Fable lead makes in a
// turn before it is told to delegate.
const delegateAfter = 8

// delegateLine is what the lead reads, with its count of calls.
const delegateLine = "You run on Fable, the costliest model, and made %d tool calls this turn without an Agent call. If more than two calls remain, hand them to a background agent: Sonnet for mechanical work, opus for prose, design and nug edits."

// run prints the PreToolUse hook JSON that tells the lead, or nothing. It
// never blocks a call: any error, a missing transcript or a bad line
// prints nothing, and its only error is a failed write, which main drops.
func (Delegate) run(in io.Reader, out io.Writer) error {
	var hook struct {
		Transcript string `json:"transcript_path"`
		ToolUseID  string `json:"tool_use_id"`
		AgentID    string `json:"agent_id"`
	}
	if json.NewDecoder(in).Decode(&hook) != nil || hook.Transcript == "" || hook.AgentID != "" {
		return nil // a subagent's call is its own; it is not the lead
	}
	f, err := os.Open(hook.Transcript)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	n, err := delegateCount(f, hook.ToolUseID)
	if err != nil || n < delegateAfter {
		return nil
	}
	type specific struct {
		Event   string `json:"hookEventName"`
		Context string `json:"additionalContext"`
	}
	return json.NewEncoder(out).Encode(struct {
		Specific specific `json:"hookSpecificOutput"`
	}{specific{"PreToolUse", fmt.Sprintf(delegateLine, n)}})
}

// delegateCount is the lead's tool calls since dk's last prompt, but not
// the call this hook runs before (current), when the lead runs on Fable,
// has made no Agent call this turn and has not been told this turn; else 0.
// A subagent's entries (isSidechain) and a task-notification or a peer's
// message, which do not start a turn, are skipped.
func delegateCount(r io.Reader, current string) (int, error) {
	type block struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	var (
		model       string
		calls       int
		agent, told bool
	)
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var e struct {
				Type      string `json:"type"`
				Sidechain bool   `json:"isSidechain"`
				Meta      bool   `json:"isMeta"`
				Compact   bool   `json:"isCompactSummary"`
				Origin    *struct {
					Kind string `json:"kind"`
				} `json:"origin"`
				Message struct {
					Model   string          `json:"model"`
					Content json.RawMessage `json:"content"`
				} `json:"message"`
				Attachment struct {
					Type    string          `json:"type"`
					Content json.RawMessage `json:"content"`
				} `json:"attachment"`
			}
			if jerr := json.Unmarshal(line, &e); jerr != nil {
				return 0, jerr
			}
			switch {
			case e.Sidechain, e.Compact: // a compaction's summary goes on with the turn
			case e.Type == lineUser && dkPrompt(e.Meta, e.Origin != nil, e.Origin != nil && e.Origin.Kind == "human", e.Message.Content):
				calls, agent, told = 0, false, false
			case e.Type == lineAssistant:
				if e.Message.Model != "" && e.Message.Model != "<synthetic>" {
					model = e.Message.Model
				}
				var blocks []block
				_ = json.Unmarshal(e.Message.Content, &blocks) // a string content holds no call
				for _, b := range blocks {
					if b.Type != "tool_use" || b.ID == current && current != "" {
						continue
					}
					calls++
					agent = agent || b.Name == "Agent" || b.Name == "Task"
				}
			case e.Type == "attachment" && e.Attachment.Type == "hook_additional_context":
				told = told || strings.Contains(string(e.Attachment.Content), "You run on Fable, the costliest model")
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, err
		}
	}
	if !strings.Contains(model, "fable") || agent || told {
		return 0, nil
	}
	return calls, nil
}

// dkPrompt reports whether a user entry is dk's prompt, which starts a
// turn: its origin is human, or, in a transcript too old to name an
// origin, it is text that is not a tool's result, a harness note or a
// task-notification.
func dkPrompt(meta, hasOrigin, human bool, content json.RawMessage) bool {
	if meta {
		return false
	}
	if hasOrigin {
		return human
	}
	var text string
	if json.Unmarshal(content, &text) != nil {
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(content, &blocks) != nil || len(blocks) == 0 {
			return false
		}
		for _, b := range blocks {
			if b.Type == "tool_result" {
				return false
			}
		}
		text = blocks[0].Text
	}
	return !strings.HasPrefix(text, "<task-notification>") && !strings.HasPrefix(text, "<system-reminder>") && !strings.HasPrefix(text, "Another Claude session sent a message")
}

// sdlc delegate is one of the commands; its place orders --help.
var _ = addCommand(130, "delegate", "As --hook delegate, before each tool call: tell a Fable lead with eight tool calls this turn and no Agent call to hand the rest to a background agent.", func() cmd { return &Delegate{} }, `hidden:""`)

func (d Delegate) do(_ context.Context, e env) int {
	_ = d.run(e.in, e.out) // a hook that never blocks a call: a failed write exits 0 too
	return 0
}
