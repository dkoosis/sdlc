package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Card replays the pick card's detector (mnemd mn-f4l4.8), which the Stop
// hook will run: turns, cited and judge.
type Card struct {
	Transcripts []string `arg:"" type:"existingfile" help:"Transcripts to replay."`
	Days        int      `default:"14" help:"Replay only turns this many days old or newer."`
	Bench       string   `default:"~/Projects/dk/mnemd/bench/recall.json" type:"path" help:"mnemd's recall benchmark."`
}

// turn is a prompt dk typed and what Claude did until his next one; work is
// a file edit, a nug written, a bead changed, a PR or a commit.
type turn struct {
	at                  time.Time
	prompt, reply, next string
	work                bool
}

var (
	hex12    = regexp.MustCompile(`\b[0-9a-f]{12}\b`)
	didWork  = regexp.MustCompile(`^(Edit|Write|MultiEdit|NotebookEdit) |\bmnemd\b[^|;&\n]*\b(capture|correct|link|delete)\b|\bbd (create|update|close)\b|\bgh pr\b|\bgit commit\b`)
	pushback = regexp.MustCompile(`(?i)^\W*(no\b|nope|wrong|not (that|this|it|quite|what|the one)|that'?s not|i meant|you missed)`)
)

// turns reads one transcript; a headless one (sdk-cli) has no dk to ask.
func turns(r io.Reader) []turn {
	var ts []turn
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 256<<20)
	for sc.Scan() {
		var e struct {
			Type, Entrypoint string
			IsMeta           bool
			Timestamp        time.Time
			Message          struct{ Content json.RawMessage }
		}
		var bs []struct {
			Type, Text, Name string
			Input            struct{ Command string }
		}
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.IsMeta {
			continue
		} else if e.Entrypoint == "sdk-cli" {
			return nil
		}
		text, did, result := "", false, false
		if json.Unmarshal(e.Message.Content, &text) != nil && json.Unmarshal(e.Message.Content, &bs) != nil {
			continue
		}
		for _, b := range bs {
			text, result = text+b.Text, result || b.Type == "tool_result"
			did = did || didWork.MatchString(b.Name+" "+b.Input.Command)
		}
		n, text := len(ts), strings.TrimSpace(text)
		if e.Type == "assistant" && n > 0 {
			ts[n-1].reply, ts[n-1].work = ts[n-1].reply+text+"\n", ts[n-1].work || did
		} else if e.Type == "user" && !result && text != "" && !strings.HasPrefix(text, "<") && !strings.HasPrefix(text, "[Request interrupted") {
			if n > 0 {
				ts[n-1].next = text
			}
			ts = append(ts, turn{at: e.Timestamp, prompt: text})
		}
	}
	return ts
}

// cited is each nug the reply names, the one it leaned on first: named most
// often, ties to the earliest. isNug tells a nug id from a commit hash.
func cited(reply string, isNug func(string) bool) []string {
	var ids []string
	n := map[string]int{}
	for _, id := range hex12.FindAllString(reply, -1) {
		if n[id]++; n[id] == 1 && isNug(id) {
			ids = append(ids, id)
		}
	}
	slices.SortStableFunc(ids, func(a, b string) int { return n[b] - n[a] })
	return ids
}

// judge says whether a turn gets a card, given its leaned-on nug's rank for
// dk's words (0: not returned), how many nugs recall returned, the questions
// in bench/recall.json and the cards already shown, which a card joins.
func judge(t turn, rank, hits int, bench map[string]bool, shown *[]time.Time) string {
	day := func(at time.Time) string { return at.Local().Format(time.DateOnly) }
	today := len(slices.DeleteFunc(slices.Clone(*shown), func(c time.Time) bool { return day(c) != day(t.at) }))
	why := ""
	switch {
	case hits == 0:
		why = "recall returned nothing"
	case rank == 0 || rank > 3:
		why = "ranked below third"
	case pushback.MatchString(t.next):
		why = "dk pushed back"
	}
	words := len(strings.Fields(t.prompt))
	switch {
	case t.work:
		return "no card: the turn did work"
	case why == "":
		return "no card: recall did well"
	case words < 4 || words > 30:
		return "held: under 4 or over 30 words"
	case bench[norm(t.prompt)]:
		return "held: already a benchmark question"
	case len(*shown) > 0 && t.at.Sub((*shown)[len(*shown)-1]) < 20*time.Minute:
		return "held: within 20 minutes of the last card"
	case today >= 4:
		return "held: 4 cards today"
	}
	*shown = append(*shown, t.at)
	return "card: " + why
}

func norm(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }

// run prints one line per turn that cited a nug: its verdict, then each
// cited nug's rank for dk's words, the leaned-on one first.
func (c Card) run(ctx context.Context, out io.Writer) error {
	var b struct{ Rows []struct{ Question string } }
	raw, err := os.ReadFile(c.Bench)
	if err != nil || json.Unmarshal(raw, &b) != nil {
		return fmt.Errorf("bench %s: not readable", c.Bench)
	}
	bench, all, shown, s := map[string]bool{}, []turn{}, []time.Time{}, strings.Builder{}
	for _, r := range b.Rows {
		bench[norm(r.Question)] = true
	}
	for _, path := range c.Transcripts {
		raw, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("transcript: %w", err)
		}
		all = append(all, turns(strings.NewReader(string(raw)))...)
	}
	slices.SortFunc(all, func(a, b turn) int { return a.at.Compare(b.at) })
	isNug := func(id string) bool { _, err := command(ctx, "mnemd", "recall", "--id", id); return err == nil }
	for _, t := range all {
		ids := cited(t.reply, isNug)
		if len(ids) == 0 || time.Since(t.at) > time.Duration(c.Days)*24*time.Hour {
			continue
		}
		hits, err := command(ctx, "mnemd", "--json", "recall", "--limit", "0", "--", t.prompt)
		if err != nil {
			return err
		}
		lines, ranks := strings.Split(hits, "\n"), ""
		rank := func(id string) int {
			return slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, `"id":"`+id+`"`) }) + 1
		}
		for _, id := range ids {
			ranks += fmt.Sprintf(" %s#%d", id, rank(id))
		}
		verdict := judge(t, rank(ids[0]), len(strings.Fields(hits)), bench, &shown)
		fmt.Fprintf(&s, "%s %s;%s %.60q\n", t.at.Local().Format("2006-01-02 15:04"), verdict, ranks, t.prompt)
	}
	return write(out, s.String())
}
