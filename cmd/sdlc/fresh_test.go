package main

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"
)

// The model that reviews follows the rating: haiku at low, sonnet at
// medium, opus at high, and none at none, unless there are clauses to
// judge: then haiku (R26).
func TestReviewModel(t *testing.T) {
	for level, want := range map[string]string{"none": "", "low": "haiku", "medium": "sonnet", "high": "opus"} {
		if got := (Review{}).model(level); got != want {
			t.Errorf("%s: got %q, want %q", level, got, want)
		}
	}
	if got := (Review{clauses: []string{"a."}}).model("none"); got != "haiku" {
		t.Errorf("rated none, with a clause to judge: got %q, want haiku", got)
	}
}

// The answer is read for finding lines alone; a line that holds an object
// and is not a finding makes the answer unread, so no P1 is lost to a typo.
func TestFindings(t *testing.T) {
	p1 := `{"path":"a.go","line":3,"severity":"P1","title":"t","body":"b"}`
	tests := []struct {
		name, answer string
		n            int
		ok           bool
	}{
		{"one", p1, 1, true},
		{"prose around it", "Here is what I found:\n```\n" + p1 + "\n```", 1, true},
		{"none", `{"findings":0}`, 0, true},
		{"verdicts alone", `{"clause":"a.","met":false,"proof":"p","tests":"fit"}`, 0, true},
		{"verdict without proof", `{"clause":"a.","met":true,"tests":"fit"}`, 0, false},
		{"verdict without tests", `{"clause":"a.","met":true,"proof":"p"}`, 0, false},
		{"bad verdict beside a finding", p1 + "\n" + `{"clause":"a.","met":true,"proof":"p","tests":"Fit."}`, 1, true},
		{"verdict met not a bool beside a finding", p1 + "\n" + `{"clause":"a.","met":"partly","proof":"p","tests":"fit"}`, 1, true},
		{"verdict without met beside a finding", p1 + "\n" + `{"clause":"a.","proof":"p","tests":"fit"}`, 1, true},
		{"verdict with a path beside a finding", p1 + "\n" + `{"clause":"a.","met":true,"proof":"p","tests":"fit","path":"a.go","line":3}`, 1, true},
		{"empty", "", 0, false},
		{"prose", "Looks good.", 0, false},
		{"bad severity", `{"path":"a.go","line":3,"severity":"high","title":"t"}`, 0, false},
		{"broken", p1 + "\n" + `{"path":"a.go",`, 0, false},
	}
	for _, tt := range tests {
		if fs, _, ok := findings(tt.answer); len(fs) != tt.n || ok != tt.ok {
			t.Errorf("%s: got %d findings, %v; want %d, %v", tt.name, len(fs), ok, tt.n, tt.ok)
		}
	}
}

// A claude past its limit is stopped, and says so; review then exits 2
// with that reason (reviewWait is 10 minutes; the limit here is short).
func TestHeadlessStopsAtLimit(t *testing.T) {
	dir := t.TempDir()
	fakeBins(t, dir, map[string]string{"claude": "sleep 300"})
	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	_, _, _, err := headless(ctx, "", []string{"claude", "-p"}, "", io.Discard, io.Discard)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 15*time.Second {
		t.Errorf("got %v after %s", err, time.Since(start))
	}
}
