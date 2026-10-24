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
// and its first work. The format is undocumented: one JSON line per event.
type transcript struct {
	recap    recap
	times    []time.Time
	replies  []reply
	headless bool
	next     string
	nextAt   time.Time
	first    firstWork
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
	if loc := beadRef.FindStringIndex(branch); loc != nil && loc[0] == 0 {
		return branch[:loc[1]]
	}
	return ""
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
		if !strings.Contains(line, `"type":"assistant"`) {
			continue
		}
		var e struct {
			Type, Timestamp, GitBranch string
			Message                    struct {
				ID, Model string
				Usage     *tokens
				Content   []struct {
					Type, Name string
					Input      json.RawMessage // decoded only for Bash and Skill, as another tool's may not fit
				}
			}
		}
		if decode(line, &e) != nil || e.Type != "assistant" || e.Message.Model == "<synthetic>" { // Claude Code's own note, no model's reply
			continue
		}
		for _, c := range e.Message.Content {
			if t.first.verb != "" || c.Type != "tool_use" {
				continue
			}
			var in struct{ Command, Skill, Args string }
			if (c.Name != "Bash" && c.Name != "Skill") || json.Unmarshal(c.Input, &in) != nil {
				continue
			}
			switch {
			case c.Name == "Bash":
				t.first = workRun(in.Command, e.GitBranch)
			case in.Skill == "sdlc:ship" || in.Skill == "sdlc:merge":
				t.first = workIn(strings.TrimPrefix(in.Skill, "sdlc:"), in.Args, e.GitBranch)
			}
		}
		at, _ = time.Parse(time.RFC3339, e.Timestamp)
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
