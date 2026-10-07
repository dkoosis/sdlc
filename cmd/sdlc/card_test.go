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
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"mnemd recall sdlc playbook"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"x"}]}}`,
		`{"type":"user","isMeta":true,"message":{"content":"Stop hook feedback: link it"}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"It is d183f5675b3d."}]}}`,
		`{"type":"user","message":{"content":"<command-name>/model</command-name>"}}`,
		`{"type":"user","timestamp":"2026-10-05T09:05:00Z","message":{"content":[{"type":"text","text":"no, the other one"}]}}`,
	}, "\n")
	ts := turns(strings.NewReader(transcript))
	if len(ts) != 2 {
		t.Fatalf("got %d turns, want 2: %+v", len(ts), ts)
	}
	if f := ts[0]; f.prompt != "where is the sdlc playbook" || f.work || f.next != "no, the other one" || !strings.Contains(f.reply, "d183f5675b3d") {
		t.Errorf("first turn: %+v", f)
	}
	if got := turns(strings.NewReader(`{"type":"user","entrypoint":"sdk-cli","message":{"content":"where is it"}}`)); len(got) != 0 {
		t.Errorf("a headless session has no dk to ask: %+v", got)
	}
}

// A turn that edited a file, wrote a nug, changed a bead, touched a PR or
// committed did work, and gets no card.
func TestTurnsWork(t *testing.T) {
	for tool, input := range map[string]string{
		"Edit":   `{"file_path":"x"}`,
		"Bash":   `{"command":"mnemd capture --kind log hi"}`,
		"Bash ":  `{"command":"bd create --title x"}`,
		" Bash":  `{"command":"cd x && gh pr view 3"}`,
		"Bash  ": `{"command":"git commit -m x"}`,
	} {
		tr := `{"type":"user","message":{"content":"make the bug bead"}}` + "\n" +
			`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"` + strings.TrimSpace(tool) + `","input":` + input + `}]}}`
		if ts := turns(strings.NewReader(tr)); len(ts) != 1 || !ts[0].work {
			t.Errorf("%s %s: %+v", tool, input, ts)
		}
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
func TestJudgeAsks(t *testing.T) {
	ok := "which nug says how cards are paced"
	for _, c := range []struct {
		rank, hits int
		next, want string
	}{
		{1, 0, "", "card: recall returned nothing"},
		{4, 9, "", "card: ranked below third"},
		{0, 9, "", "card: ranked below third"},
		{2, 9, "no, the one about pacing", "card: dk pushed back"},
		{3, 9, "thanks, now build it", "no card: recall did well"},
	} {
		var shown []time.Time
		if got := judge(turn{prompt: ok, next: c.next}, c.rank, c.hits, nil, &shown); got != c.want {
			t.Errorf("rank %d, hits %d, next %q: %q, want %q", c.rank, c.hits, c.next, got, c.want)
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
		"pacing of cards":             "held: under 4 or over 30 words",
		strings.Repeat("word ", 31):   "held: under 4 or over 30 words",
		"Where is the  SDLC playbook": "held: already a benchmark question",
		ok:                            "card: ranked below third",
	} {
		var shown []time.Time
		if got := judge(turn{at: at, prompt: prompt}, 9, 9, bench, &shown); got != want {
			t.Errorf("%q: %q, want %q", prompt, got, want)
		}
	}
	var shown []time.Time
	for _, c := range []struct {
		min  time.Duration
		want string
	}{{0, "card"}, {10, "held: within 20 minutes of the last card"}, {30, "card"}, {60, "card"}, {90, "card"}, {120, "held: 4 cards today"}, {24 * 60, "card"}} {
		if got := judge(turn{at: at.Add(c.min * time.Minute), prompt: ok}, 9, 9, bench, &shown); !strings.HasPrefix(got, c.want) {
			t.Errorf("at +%dm: %q, want %q", c.min, got, c.want)
		}
	}
}
