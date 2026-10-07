package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The pick card (mnemd mn-f4l4.8): after a memory turn where recall did
// badly on dk's words, Claude shows a card naming the nug the reply leaned
// on, and dk's pick becomes a benchmark question. A memory turn is found by
// what Claude did: the reply cites a nug id or the turn ran mnemd recall.
// This file is the detector the Stop hook will run; `sdlc card` replays it
// over past transcripts.

// turn is one prompt dk typed and what Claude did until his next one.
type turn struct {
	at       time.Time
	prompt   string
	reply    string // every text block Claude wrote
	recalled bool   // ran mnemd recall
	edited   bool   // made a file edit; a mnemd write is one
	next     string // dk's next prompt, "" when there is none yet
}

var (
	hex12     = regexp.MustCompile(`(?:^|[^0-9a-f])([0-9a-f]{12})(?:$|[^0-9a-f])`)
	ranRecall = regexp.MustCompile(`\bmnemd\b[^|;&\n]*\brecall\b`)
	wroteNug  = regexp.MustCompile(`\bmnemd\b[^|;&\n]*\b(capture|correct|link|delete)\b`)
	pushback  = regexp.MustCompile(`(?i)^\W*(no\b|nope|wrong|not (that|this|it|quite|what|the one)|that'?s not|that isn'?t|i meant|you missed)`)
)

// turns reads one transcript. A headless session (sdk-cli) has no dk to
// show a card to, so it has no turns.
func turns(r io.Reader) ([]turn, error) {
	var ts []turn
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadBytes('\n')
		var e struct {
			Type, Entrypoint string
			IsMeta           bool `json:"isMeta"`
			Timestamp        time.Time
			Message          struct{ Content json.RawMessage }
		}
		if json.Unmarshal(line, &e) == nil && !e.IsMeta {
			if e.Entrypoint == "sdk-cli" {
				return nil, nil
			}
			ts = addEntry(ts, e.Type, e.Timestamp, e.Message.Content)
		}
		if errors.Is(err, io.EOF) {
			return ts, nil
		}
		if err != nil {
			return nil, fmt.Errorf("transcript: %w", err)
		}
	}
}

func addEntry(ts []turn, kind string, at time.Time, content json.RawMessage) []turn {
	var s string
	var blocks []struct {
		Type, Text, Name string
		Input            struct{ Command string }
	}
	if json.Unmarshal(content, &s) != nil && json.Unmarshal(content, &blocks) != nil {
		return ts
	}
	if kind == "user" {
		for _, b := range blocks {
			if b.Type == "tool_result" {
				return ts
			}
			s += b.Text
		}
		s = strings.TrimSpace(s)
		if s == "" || strings.HasPrefix(s, "<") || strings.HasPrefix(s, "[Request interrupted") {
			return ts
		}
		if n := len(ts); n > 0 {
			ts[n-1].next = s
		}
		return append(ts, turn{at: at, prompt: s})
	}
	if kind != "assistant" || len(ts) == 0 {
		return ts
	}
	t := &ts[len(ts)-1]
	for _, b := range blocks {
		switch {
		case b.Type == "text":
			t.reply += b.Text + "\n"
		case b.Type != "tool_use":
		case slices.Contains([]string{"Edit", "Write", "MultiEdit", "NotebookEdit"}, b.Name),
			b.Name == "Bash" && wroteNug.MatchString(b.Input.Command):
			t.edited = true
		case b.Name == "Bash" && ranRecall.MatchString(b.Input.Command):
			t.recalled = true
		}
	}
	return ts
}

// cited is each nug id the reply names, the one it leaned on first: the
// id named most often, ties to the earliest. isNug tells a nug id from a
// commit or a content hash.
func cited(reply string, isNug func(string) bool) []string {
	var ids []string
	n := map[string]int{}
	for _, m := range hex12.FindAllStringSubmatch(reply, -1) {
		if n[m[1]] == 0 && !isNug(m[1]) {
			continue
		}
		if n[m[1]]++; n[m[1]] == 1 {
			ids = append(ids, m[1])
		}
	}
	slices.SortStableFunc(ids, func(a, b string) int { return n[b] - n[a] })
	return ids
}

// ask is why a memory turn earns a card, "" when it does not: rank is the
// leaned-on nug's rank for dk's words (0 when recall did not return it),
// hits how many nugs recall returned, next dk's next prompt.
func ask(rank, hits int, next string) string {
	switch {
	case hits == 0:
		return "recall returned nothing"
	case rank == 0 || rank > 3:
		return "ranked below third"
	case pushback.MatchString(next):
		return "dk pushed back"
	}
	return ""
}

// judge is what the hook does after a memory turn whose reply leaned on
// a nug that ranked rank for dk's words: "card: <ask rule>" when it shows
// the card (and p counts it), else why not.
func judge(t turn, rank, hits int, p *pace, bench map[string]bool) string {
	why := ask(rank, hits, t.next)
	hold := p.hold(t.prompt, t.at, bench)
	switch {
	case t.edited:
		return "no card: made a file edit"
	case why == "":
		return "no card: recall did well"
	case hold != "":
		return "held: " + hold
	}
	p.show(t.at)
	return "card: " + why
}

