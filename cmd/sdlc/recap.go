package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// transcripts is the folder where Claude Code keeps the transcripts of
// sessions opened in dir: dir with each character not a letter or digit as -.
func transcripts(home, dir string) string {
	return filepath.Join(home, ".claude", "projects", regexp.MustCompile(`[^a-zA-Z0-9]`).ReplaceAllString(dir, "-"))
}

// lastRecap is what the banner shows of the last session: the newest recap
// Claude Code saved (a line with subtype away_summary) in any transcript in
// folder but current's, dated. Sessions run side by side, so it goes by the
// recap's own time; a transcript last written before the best recap found
// cannot hold a newer one, so the walk stops there. The transcript format is
// undocumented; with no recap found it says so, and never shows anything
// older or derived.
func lastRecap(folder, current string) string {
	files, _ := filepath.Glob(filepath.Join(folder, "*.jsonl"))
	mod := map[string]time.Time{}
	for _, f := range files {
		if fi, err := os.Stat(f); err == nil {
			mod[f] = fi.ModTime()
		}
	}
	slices.SortFunc(files, func(a, b string) int { return mod[b].Compare(mod[a]) })
	var best recap
	for _, f := range files {
		if mod[f].Before(best.at) {
			break
		}
		if filepath.Base(f) == current+".jsonl" {
			continue
		}
		if r := recapIn(f); r.at.After(best.at) {
			best = r
		}
	}
	if best.text == "" {
		return "Last time: no recap found"
	}
	return "Last time (" + best.at.Local().Format("01-02") + "): " + best.text
}

// recap is a recap's text and when Claude Code wrote it.
type recap struct {
	at   time.Time
	text string
}

// recapIn is the newest recap in the transcript f (readTranscript).
func recapIn(f string) recap {
	t, _ := readTranscript(f)
	return t.recap
}

// transcript is what sdlc reads of one transcript: its newest recap, a
// recap with no readable time not being one; the time of each line; each
// assistant reply; whether a headless claude (entrypoint sdk-cli) wrote
// it; the text after "▶ Next" on its first SessionStart banner, and when;
// its first work; the questions dk was asked, and whether sdlc:charter or
// sdlc:triage ran in it. The format is undocumented: one JSON line per event.
type transcript struct {
	recap    recap
	times    []time.Time
	replies  []reply
	headless bool
	next     string
	nextAt   time.Time
	first    firstWork
	answers  []answer
	grilled  bool
}

// firstWork is a session's first sdlc start, ship or merge (nug d2cbc2487203),
// and the bead or PR it names; verb is "" when the session has none.
type firstWork struct {
	verb string
	bead string
	pr   int
}

var (
	// beadRef finds a bead's id, such as sdlc-sku.3, and not a branch
	// name such as north-star.
	beadRef = regexp.MustCompile(`\b[a-z][a-z0-9]*-[a-z0-9]{3}(?:\.\d+)*\b`)
	// sdlcRun finds sdlc start, ship or merge run as a command, not named
	// in a string or a heredoc's text, and the rest of that command.
	sdlcRun   = regexp.MustCompile(`(?:^|[;&|(\n])\s*(?:\S*/)?sdlc\s+(start|ship|merge)\b([^\n;&|]*)`)
	closesArg = regexp.MustCompile(`--closes[ =]` + beadRef.String())
	prNum     = regexp.MustCompile(`(?:^|\s)#?(\d+)(?:\s|$)`)
)

// workIn is the work verb does, given the rest of its command or its
// skill's args, on branch: start names its bead; ship the bead it closes,
// else its branch's; merge its PR.
func workIn(verb, rest, branch string) firstWork {
	w := firstWork{verb: verb}
	switch verb {
	case "start":
		w.bead = beadRef.FindString(rest)
	case "ship":
		if m := closesArg.FindString(rest); m != "" {
			w.bead = beadRef.FindString(m[len("--closes "):])
		} else {
			w.bead = beadOf(branch)
		}
	case "merge":
		if m := prNum.FindStringSubmatch(rest); m != nil {
			w.pr, _ = strconv.Atoi(m[1])
		}
	}
	return w
}

// workRun is the first sdlc start, ship or merge command runs, on branch:
// one inside a quoted string, after an odd number of ", is text, and one
// with --help does no work.
func workRun(command, branch string) firstWork {
	for _, m := range sdlcRun.FindAllStringSubmatchIndex(command, -1) {
		verb, rest := command[m[2]:m[3]], command[m[4]:m[5]]
		if strings.Count(command[:m[0]], `"`)%2 == 0 && !strings.Contains(rest, "--help") {
			return workIn(verb, rest, branch)
		}
	}
	return firstWork{}
}

// beadOf is the bead a branch is for, by the id it starts with, or "".
func beadOf(branch string) string {
	if loc := beadRef.FindStringIndex(branch); len(loc) > 0 && loc[0] == 0 {
		return branch[:loc[1]]
	}
	return ""
}

