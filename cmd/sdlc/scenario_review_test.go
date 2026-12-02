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
// lines, so the skill and the parser cannot drift apart.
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
	tests := []struct {
		name, file, answer, want string // claude fails when answer is ""
		code                     int
	}{
		{"findings", "cmd/x.go", answer(examples), "P1 cmd/sdlc/sweep.go:408 a refused switch wipes a builder's edits\n" +
			"P3 cmd/sdlc/pr.go:197 the hung check's error drops gh's output\nreview: $0.03 Ns, opus: 2 findings", 1},
		{"none found", "cmd/x.go", answer(none), "review: $0.03 Ns, opus: 0 findings", 0},
		{"prose", "cmd/x.go", answer([]string{"Looks good to me."}), "not reviewed: claude printed no findings to read, see ", 2},
		{"claude fails", "cmd/x.go", "", "not reviewed: claude failed (exit status 1), see ", 2},
		{"rated none", "notes.md", "", "rated none: no review", 0},
	}
	// one world: each row reads the branch its file is on
	w := newWorld(t)
	w.script("claude", noPlugins+`cat > "$WORLD/prompt"
cat "$WORLD/answer"`)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_ = os.Remove(w.dir + "/answer")
			_ = os.Remove(w.dir + "/consulted-claude")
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
			if tt.name == "rated none" {
				if len(argv) > 0 {
					t.Errorf("claude ran on a diff rated none: %s", argv)
				}
				return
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
	if got, err := w.sdlc("", "review", "--base", "HEAD~1"); err != nil {
		t.Errorf("--base: got %v\n%s", err, got)
	}
	if prompt, _ := os.ReadFile(w.dir + "/prompt"); !strings.Contains(string(prompt), "The base is HEAD~1.") {
		t.Errorf("--base did not reach the prompt:\n%s", prompt)
	}
	// on a Go module, the bare command reads in a scratch copy, with go
	// test, at every rating, as ship does: the rework bench replays this
	// command, so it scores the setup that ships (sdlc-5kht.5)
	w.git("switch", "-q", "-c", "feat-module", "main")
	w.write("work/go.mod", "module w\n\ngo 1.21\n")
	w.write("work/cmd/y.go", "package main\n"+strings.Repeat("//\n", small)) // low
	w.git("add", "-A")
	w.git("commit", "-q", "-m", "feat")
	w.script("claude", noPlugins+`printf '%s\n' "$*" > "$WORLD/argv"
pwd -P > "$WORLD/cwd"
cat > "$WORLD/prompt"
cat "$WORLD/answer"`)
	if got, err := w.sdlc("", "review"); err != nil || !strings.Contains(got, "haiku: 0 findings") {
		t.Fatalf("a low diff on a module: %v\n%s", err, got)
	}
	cwd, _ := os.ReadFile(w.dir + "/cwd")
	argv, _ := os.ReadFile(w.dir + "/argv")
	if !strings.Contains(string(cwd), "sdlc-proof-") || !strings.Contains(string(argv), "Bash(go test *)") {
		t.Errorf("sdlc review read a low diff in %s, not a scratch copy with go test:\n%s", cwd, argv)
	}
}
