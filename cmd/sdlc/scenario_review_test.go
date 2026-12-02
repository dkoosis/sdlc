package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
)

// sdlc review runs a fresh claude on the branch, on the model its rating
// names, with the review skill as its prompt, and prints the findings it
// answers with and the review's time and cost; its exit status says
// whether one blocks a push. The stub answers with the skill's own example
// lines, so the skill and the parser cannot drift apart. Beside it codex's
// GPT reads the same prompt, and its findings join Claude's, a path and line
// once (sdlc-5kht.3); a GPT read that fails leaves Claude's to stand.
func TestScenarioReview(t *testing.T) {
	skill, err := os.ReadFile("../../skills/review/SKILL.md")
	must(t, err)
	var examples, none []string
	for line := range strings.Lines(string(skill)) {
		switch {
		case strings.HasPrefix(line, `{"path"`):
			examples = append(examples, line)
		case strings.HasPrefix(line, `{"findings":0}`):
			none = append(none, line)
		}
	}
	if len(examples) != 2 || len(none) != 1 {
		t.Fatalf("the skill gives %d example findings and %d none lines, want 2 and 1", len(examples), len(none))
	}
	answer := func(lines []string) string {
		e := marshalOrPanic(map[string]any{"type": "result", "duration_ms": 12000, "total_cost_usd": 0.03, "result": strings.Join(lines, "")})
		return string(e)
	}
	gptFound := `{"path":"cmd/sdlc/sweep.go","line":408,"severity":"P2","title":"the same line, in other words","body":"b"}` + "\n" +
		`{"path":"cmd/x.go","line":2,"severity":"P2","title":"a defect claude missed","body":"b"}`
	tests := []struct {
		name, file, answer, want string // claude fails when answer is ""
		code                     int
		gpt                      string // the GPT read's answer; "" fails it
	}{
		{"gpt joins", "cmd/x.go", answer(none), "P2 cmd/x.go:2 a defect claude missed\nreview: $0.03 Ns, opus: 0 findings\nreview: $0.40 Ns, gpt-6.2-sol: 1 findings", 1,
			`{"path":"cmd/x.go","line":2,"severity":"P2","title":"a defect claude missed","body":"b"}`},
		{"a line once", "cmd/x.go", answer(examples), "P1 cmd/sdlc/sweep.go:408 a refused switch wipes a builder's edits\n" +
			"P3 cmd/sdlc/pr.go:197 the hung check's error drops gh's output\nP2 cmd/x.go:2 a defect claude missed\nreview: $0.03 Ns, opus: 2 findings\nreview: $0.40 Ns, gpt-6.2-sol: 2 findings", 1, gptFound},
		{"gpt fails", "cmd/x.go", answer(none), "review: $0.03 Ns, opus: 0 findings\ncodex did not read: codex failed (exit status 1), see ", 0, ""},
		{"findings", "cmd/x.go", answer(examples), "P1 cmd/sdlc/sweep.go:408 a refused switch wipes a builder's edits\n" +
			"P3 cmd/sdlc/pr.go:197 the hung check's error drops gh's output\nreview: $0.03 Ns, opus: 2 findings", 1, ""},
		{"none found", "cmd/x.go", answer(none), "review: $0.03 Ns, opus: 0 findings", 0, ""},
		{"prose", "cmd/x.go", answer([]string{"Looks good to me."}), "not reviewed: claude printed no findings to read, see ", 2, ""},
		{"claude fails", "cmd/x.go", "", "not reviewed: claude failed (exit status 1), see ", 2, ""},
		{"rated none", "notes.md", "", "rated none: no review", 0, ""},
	}
	// one world: each row reads the branch its file is on
	w := newWorld(t)
	w.script("claude", noPlugins+`cat > "$WORLD/prompt"
cat "$WORLD/answer"`)
	// codex through dispatch: its argv kept, its answer printed, and a run directory naming its model and cost
	w.write(fakeConsult+".gemini", `#!/bin/sh
echo "$*" > "$WORLD/consulted-gpt"
[ -f "$WORLD/gpt-answer" ] || exit 1
cat "$WORLD/gpt-answer"
run=$(mktemp -d "$WORLD/run.XXXXXX")
echo '{"cost_usd":0.40,"model":"gpt-6.2-sol"}' > "$run/meta.json"
echo "  → $run"
`)
	must(t, os.Chmod(w.dir+"/"+fakeConsult+".gemini", 0o755))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_ = os.Remove(w.dir + "/answer")
			_ = os.Remove(w.dir + "/consulted-claude")
			_ = os.Remove(w.dir + "/consulted-gpt")
			_ = os.Remove(w.dir + "/gpt-answer")
			if tt.gpt != "" {
				w.write("gpt-answer", tt.gpt+"\n")
			}
			if tt.answer != "" {
				w.write("answer", tt.answer+"\n")
			}
			branch := "feat-" + strings.ReplaceAll(tt.file, "/", "-")
			if _, err := w.run(w.work, "", "git", "switch", "-q", branch); err != nil {
				w.git("switch", "-q", "-c", branch, "main")
				w.write("work/"+tt.file, "package main\n// feat\n"+strings.Repeat("//\n", large)) // medium when it is code
				w.git("add", "-A")
				w.git("commit", "-q", "-m", "feat")
			}
			got, err := w.sdlc("", "review")
			got = regexp.MustCompile(`(review: \S+) \S+,`).ReplaceAllString(got, "$1 Ns,") // its time is the clock's
			code := 0
			e := &exec.ExitError{}
			if errors.As(err, &e) {
				code = e.ExitCode()
			}
			if code != tt.code || !strings.HasPrefix(got, tt.want) {
				t.Errorf("exit %d, want %d; got\n%s\nwant\n%s", code, tt.code, got, tt.want)
			}
			argv, _ := os.ReadFile(w.dir + "/consulted-claude") // through dispatch (consultShim)
			gpt, _ := os.ReadFile(w.dir + "/consulted-gpt")
			if tt.name == "rated none" {
				if len(argv) > 0 || len(gpt) > 0 {
					t.Errorf("a reader ran on a diff rated none: %s%s", argv, gpt)
				}
				return
			}
			if !bytes.HasPrefix(gpt, []byte("--job pre-push --agent codex --base main ")) || !bytes.Contains(gpt, skill[:200]) {
				t.Errorf("codex was not given the pre-push job and the skill: %.300s", gpt)
			}
			for _, want := range []string{"--job pre-push --agent claude --model opus --base main --allowed-tools Read,Grep,Glob,Bash(git diff *)", "Bash(gh pr view *)", "Bash(gh pr list *)", "Bash(mnemd recall *)", "Bash(snipe pkg *)"} {
				if !strings.Contains(string(argv), want) {
					t.Errorf("claude's argv lacks %q: %s", want, argv)
				}
			}
			for _, writes := range []string{"Bash(bd comments", "Bash(bd list", "Bash(gh api", "Bash(git -C", "Bash(gh pr *", "Bash(bd *"} {
				if strings.Contains(string(argv), writes) {
					t.Errorf("claude may run %q, which has a form that writes: %s", writes, argv)
				}
			}
			if prompt, _ := os.ReadFile(w.dir + "/prompt"); !bytes.HasPrefix(prompt, skill) || !strings.Contains(string(prompt), "The base is main.") {
				t.Errorf("the prompt is not the skill and its base:\n%s", prompt)
			}
		})
	}
	w.git("switch", "-q", "feat-cmd-x.go")
	w.write("answer", answer(none)+"\n")
	_ = os.Remove(w.dir + "/gpt-answer")
	if got, err := w.sdlc("", "review", "--base", "HEAD~1"); err != nil {
		t.Errorf("--base: got %v\n%s", err, got)
	}
	if prompt, _ := os.ReadFile(w.dir + "/prompt"); !strings.Contains(string(prompt), "The base is HEAD~1.") {
		t.Errorf("--base did not reach the prompt:\n%s", prompt)
	}
}