// answer is a reply of dk's: a turn he typed, or his answer to an
// AskUserQuestion call; when, and whether it only confirmed a
// recommendation before it (confirmOnly): that call, or assistant text
// since his last turn that ends in ? or says it recommends.
type answer struct {
	at      time.Time
	confirm bool
}

// reply is an assistant reply: when, the model, and its tokens (nil when
// the line carries none). A reply written over several lines is one.
type reply struct {
	at    time.Time
	model string
	used  *tokens
}

// tokens is a reply's usage; Cache.Hour is the part of Write cached for
// an hour.
type tokens struct {
	Input  int `json:"input_tokens"`
	Output int `json:"output_tokens"`
	Write  int `json:"cache_creation_input_tokens"`
	Read   int `json:"cache_read_input_tokens"`
	Cache  struct {
		Hour int `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

// readTranscript reads the transcript f once. Only a recap or an assistant
// line is decoded; the others give only their time.
func readTranscript(f string) (transcript, error) {
	var t transcript
	src, err := os.ReadFile(f)
	if err != nil {
		return t, err
	}
	byID := map[string]int{}
	pending := map[string]bool{} // each AskUserQuestion call not yet answered, by id
	viaHelp := false             // sdlc:help loaded: it runs an unlisted skill by reading its SKILL.md
	var last asked
	for line := range strings.Lines(string(src)) {
		var at time.Time
		if _, rest, ok := strings.Cut(line, `"timestamp":"`); ok {
			if at, err = time.Parse(time.RFC3339, rest[:strings.IndexByte(rest+`"`, '"')]); err == nil {
				t.times = append(t.times, at)
			}
		}
		if t.nextAt.IsZero() && strings.Contains(line, `"type":"attachment"`) && strings.Contains(line, "SessionStart") {
			if _, rest, ok := strings.Cut(line, "▶ Next"); ok {
				rest, _, _ = strings.Cut(rest, `\n`) // the banner is JSON in JSON: its newlines are escaped twice
				t.next = strings.TrimRight(rest, `\`)
				t.nextAt = at
			}
		}
		if !t.headless && strings.Contains(line, `"entrypoint":"sdk-cli"`) {
			t.headless = true
		}
		if strings.Contains(line, `"away_summary"`) {
			var e struct{ Subtype, Content, Timestamp string }
			if decode(line, &e) != nil || e.Subtype != "away_summary" || e.Content == "" {
				continue
			}
			at, err := time.Parse(time.RFC3339, e.Timestamp)
			if err == nil && at.After(t.recap.at) {
				t.recap = recap{at: at, text: strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(e.Content), "(disable recaps in /config)"))}
			}
			continue
		}
		if strings.Contains(line, `"queued_command"`) && strings.Contains(line, `"origin":{"kind":"human"}`) { // a turn dk typed while Claude worked
			var e struct {
				Timestamp  string
				Attachment struct {
					Type   string
					Prompt json.RawMessage // a string, or text and image blocks
				}
			}
			if decode(line, &e) == nil && e.Attachment.Type == "queued_command" {
				if said := toolText(e.Attachment.Prompt); !strings.HasPrefix(said, "<") {
					at, _ := time.Parse(time.RFC3339, e.Timestamp)
					t.reply(at, said, &last)
				}
			}
			continue
		}
		if strings.Contains(line, `"type":"user"`) && (strings.Contains(line, `"role":"user","content":"`) || strings.Contains(line, `"role":"user","content":[{"type":"text"`) || len(pending) > 0 || strings.Contains(line, "<command-name>/sdlc:")) {
			t.readTurn(line, pending, &last)
			viaHelp = viaHelp || strings.Contains(line, "<command-name>/sdlc:help<")
			continue
		}
		if !strings.Contains(line, `"type":"assistant"`) {
			continue
		}
		var e struct {
			Type, Timestamp, GitBranch string
			Message                    struct {
				ID, Model string
				Usage     *tokens
				Content   []part
			}
		}
		if decode(line, &e) != nil || e.Type != "assistant" || e.Message.Model == "<synthetic>" { // Claude Code's own note, no model's reply
			continue
		}
		at, _ = time.Parse(time.RFC3339, e.Timestamp)
		for k := range e.Message.Content {
			p := &e.Message.Content[k]
			if p.Type == blockText {
				last = asked{p.Text, last.recommends || strings.Contains(strings.ToLower(p.Text), "recommend")}
			}
			if p.Type != "tool_use" {
				continue
			}
			if p.Name == "AskUserQuestion" {
				pending[p.ID] = true
				last = asked{} // the call is the question; text before it is not another
			}
			var in struct {
				Command string `json:"command"`
				Skill   string `json:"skill"`
				Args    string `json:"args"`
				Path    string `json:"file_path"`
			}
			if (p.Name != "Bash" && p.Name != "Skill" && p.Name != "Read") || json.Unmarshal(p.Input, &in) != nil {
				continue
			}
			switch {
			case in.Skill == "sdlc:help":
				viaHelp = true
			case p.Name == "Read":
				if viaHelp && (strings.HasSuffix(in.Path, "/skills/charter/SKILL.md") || strings.HasSuffix(in.Path, "/skills/triage/SKILL.md")) {
					t.grilled = true
				}
			case p.Name == "Bash" && t.first.verb == "":
				t.first = workRun(in.Command, e.GitBranch)
			case in.Skill == "sdlc:ship" || in.Skill == "sdlc:merge":
				if t.first.verb == "" {
					t.first = workIn(strings.TrimPrefix(in.Skill, "sdlc:"), in.Args, e.GitBranch)
				}
			// sdlc:brief is the retired name of sdlc:charter; old transcripts carry it.
			case in.Skill == "sdlc:charter" || in.Skill == "sdlc:brief" || in.Skill == "sdlc:triage":
				t.grilled = true
			}
		}
		r := reply{at: at, model: e.Message.Model, used: e.Message.Usage}
		if i, ok := byID[e.Message.ID]; ok && e.Message.ID != "" {
			t.replies[i] = r
			continue
		}
		byID[e.Message.ID] = len(t.replies)
		t.replies = append(t.replies, r)
	}
	return t, nil
}

// part is a block of a message's content: text, a tool call or its result.
type part struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Name      string          `json:"name"`
	ID        string          `json:"id"`
	Input     json.RawMessage `json:"input"` // decoded only for Bash, Skill and Read, as another tool's may not fit
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"` // a tool result's: a string or text blocks
}

