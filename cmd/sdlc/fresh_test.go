package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The model that reviews follows the rating: haiku at low, opus at
// medium and high, and none at none, unless there are clauses to
// judge: then haiku (R26).
func TestReviewModel(t *testing.T) {
	for level, want := range map[string]string{"none": "", "low": "haiku", "medium": "opus", "high": "opus"} {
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

// The simplify read's answer is read for suggestion lines and done; a line
// that holds an object and is not a suggestion makes it unread.
func TestSuggestions(t *testing.T) {
	cut := `{"path":"a.go","line":3,"text":"cut it"}`
	tests := []struct {
		name, answer string
		n            int
		ok           bool
	}{
		{"one", cut + "\ndone", 1, true},
		{"prose around it", "Here:\n```\n" + cut + "\n```\ndone", 1, true},
		{"none", "done", 0, true},
		{"no done", cut, 1, true},
		{"empty", "", 0, false},
		{"prose", "Nothing to cut.", 0, false},
		{"no text", `{"path":"a.go","line":3}` + "\ndone", 0, false},
		{"broken", cut + "\n" + `{"path":"a.go",` + "\ndone", 0, false},
	}
	for _, tt := range tests {
		if ss, ok := suggestions(tt.answer); len(ss) != tt.n || ok != tt.ok {
			t.Errorf("%s: got %d suggestions, %v; want %d, %v", tt.name, len(ss), ok, tt.n, tt.ok)
		}
	}
}

// The Simplify section is, for each model's read, a line for each
// suggestion, prefixed by the model, then the line --outcomes reads back
// (simplifyLine).
func TestSimplifySection(t *testing.T) {
	tests := []struct {
		name string
		rs   []cuts
		want string
	}{
		{"none", []cuts{{"haiku", nil, 0.0312}}, "\n## Simplify\n\nsimplify haiku, $0.031: 0 suggestions\n"},
		{"two models", []cuts{{"haiku", nil, 0.004}, {"opus", []suggestion{{"a.go", 3, "cut it"}, {"b.go", 9, "merge f\ninto g"}}, 1.2}},
			"\n## Simplify\n\nsimplify haiku, $0.004: 0 suggestions\n- opus a.go:3 cut it\n- opus b.go:9 merge f into g\nsimplify opus, $1.200: 2 suggestions\n"},
	}
	for _, tt := range tests {
		got := simplifySection(tt.rs)
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
		if ms := simplifyLine.FindAllStringSubmatch(got, -1); len(ms) != len(tt.rs) || ms[0][1] != tt.rs[0].model {
			t.Errorf("%s: --outcomes cannot read %q", tt.name, got)
		}
	}
}

// The simplify read runs on a diff of 25 code lines or more, and on none
// smaller: under 25, claude is not run and there is no section. From 25,
// it runs on each of simplifyModels.
func TestSimplifyRunsFrom25Lines(t *testing.T) {
	ctx := t.Context()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	git := func(args ...string) {
		t.Helper()
		if _, err := command(ctx, "git", append([]string{"-C", root, "-c", "user.email=a@b", "-c", "user.name=a", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)...); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "base")
	git("branch", "base")
	bin := t.TempDir()
	ran := filepath.Join(bin, "ran")
	fakeBins(t, bin, map[string]string{"claude": `if [ "$1" = plugin ]; then echo '[]'; exit 0; fi
touch ` + ran + `
cat >/dev/null
echo '{"type":"result","result":"{\\"path\\":\\"a.go\\",\\"line\\":1,\\"text\\":\\"cut it\\"}\\ndone","total_cost_usd":0.02}'`})
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Chdir(root)
	tests := []struct {
		name  string
		lines int // code lines the diff adds, with 30 doc lines beside them
		want  string
	}{
		{"24 lines", 24, ""},
		{"25 lines", 25, "\n## Simplify\n\n- haiku a.go:1 cut it\nsimplify haiku, $0.020: 1 suggestions\n- opus a.go:1 cut it\nsimplify opus, $0.020: 1 suggestions\n"},
	}
	for _, tt := range tests {
		git("reset", "-q", "--hard", "base")
		_ = os.Remove(ran)
		must(t, os.WriteFile(filepath.Join(root, "a.go"), []byte(strings.Repeat("x\n", tt.lines)), 0o644))
		must(t, os.WriteFile(filepath.Join(root, "a.md"), []byte(strings.Repeat("x\n", 30)), 0o644))
		git("add", ".")
		git("commit", "-q", "-m", tt.name)
		got, err := simplify(ctx, "base", "t")
		_, stat := os.Stat(ran)
		if got != tt.want || err != nil || (stat == nil) != (tt.want != "") {
			t.Errorf("%s: got %q, %v, claude ran: %v; want %q", tt.name, got, err, stat == nil, tt.want)
		}
	}
}
