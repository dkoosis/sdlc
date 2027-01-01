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
		unread       int // verdict lines it could not read, which the clause's not-judged reason counts
	}{
		{"one", p1, 1, true, 0},
		{"prose around it", "Here is what I found:\n```\n" + p1 + "\n```", 1, true, 0},
		{"two on one line", p1 + "," + p1, 2, true, 0},
		{"none beside a value that is no object", `{"findings":0},null`, 0, false, 0},
		{"two on one line, one broken", p1 + `,{"path":"a.go",`, 0, false, 0},
		{"none", `{"findings":0}`, 0, true, 0},
		{"count after the findings", p1 + "\n" + p1 + "\n" + `{"findings":2}`, 2, true, 0},
		{"count that does not match", p1 + "\n" + `{"findings":3}`, 1, true, 0},
		{"count alone", `{"findings":2}`, 0, false, 0},
		{"verdicts alone", `{"clause":"a.","met":false,"proof":"p","tests":"fit"}`, 0, true, 0},
		{"verdict with a test below the boundary", `{"clause":"a.","met":true,"proof":"p","tests":"low: add a row to TestRun"}`, 0, true, 0},
		{"verdict without proof", `{"clause":"a.","met":true,"tests":"fit"}`, 0, false, 1},
		{"verdict without tests", `{"clause":"a.","met":true,"proof":"p"}`, 0, false, 1},
		{"bad verdict beside a finding", p1 + "\n" + `{"clause":"a.","met":true,"proof":"p","tests":"Fit."}`, 1, true, 1},
		{"verdict met not a bool beside a finding", p1 + "\n" + `{"clause":"a.","met":"partly","proof":"p","tests":"fit"}`, 1, true, 1},
		{"verdict without met beside a finding", p1 + "\n" + `{"clause":"a.","proof":"p","tests":"fit"}`, 1, true, 1},
		{"verdict with a path beside a finding", p1 + "\n" + `{"clause":"a.","met":true,"proof":"p","tests":"fit","path":"a.go","line":3}`, 1, true, 0},
		{"unparseable verdict beside a finding", p1 + "\n" + `{"clause":"a.","met":tru}`, 1, true, 1},
		{"empty", "", 0, false, 0},
		{"prose", "Looks good.", 0, false, 0},
		{"bad severity", `{"path":"a.go","line":3,"severity":"high","title":"t"}`, 0, false, 0},
		{"note after a finding", p1 + "\n" + `{"unchecked":"bd show was blocked"}`, 1, true, 0},
		{"notes joined after a finding", p1 + "\n" + `{"unchecked":"a"},{"checks":["b"],"line":"c"}`, 1, true, 0},
		{"note alone", `{"unchecked":"bd show was blocked"}`, 0, false, 0},
		{"bad severity after a finding", p1 + "\n" + `{"path":"a.go","severity":"high","title":"t"}`, 0, false, 0},
		{"list of findings after a finding", p1 + "\n" + `{"findings":[` + p1 + `]}`, 0, false, 0},
		{"broken", p1 + "\n" + `{"path":"a.go",`, 0, false, 0},
	}
	for _, tt := range tests {
		if fs, _, unread, ok := findings(tt.answer); len(fs) != tt.n || ok != tt.ok || unread != tt.unread {
			t.Errorf("%s: got %d findings, %v, %d unread; want %d, %v, %d", tt.name, len(fs), ok, unread, tt.n, tt.ok, tt.unread)
		}
	}
}

// A claude past its limit is stopped, and says so; review then exits 2
// with that reason (reviewWait is 10 minutes; the limit here is short). One
// that ignores SIGTERM is stopped WaitDelay later, and so is one whose limit
// passed on the wall clock while the Mac slept, which Go's timers there do not
// count (sdlc-7b1c).
func TestHeadlessStopsAtLimit(t *testing.T) {
	shorten(t, &builderWaitDelay, 200*time.Millisecond)
	for _, tt := range []struct {
		name, claude string
		limit, slept time.Duration
	}{
		{"past its limit", "sleep 300", 200 * time.Millisecond, 0},
		{"ignoring SIGTERM", "trap '' TERM; sleep 300", 200 * time.Millisecond, 0},
		{"slept past its limit", "trap '' TERM; sleep 300", time.Hour, 2 * time.Hour},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			fakeBins(t, dir, map[string]string{"claude": tt.claude})
			start := time.Now()
			ctx, cancel := context.WithTimeout(t.Context(), tt.limit)
			defer cancel()
			if tt.slept > 0 {
				wallNow = func() time.Time { return time.Now().Add(tt.slept) }
				defer func() { wallNow = time.Now }()
			}
			_, _, err := headless(ctx, "", []string{"claude", "-p"}, "", io.Discard, io.Discard)
			if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 8*time.Second {
				t.Errorf("got %v after %s", err, time.Since(start))
			}
		})
	}
}

// The scenario tests fake dispatch's consult; this holds the fake to the real
// one: it takes ship's argv for Gemini and Claude, keeps Claude's whole prompt, and asks for sdlc's finding lines, as TestFindings
// reads them (sdlc-hfol). No test reaches this machine's HOME (TestMain), so it
// runs only when SDLC_CONSULT names the real consult.sh, as in
// SDLC_CONSULT=~/.claude/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh;
// make sets it wherever dispatch is installed; CI has no dispatch plugin. A dry run sends nothing, so it needs no key, and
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
	marked := readDiff{span: "origin/main...HEAD", leftOut: []string{"gen.go"}}
	prompt, err := r.prompt(t.Context(), marked)
	must(t, err)
	for _, tt := range []struct {
		argv  []string
		wants []string
	}{
		{[]string{"--job", "pre-push", "--base", "origin/main"}, nil},
		{append(append([]string{"--job", "pre-push", "--base", "origin/main"}, marked.pointers("origin/main")...), marked.said()), []string{marked.said(), "Start from the change:\n  " + marked.command() + "\n"}},
		{r.consultArgv("haiku", prompt, marked)[1:], []string{"Start from the change:\n  " + marked.command() + "\n", "## The output", "This skill's references/findings.md:", "The base is origin/main. The branch is x.", "- " + last, "Take every step before you answer"}},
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

// A second Claude account without dispatch still gets its branches reviewed.
func TestConsultScriptFallsBackToTheMainAccount(t *testing.T) {
	const script = "/plugins/marketplaces/cc-plugins/plugins/dispatch/scripts/consult.sh"
	home, account := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", account)
	if got, want := consultScript(), home+"/.claude"+script; got != want {
		t.Errorf("account without dispatch: got %s, want %s", got, want)
	}
	must(t, os.MkdirAll(filepath.Dir(account+script), 0o755))
	must(t, os.WriteFile(account+script, nil, 0o755))
	if got, want := consultScript(), account+script; got != want {
		t.Errorf("account with dispatch: got %s, want %s", got, want)
	}
}
