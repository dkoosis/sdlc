package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// startItems names each kind of start-up text in a transcript's attachment
// lines. prompt_snapshot is a copy and hook_success repeats a hook's text, so
// neither is one.
var startItems = map[string]string{
	"skill_listing":           "skill list",
	"deferred_tools_delta":    "tool list",
	"mcp_instructions_delta":  "MCP instructions",
	"hook_additional_context": "hook context",
	"instructions":            "instruction files",
	"agent_listing_delta":     "agent list",
}

// attachment is the text an attachment line puts in the model's context:
// its content (a string or strings), the lines or blocks it adds, the tool
// definitions it surfaces and the instruction files it loads.
type attachment struct {
	Type                    string
	Content                 json.RawMessage
	AddedLines, AddedBlocks []string
	SurfacedDefinitions     json.RawMessage
	Files                   []struct{ Content string }
}

// size is the bytes of text a reaches the model with.
func (a *attachment) size() int {
	n := len(a.SurfacedDefinitions)
	var one string
	var many []string
	if json.Unmarshal(a.Content, &one) != nil {
		_ = json.Unmarshal(a.Content, &many) // another shape adds nothing
	}
	for _, s := range slices.Concat([]string{one}, many, a.AddedLines, a.AddedBlocks) {
		n += len(s)
	}
	for _, f := range a.Files {
		n += len(f.Content)
	}
	return n
}

// went is what a session's transcript says about how it went: the start-up
// text by item, each tool call's label by id, each tool result's size, the
// calls that failed by tool, the calls hooks refused by hook, and how often
// each identical call was made.
type went struct {
	start, failed, refused, calls map[string]int
	label                         map[string]string // a call's tool and description, by its id
	results                       []sized
}

// sized is a tool result: its call's label and its bytes of text.
type sized struct {
	label string
	bytes int
}

// howItWent is the "how the session went" block for the Claude Code
// transcript f, or nothing when f is empty or unreadable. It measures; the
// session judges (skills/wrap/SKILL.md). A line of another shape adds
// nothing, and a line with nothing to report is left out. The format is
// undocumented.
func howItWent(f string) string {
	if f == "" {
		return ""
	}
	t, err := readTranscript(f)
	src, rerr := os.ReadFile(f)
	if err != nil || rerr != nil {
		return ""
	}
	w := went{start: map[string]int{}, failed: map[string]int{}, refused: map[string]int{}, calls: map[string]int{}, label: map[string]string{}}
	replied := false
	for line := range strings.Lines(string(src)) {
		var e struct {
			Type       string
			Attachment *attachment
			Message    struct {
				Model   string
				Content json.RawMessage
			}
		}
		if decode(line, &e) != nil {
			continue
		}
		var parts []part
		_ = json.Unmarshal(e.Message.Content, &parts) // a string is dk's turn, with no call or result
		switch {
		case e.Type == "attachment" && e.Attachment != nil && !replied:
			if name, ok := startItems[e.Attachment.Type]; ok {
				w.start[name] += e.Attachment.size()
			}
		case e.Type == lineAssistant:
			replied = replied || e.Message.Model != "<synthetic>"
			w.called(parts)
		case e.Type == lineUser:
			w.returned(parts)
		}
	}
	return w.block(t.replies)
}

// called counts each tool call in parts and keeps its label.
func (w *went) called(parts []part) {
	for k := range parts {
		p := &parts[k]
		if p.Type != "tool_use" || p.ID == "" {
			continue
		}
		var in struct {
			Description string `json:"description"`
			Path        string `json:"file_path"`
			Pattern     string `json:"pattern"`
			Skill       string `json:"skill"`
			Query       string `json:"query"`
			URL         string `json:"url"`
			Command     string `json:"command"`
		}
		_ = json.Unmarshal(p.Input, &in) // a call with another input is named by its tool
		about := cmp.Or(in.Description, in.Path, in.Pattern, in.Skill, in.Query, in.URL, in.Command)
		if about, _, _ = strings.Cut(about, "\n"); len([]rune(about)) > 60 {
			about = string([]rune(about)[:60]) + "…"
		}
		w.label[p.ID] = strings.TrimSuffix(p.Name+": "+about, ": ")
		w.calls[w.label[p.ID]+"\x00"+string(p.Input)]++
	}
}