// asked is what the assistant said since dk's turn: its latest text, and
// whether any of it said it recommends.
type asked struct {
	text       string
	recommends bool
}

// readTurn reads a user line: dk's turn, a reply to last, typed or with an
// image, or the result of a pending AskUserQuestion call. An sdlc:charter or
// sdlc:triage typed as a command marks the session grilled. A line Claude
// Code wrote (isMeta, a compaction summary, a command or its output) is not
// dk's turn.
func (t *transcript) readTurn(line string, pending map[string]bool, last *asked) {
	var e struct {
		Timestamp        string
		IsMeta           bool
		IsCompactSummary bool
		Message          struct{ Content json.RawMessage }
	}
	if decode(line, &e) != nil {
		return
	}
	at, _ := time.Parse(time.RFC3339, e.Timestamp)
	var said string
	if json.Unmarshal(e.Message.Content, &said) == nil {
		if strings.Contains(said, "<command-name>/sdlc:charter<") || strings.Contains(said, "<command-name>/sdlc:brief<") || strings.Contains(said, "<command-name>/sdlc:triage<") {
			t.grilled = true
		}
		if e.IsMeta || e.IsCompactSummary || strings.HasPrefix(said, "<") || strings.HasPrefix(said, "Another Claude session sent a message") {
			return
		}
		t.reply(at, said, last)
		return
	}
	var parts []part
	if json.Unmarshal(e.Message.Content, &parts) != nil {
		return
	}
	said = ""
	var saidSb334 strings.Builder
	for k := range parts {
		p := &parts[k]
		if p.Type == "text" {
			saidSb334.WriteString(p.Text + "\n")
		}
		if p.Type != "tool_result" || !pending[p.ToolUseID] {
			continue
		}
		delete(pending, p.ToolUseID)
		answers := answered.FindAllStringSubmatch(toolText(p.Content), -1)
		if len(answers) == 0 { // dk interrupted the call: no answer, and his next turn is his reply
			continue
		}
		t.answers = append(t.answers, answer{at: at, confirm: !slices.ContainsFunc(answers, func(a []string) bool { return !strings.Contains(a[1], "(Recommended)") })})
	}
	said += saidSb334.String()
	if len(parts) > 0 && parts[0].Type == "text" && !e.IsMeta && !strings.HasPrefix(said, "[Request interrupted") {
		t.reply(at, said, last)
	}
}

// reply records dk's turn said, at at, as an answer to last, and clears last.
func (t *transcript) reply(at time.Time, said string, last *asked) {
	recommended := strings.HasSuffix(strings.TrimSpace(last.text), "?") || last.recommends
	t.answers = append(t.answers, answer{at: at, confirm: recommended && confirmOnly(said)})
	*last = asked{}
}

// toolText is a tool result's text: its content is a string, or text blocks.
func toolText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}
	var blocks []struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(content, &blocks)
	var textSb368 strings.Builder
	for _, b := range blocks {
		textSb368.WriteString(b.Text + "\n")
	}
	text += textSb368.String()
	return text
}

// answered finds each answer in an AskUserQuestion result, which reads
// `"question"="answer"`.
var answered = regexp.MustCompile(`"="([^"]*)"`)

// confirmOnly is whether dk's answer only confirms: one or two words, each
// from a short list (epic sdlc-sku).
func confirmOnly(said string) bool {
	words := strings.Fields(strings.ToLower(strings.Trim(strings.TrimSpace(said), ".!")))
	return len(words) > 0 && len(words) <= 2 && !slices.ContainsFunc(words, func(w string) bool {
		return !slices.Contains([]string{"yes", "agree", "confirm", "approve", "ok", "go"}, strings.Trim(w, ".,!"))
	})
}

// blockText is the type of a transcript block that holds text.
const blockText = "text"