// pace is the cards already shown: when the last one was and how many today.
type pace struct {
	last  time.Time
	day   string
	shown int
}

// hold is why a card that earned its place is not shown, "" when it is.
// bench holds the questions already in mnemd's bench/recall.json.
func (p pace) hold(prompt string, at time.Time, bench map[string]bool) string {
	n := len(strings.Fields(prompt))
	switch {
	case n < 4:
		return "under 4 words"
	case n > 30:
		return "over 30 words"
	case bench[norm(prompt)]:
		return "already a benchmark question"
	case at.Sub(p.last) < 20*time.Minute:
		return "within 20 minutes of the last card"
	case p.day == at.Local().Format(time.DateOnly) && p.shown >= 4:
		return "4 cards today"
	}
	return ""
}

func (p *pace) show(at time.Time) {
	if d := at.Local().Format(time.DateOnly); d != p.day {
		p.day, p.shown = d, 0
	}
	p.shown++
	p.last = at
}

func norm(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// benchQuestions reads the questions of mnemd's bench/recall.json.
func benchQuestions(path string) (map[string]bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("bench: %w", err)
	}
	var f struct{ Rows []struct{ Question string } }
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("bench %s: %w", path, err)
	}
	q := map[string]bool{}
	for _, r := range f.Rows {
		q[norm(r.Question)] = true
	}
	return q, nil
}

// recall is the ids mnemd ranks for words, best first, from the nugbase
// MNEMD_NUGBASE names.
func recall(ctx context.Context, words string) ([]string, error) {
	out, err := command(ctx, "mnemd", "--json", "recall", "--limit", "0", "--", words)
	var ids []string
	for line := range strings.Lines(out) {
		var h struct{ ID string }
		if json.Unmarshal([]byte(line), &h) == nil && h.ID != "" {
			ids = append(ids, h.ID)
		}
	}
	return ids, err
}

// Card replays the detector over past transcripts and prints the cards it
// would have shown.
type Card struct {
	Days        int    `help:"How many days back to replay." default:"14"`
	Transcripts string `help:"Claude Code's transcripts." default:"~/.claude/projects" type:"path"`
	Bench       string `help:"mnemd's recall benchmark." default:"~/Projects/dk/mnemd/bench/recall.json" type:"path"`
}

func (c Card) run(ctx context.Context, out io.Writer) error {
	bench, err := benchQuestions(c.Bench)
	if err != nil {
		return err
	}
	since := time.Now().AddDate(0, 0, -c.Days)
	var all []turn
	err = filepath.WalkDir(c.Transcripts, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".jsonl") || strings.Contains(path, "/subagents/") {
			return err
		}
		if info, err := d.Info(); err != nil || info.ModTime().Before(since) {
			return err
		}
		f, err := os.Open(path)
		if err != nil {
			return fmt.Errorf("transcript: %w", err)
		}
		defer func() { _ = f.Close() }()
		ts, err := turns(f)
		all = append(all, ts...)
		return err
	})
	if err != nil {
		return err
	}
	slices.SortFunc(all, func(a, b turn) int { return a.at.Compare(b.at) })
	nugs := map[string]bool{}
	isNug := func(id string) bool {
		if _, ok := nugs[id]; !ok {
			_, err := command(ctx, "mnemd", "--json", "recall", "--id", id)
			nugs[id] = err == nil
		}
		return nugs[id]
	}
	var b strings.Builder
	var p pace
	counts := map[string]int{}
	day := ""
	for _, t := range all {
		ids := cited(t.reply, isNug)
		if t.at.Before(since) || (len(ids) == 0 && !t.recalled) {
			continue
		}
		counts["memory turns"]++
		if d := t.at.Local().Format(time.DateOnly); d != day {
			day = d
			fmt.Fprintf(&b, "%s\n", d)
		}
		verdict, ranks := "no nug cited", ""
		if len(ids) > 0 {
			hits, err := recall(ctx, t.prompt)
			if err != nil {
				return err
			}
			for i, id := range ids {
				ranks += fmt.Sprintf(" %s#%d", id, slices.Index(hits, id)+1)
				if i == 0 {
					ranks += "*"
				}
			}
			rank := slices.Index(hits, ids[0]) + 1
			verdict = judge(t, rank, len(hits), &p, bench)
			if strings.HasPrefix(verdict, "card") {
				counts["cards on "+day]++
				if rank == 0 || rank > 3 {
					counts["cards with rank above 3"]++
				}
			}
		}
		counts[verdict]++
		fmt.Fprintf(&b, "  %s  %-40.40q %s;%s\n", t.at.Local().Format("15:04"), t.prompt, verdict, ranks)
	}
	b.WriteString("\n* the nug the reply leaned on; #0 = recall did not return it\n\n")
	for _, k := range slices.Sorted(maps.Keys(counts)) {
		fmt.Fprintf(&b, "%-32s %d\n", k, counts[k])
	}
	return write(out, b.String())
}