// returned reads each tool result in parts once, by its call's id: its size,
// and whether the call failed or a hook refused it. A refusal is not also a
// failure.
func (w *went) returned(parts []part) {
	for k := range parts {
		p := &parts[k]
		label, ok := w.label[p.ToolUseID]
		if p.Type != "tool_result" || !ok {
			continue
		}
		delete(w.label, p.ToolUseID) // a result the transcript repeats counts once
		text := toolText(p.Content)
		w.results = append(w.results, sized{label, len(text)})
		tool, _, _ := strings.Cut(label, ": ")
		switch hook, refused := refusedBy(text); {
		case p.IsError && refused:
			w.refused[hook]++
		case p.IsError:
			w.failed[tool]++
		}
	}
}

// hookRefusal is how Claude Code words a tool result a hook refused:
// "PreToolUse:Bash hook error: [<command>]: <its message>".
var hookRefusal = regexp.MustCompile(`hook error: \[([^\]]*)\]`)

// refusedBy is the hook that refused a call, by its script's file name, or
// its command when it names no file.
func refusedBy(text string) (string, bool) {
	m := hookRefusal.FindStringSubmatch(text)
	if m == nil {
		return "", false
	}
	name := m[1]
	for f := range strings.FieldsSeq(m[1]) {
		if f = strings.Trim(f, `"'\`); strings.Contains(f, "/") {
			name = filepath.Base(f)
		}
	}
	return name, true
}

// block prints what w measured and the context size of replies, a line for
// each that has something to report, under its heading; or nothing.
func (w *went) block(replies []reply) string {
	var lines []string
	first, peak := 0, 0
	for _, r := range replies {
		if r.used == nil {
			continue
		}
		size := r.used.Input + r.used.Read + r.used.Write
		if first == 0 {
			first = size
		}
		peak = max(peak, size)
	}
	if first > 0 {
		lines = append(lines, fmt.Sprintf("context: %dk tokens at the first reply, %dk at most", (first+500)/1000, (peak+500)/1000))
	}
	var start []string
	for _, name := range ranked(w.start) {
		if kb := (w.start[name] + 500) / 1000; kb > 0 && len(start) < 3 {
			start = append(start, fmt.Sprintf("%s %d KB", name, kb))
		}
	}
	slices.SortStableFunc(w.results, func(a, b sized) int { return b.bytes - a.bytes })
	var results []string
	for _, r := range w.results[:min(3, len(w.results))] {
		if kb := (r.bytes + 500) / 1000; kb > 0 {
			results = append(results, fmt.Sprintf("%d KB %s", kb, r.label))
		}
	}
	var repeated []string
	for _, call := range ranked(w.calls) {
		if n := w.calls[call]; n >= 3 && len(repeated) < 3 {
			label, _, _ := strings.Cut(call, "\x00")
			repeated = append(repeated, fmt.Sprintf("%d times %s", n, label))
		}
	}
	lines = append(lines, headed("largest at start", start), headed("largest results", results),
		headed("failed calls", counted(w.failed)), headed("hook refusals", counted(w.refused)), headed("repeated calls", repeated))
	lines = slices.DeleteFunc(lines, func(l string) bool { return l == "" })
	if len(lines) == 0 {
		return ""
	}
	return "how the session went:\n  " + strings.Join(lines, "\n  ") + "\n"
}

// headed is name and its items on one line, or nothing when there are none.
func headed(name string, items []string) string {
	if len(items) == 0 {
		return ""
	}
	return name + ": " + strings.Join(items, ", ")
}

// counted is each key of m with its count, the most first.
func counted(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for _, k := range ranked(m) {
		out = append(out, fmt.Sprintf("%d %s", m[k], k))
	}
	return out
}

// ranked is m's keys, the largest value first, then by name.
func ranked(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int { return cmp.Or(m[b]-m[a], strings.Compare(a, b)) })
	return keys
}
