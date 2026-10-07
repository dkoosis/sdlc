package main

import (
	"strings"
	"testing"
	"time"
)

// A transcript becomes dk's typed prompts, each with what Claude did until
// the next: tool results, meta lines and commands are not prompts.
func TestTurns(t *testing.T) {
	transcript := strings.Join([]string{
		`{"type":"user","timestamp":"2026-10-05T09:00:00Z","message":{"content":"where is the sdlc playbook"}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"MNEMD_NUGBASE=~/n mnemd recall sdlc playbook"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"x"}]}}`,
		`{"type":"user","isMeta":true,"message":{"content":"Stop hook feedback: link it"}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"It is d183f5675b3d."}]}}`,
		`{"type":"user","message":{"content":"<command-name>/model</command-name>"}}`,
		`{"type":"user","timestamp":"2026-10-05T09:05:00Z","message":{"content":[{"type":"text","text":"no, the other one"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"mnemd capture --kind log hi"}}]}}`,
	}, "\n")
	ts, err := turns(strings.NewReader(transcript))
	if err != nil {
		t.Fatal(err)
	}
	if len(ts) != 2 {
		t.Fatalf("got %d turns, want 2: %+v", len(ts), ts)
	}
	first := ts[0]
	if first.prompt != "where is the sdlc playbook" || !first.recalled || first.edited || first.next != "no, the other one" || !strings.Contains(first.reply, "d183f5675b3d") {
		t.Errorf("first turn: %+v", first)
	}
	if !ts[1].edited {
		t.Errorf("a mnemd capture is a file edit: %+v", ts[1])
	}
	headless, _ := turns(strings.NewReader(`{"type":"user","entrypoint":"sdk-cli","message":{"content":"where is it"}}`))
	if len(headless) != 0 {
		t.Errorf("a headless session has no dk to ask: %+v", headless)
	}
}

// The leaned-on nug comes first: the one named most often, ties to the
// earliest; a hash that is no nug is not cited.
func TestCited(t *testing.T) {
	nug := func(id string) bool { return id != "0123456789ab" }
	got := cited("see aaaaaaaaaaaa, then bbbbbbbbbbbb (bbbbbbbbbbbb) and commit 0123456789ab", nug)
	if strings.Join(got, " ") != "bbbbbbbbbbbb aaaaaaaaaaaa" {
		t.Errorf("cited = %v", got)
	}
}

// Each ask rule earns a card; a nug recall put in the first three does not.
func TestAsk(t *testing.T) {
	for _, c := range []struct {
		rank, hits int
		next, want string
	}{
		{1, 0, "", "recall returned nothing"},
		{4, 9, "", "ranked below third"},
		{0, 9, "", "ranked below third"},
		{2, 9, "no, the one about pacing", "dk pushed back"},
		{3, 9, "thanks, now build it", ""},
	} {
		if got := ask(c.rank, c.hits, c.next); got != c.want {
			t.Errorf("ask(%d, %d, %q) = %q, want %q", c.rank, c.hits, c.next, got, c.want)
		}
	}
}

// No card for a prompt under 4 or over 30 words, a benchmark question,
// within 20 minutes of the last card, or after the day's fourth card.
func TestJudgeHolds(t *testing.T) {
	at := time.Date(2026, 10, 5, 9, 0, 0, 0, time.Local)
	bench := map[string]bool{"where is the sdlc playbook": true}
	ok := "which nug says how cards are paced"
	for prompt, want := range map[string]string{
		"pacing of cards":             "held: under 4 words",
		strings.Repeat("word ", 31):   "held: over 30 words",
		"Where is the  SDLC playbook": "held: already a benchmark question",
		ok:                            "card: ranked below third",
	} {
		var p pace
		if got := judge(turn{at: at, prompt: prompt}, 9, 9, &p, bench); got != want {
			t.Errorf("%q: %q, want %q", prompt, got, want)
		}
	}
	if got := judge(turn{at: at, prompt: ok, edited: true}, 9, 9, &pace{}, bench); got != "no card: made a file edit" {
		t.Errorf("edit: %q", got)
	}
	var p pace
	for _, c := range []struct {
		min  time.Duration
		want string
	}{{0, "card"}, {10, "held: within 20 minutes of the last card"}, {30, "card"}, {60, "card"}, {90, "card"}, {120, "held: 4 cards today"}} {
		if got := judge(turn{at: at.Add(c.min * time.Minute), prompt: ok}, 9, 9, &p, bench); !strings.HasPrefix(got, c.want) {
			t.Errorf("at +%dm: %q, want %q", c.min, got, c.want)
		}
	}
	if got := judge(turn{at: at.Add(24 * time.Hour), prompt: ok}, 9, 9, &p, bench); !strings.HasPrefix(got, "card") {
		t.Errorf("a new day: %q", got)
	}
}
