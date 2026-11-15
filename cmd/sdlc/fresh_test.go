package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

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
		{"count after the findings", p1 + "\n" + p1 + "\n" + `{"findings":2}`, 2, true},
		{"count that does not match", p1 + "\n" + `{"findings":3}`, 1, true},
		{"count alone", `{"findings":2}`, 0, false},
		{"verdicts alone", `{"clause":"a.","met":false,"proof":"p","tests":"fit"}`, 0, true},
		{"verdict with a test below the boundary", `{"clause":"a.","met":true,"proof":"p","tests":"low: add a row to TestRun"}`, 0, true},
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

// Any answer the model gives reads without a panic, and what it reads holds:
// an unread answer gives no suggestions, and each suggestion has a path and
// text.
func FuzzSuggestions(f *testing.F) {
	cut := `{"path":"a.go","line":3,"text":"cut it"}`
	for _, s := range []string{cut + "\ndone", "Here:\n```\n" + cut + "\n```\ndone", "done", "", "Nothing to cut.", cut + "\n" + `{"path":"a.go",` + "\ndone"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, answer string) {
		ss, ok := suggestions(answer)
		if !ok && len(ss) > 0 {
			t.Fatalf("unread answer gave %d suggestions", len(ss))
		}
		for _, s := range ss {
			if s.Path == "" || s.Text == "" {
				t.Fatalf("suggestion %+v lacks a path or text", s)
			}
		}
	})
}

// The Simplify section is a line for each of haiku's suggestions,
// prefixed by haiku, then the line --outcomes reads back (simplifyLine).
func TestSimplifySection(t *testing.T) {
	tests := []struct {
		name string
		ss   []suggestion
		cost float64
		want string
	}{
		{"none", nil, 0.0312, "\n## Simplify\n\nsimplify haiku, $0.031: 0 suggestions\n"},
		{"suggestions", []suggestion{{"a.go", 3, "cut it"}, {"b.go", 9, "merge f\ninto g"}}, 0.004,
			"\n## Simplify\n\n- haiku a.go:3 cut it\n- haiku b.go:9 merge f into g\nsimplify haiku, $0.004: 2 suggestions\n"},
	}
	for _, tt := range tests {
		got := simplifySection(tt.ss, tt.cost)
		if got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
		if ms := simplifyLine.FindAllStringSubmatch(got, -1); len(ms) != 1 || ms[0][1] != "haiku" {
			t.Errorf("%s: --outcomes cannot read %q", tt.name, got)
		}
	}
}

// The simplify read runs on a diff of 25 code lines or more, and on none
// smaller: under 25, claude is not run and there is no section. From 25,
// it runs on haiku.
func TestSimplifyRunsFrom25Lines(t *testing.T) {
	ctx := t.Context()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	git := func(args ...string) { gitIn(t, root, args...) }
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
	must(t, os.MkdirAll(stateDir(), 0o755))
	t.Chdir(root)
	const haiku = "- haiku a.go:1 cut it\nsimplify haiku, $0.020: 1 suggestions\n"
	tests := []struct {
		name  string
		lines int // code lines the diff adds, with 30 doc lines beside them
		want  string
	}{
		{name: "24 lines", lines: 24},
		{name: "25 lines", lines: 25, want: "\n## Simplify\n\n" + haiku},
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
		if got != tt.want || (stat == nil) != (tt.want != "") || err != nil {
			t.Errorf("%s: got %q, %v, claude ran: %v; want %q", tt.name, got, err, stat == nil, tt.want)
		}
	}
}

// The scenario tests fake dispatch's consult; this holds the fake to the real
// one: it takes ship's argv for Gemini and Claude, keeps Claude's whole prompt, and asks for sdlc's finding lines, as TestFindings
// reads them (sdlc-hfol). No test reaches this machine's HOME (TestMain), so it
// runs only when SDLC_CONSULT names the real consult.sh, as in
// SDLC_CONSULT=~/.claude/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh;
// CI has no dispatch plugin. A dry run sends nothing, so it needs no key, and
// the gemini profile it resolves need only exist.
func TestConsultContract(t *testing.T) {
	consult := os.Getenv("SDLC_CONSULT")
	if consult == "" {
		t.Skip("SDLC_CONSULT names no consult.sh")
	}
	dir := t.TempDir()
	git := func(args ...string) string { return gitIn(t, dir, args...) }
	git("init", "-q", "-b", "main")
	git("commit", "-q", "--allow-empty", "-m", "base")
	git("update-ref", "refs/remotes/origin/main", git("rev-parse", "HEAD"))
	must(t, os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0o644))
	git("add", "-A")
	git("commit", "-q", "-m", "change")
	codex := t.TempDir()
	must(t, os.WriteFile(filepath.Join(codex, "or-gemini.config.toml"), []byte("model_provider = \"openrouter\"\nmodel = \"google/gemini-2.5-pro\"\n"), 0o644))
	// Claude's task is Review.read's whole prompt: the skill's headings and && must survive the envelope
	const last = "the last clause && its `TestX`."
	r := Review{Base: "origin/main", branch: "x", clauses: []string{"ship reviews first.", last}}
	prompt, err := r.prompt(t.Context())
	must(t, err)
	for _, tt := range []struct {
		argv  []string
		wants []string
	}{
		{[]string{"--job", "pre-push", "--base", "origin/main"}, nil},
		{r.consultArgv("haiku", prompt)[1:], []string{"## The output", "This skill's references/findings.md:", "The base is origin/main. The branch is x.", "- " + last, "Take every step before you answer"}},
	} {
		cmd := exec.Command(consult, append(tt.argv, "--dry-run")...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "CODEX_HOME="+codex, "DISPATCH_RUN_DIR="+filepath.Join(dir, "runs"), "DISPATCH_LEDGER="+filepath.Join(dir, "ledger.jsonl"))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("consult refused ship's argv %v: %v\n%s", tt.argv[:min(6, len(tt.argv))], err, out)
		}
		for _, want := range append(tt.wants, `{"findings":0}`, `"severity":"P1"`) {
			if !strings.Contains(string(out), want) {
				t.Errorf("consult's pre-push envelope for %v lacks %q:\n%s", tt.argv[:min(6, len(tt.argv))], want, out)
			}
		}
	}
}

// consulted takes a read's cost from the meta.json of the run directory
// consult's closing line names, colored or not, and the estimate without one.
func TestConsultedCost(t *testing.T) {
	run := t.TempDir()
	must(t, os.WriteFile(filepath.Join(run, "meta.json"), []byte(`{"cost_usd":0.25,"model":"gpt-6.1"}`), 0o644))
	open := "\x1b[38;5;161m▌\x1b[0m pre-push · agy (gemini) · class=verify · read-only\n"
	for _, tt := range []struct {
		name, out, model string
		want             float64
	}{
		{"plain", "{\"findings\":0}\n  → " + run + "\n", "gpt-6.1", 0.25},
		{"colored", open + "{\"findings\":0}\n  \x1b[2m→ " + run + "\x1b[0m\n", "gpt-6.1", 0.25},
		{"no run", "{\"findings\":0}\n", "", 0.5},
		{"killed before its closing line", open + "{\"severity\":\"P2\"}\n", "gemini", 0.5},
	} {
		if _, cost, model := consulted(0.5)(strings.NewReader(tt.out)); cost != tt.want || model != tt.model {
			t.Errorf("%s: cost %v on %q, want %v on %q", tt.name, cost, model, tt.want, tt.model)
		}
	}
}
