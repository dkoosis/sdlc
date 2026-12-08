package main

import (
	"testing"
	"time"
)

// staleAttempt waits only on the rerun's old attempt: not on a new attempt
// dated a little before the rerun by a skewed clock, nor while another
// check fails (sdlc-53y1).
func TestStaleAttempt(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	if err := writeReruns(nil, "55", false); err != nil {
		t.Fatal(err)
	}
	at := func(d time.Duration) string { return time.Now().Add(d).UTC().Format(time.RFC3339) }
	run55 := func(conclusion, started string) check {
		return check{Name: "skill-tiers", Status: "COMPLETED", Conclusion: conclusion, StartedAt: started, DetailsURL: "https://github.com/o/r/actions/runs/55/job/9"}
	}
	lint := check{Name: "lint", Status: "COMPLETED", Conclusion: "FAILURE", StartedAt: at(-time.Minute), DetailsURL: "https://github.com/o/r/actions/runs/60/job/1"}
	for _, c := range []struct {
		name   string
		checks []check
		want   bool
	}{
		{"the old attempt", []check{run55("CANCELLED", at(-6*time.Hour))}, true},
		{"the old attempt beside a failing check", []check{run55("CANCELLED", at(-6*time.Hour)), lint}, false},
		{"a new attempt dated 10s early, cancelled", []check{run55("CANCELLED", at(-10*time.Second))}, false},
		{"a new attempt dated 10s early, failed", []check{run55("FAILURE", at(-10*time.Second))}, false},
	} {
		if got := staleAttempt(pr{Checks: c.checks}, nil); got != c.want {
			t.Errorf("%s: staleAttempt = %v, want %v", c.name, got, c.want)
		}
	}
}
