package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// snipe risk's JSON as its contract shows it; a degraded one merges on green CI, and the banner says why.
// A bot's own limit notice on a PR benches it until the day the notice
// names, or a default, with the notice's first line; a later bench is
// never shortened, and anyone else quoting a notice benches no one.
func TestBenchNotices(t *testing.T) {
	now := time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC)
	cubicSays := "cubic can't start this review because your workspace has reached its monthly review limit.\n\nReviews resume on 23 October 2026."
	cubicNoDay := "cubic can't start this review because your workspace has reached its monthly review limit."
	from := func(login, body string, at time.Time) say {
		s := by(login, body)
		s.At = at
		return s
	}
	tests := []struct {
		name, file string
		pr         pr
		want       string
	}{
		{"cubic names its day", "", pr{Comments: []say{from(cubic.login, cubicSays, now)}},
			"cubic\t2026-10-23\tcubic can't start this review because your workspace has reached its monthly review limit.\tlimit\n"},
		{"cubic names none: 7 days from its comment", "", pr{Comments: []say{from(cubic.login, cubicNoDay, now.AddDate(0, 0, -3))}},
			"cubic\t2026-10-17\t" + cubicNoDay + "\tlimit\n"},
		{"copilot's refusal for quota: the 1st of next month", "", pr{Reviews: []say{from(copilot.login, "Copilot was unable to review this pull request because the user has exceeded their premium request quota.", now)}},
			"copilot\t2026-11-01\tCopilot was unable to review this pull request because the user has exceeded their premium request quota.\tlimit\n"},
		{"anyone else quoting it: no one", "", pr{Comments: []say{from("dkoosis", "> "+cubicSays, now), from(copilot.login, "> "+cubicSays, now)}}, ""},
		{"a notice whose day has come: no one", "", pr{Comments: []say{from(cubic.login, cubicNoDay, now.AddDate(0, 0, -8))}}, ""},
		{"a later bench is not shortened", "cubic\t2026-12-01\n", pr{Comments: []say{from(cubic.login, cubicNoDay, now)}}, "cubic\t2026-12-01\n"},
		{"an earlier one is replaced, others kept", "cubic\t2026-10-14\ncopilot\t2026-10-30\n", pr{Comments: []say{from(cubic.login, cubicNoDay, now)}},
			"copilot\t2026-10-30\t\tlimit\ncubic\t2026-10-20\t" + cubicNoDay + "\tlimit\n"},
	}
	for _, tt := range tests {
		dir := t.TempDir()
		t.Setenv("XDG_STATE_HOME", dir)
		if tt.file != "" {
			must(t, os.MkdirAll(filepath.Join(dir, "sdlc"), 0o755))
			must(t, os.WriteFile(benchFile(), []byte(tt.file), 0o644))
		}
		benchNotices(tt.pr, now)
		if got, _ := os.ReadFile(benchFile()); string(got) != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}
