package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A PR shipped from a bead says what built it: each model, the working time
// and the list-price cost, from the lines of the repo's transcripts written
// on its branch. A session that moved into the worktree keeps main's mark;
// a wait for dk, another branch's work and ship's own readers do not count,
// and a subagent's minutes beside its session's count once. With no such
// line it says "not measured"; a model with no price leaves out the cost, and a lone reply the time.
func TestScenarioShipSaysWhatBuiltIt(t *testing.T) {
	w, bead := gateWorld(t, `{"findings":0}`)
	branch := bead + "-gate"
	built := func(want string) {
		t.Helper()
		readAnswers(w, 0.12, `{"findings":0}`)
		if got, err := w.sdlc(shape, "ship", "--closes", bead, "--title", "feat: ship gates the push"); err != nil {
			t.Fatalf("got %v\n%s", err, got)
		}
		calls := w.calls()
		if last := calls[strings.LastIndex(calls, "\n## Pre-push review\n"):]; strings.Count(last, "built by") != 1 || !strings.Contains(last, "\n"+want+"\n") {
			t.Errorf("want one line %q in the section; got\n%s", want, last)
		}
	}
	built("built by: model, time and cost not measured")

	start := time.Now().Add(-5 * time.Hour)
	tree := w.work + "/.claude/worktrees/"
	line := func(minute int, entry, cwd, mark, rest string) string {
		return fmt.Sprintf(`{"timestamp":%q,"entrypoint":%q,"cwd":%q,"gitBranch":%q,%s}`+"\n", start.Add(time.Duration(minute)*time.Minute).UTC().Format(time.RFC3339), entry, cwd, mark, rest)
	}
	said := func(id, model string) string { // a million tokens of input
		return `"type":"assistant","message":{"id":"` + id + `","model":"` + model + `","usage":{"input_tokens":1000000}}`
	}
	typed := func(s string) string { return `"type":"user","message":{"role":"user","content":"` + s + `"}` }
	folder, _ := filepath.Rel(w.dir, transcripts(w.dir, realDir(w.work)))
	w.write(folder+"/a.jsonl", line(11, "cli", tree+branch, "main", said("a1", "claude-opus-5-6")))
	built("built by claude-opus-5-6, time not measured, $4.00 at list price")
	w.write(folder+"/a.jsonl", line(0, "cli", w.work, "main", said("a0", "claude-opus-5-6"))+ // before the work moved to the branch
		line(1, "cli", tree+branch, "main", typed("build it"))+
		line(11, "cli", tree+branch, "main", said("a1", "claude-opus-5-6"))+ // 10 minutes, $4
		line(20, "cli", tree+branch, "main", `"type":"system","subtype":"away_summary","content":"x"`)+ // a recap in dk's 20 minutes
		line(31, "cli", tree+branch, "main", typed("go on"))+
		line(36, "cli", w.work, branch, said("a2", "claude-opus-5-6"))+ // 5 minutes, $4, on the branch in the main checkout
		line(40, "cli", tree+"other", branch, said("a3", "claude-opus-5-6"))) // the mark it left with; the folder is another's
	w.write(folder+"/c.jsonl", line(200, "cli", tree+branch, branch, said("c1", "claude-opus-5-6"))+
		line(220, "cli", tree+branch, branch, typed("<command-message>sdlc:ship</command-message>"))+ // dk's 20 minutes
		line(222, "cli", tree+branch, branch, said("c2", "claude-opus-5-6"))+ // 2 minutes, $8
		line(228, "cli", tree+branch, branch, typed("<task-notification>done</task-notification>"))) // 6 minutes of a background task
	w.write(folder+"/c/subagents/w.jsonl", line(300, "cli", tree+"agent-a1", branch, typed("look"))+line(301, "cli", tree+"agent-a1", branch, said("w1", "claude-opus-5-6"))) // a minute and $4 in a worktree of its own
	w.write(folder+"/d.jsonl", line(400, "cli", tree+"x-old", "x-old", said("d0", "claude-opus-5-6"))+                                                                        // then git switch -c, in the same folder
		line(401, "cli", tree+"x-old", branch, said("d1", "claude-opus-5-6"))+line(406, "cli", tree+"x-old", branch, said("d2", "claude-opus-5-6"))) // 5 minutes, $8
	w.write(folder+"/e.jsonl", line(500, "cli", tree+"x-old", branch, typed("go on"))+ // a new session after the switch
		line(502, "cli", tree+"x-old", branch, said("e1", "claude-opus-5-6"))+ // 2 minutes, $4
		line(503, "cli", w.work, branch, said("e2", "claude-opus-5-6"))+ // a minute, $4
		line(504, "cli", tree+"x-old", branch, said("e3", "claude-opus-5-6"))) // back in the folder: a minute, $4
	w.write(folder+"/a/subagents/s.jsonl", line(5, "cli", tree+branch, "main", typed("look"))+line(9, "cli", tree+branch, "main", said("s1", "claude-sonnet-5-6"))) // $2, inside a's minutes
	w.write(folder+"/r.jsonl", line(50, "sdk-cli", tree+branch, branch, typed("You are sdlc ship's reviewer"))+line(60, "sdk-cli", tree+branch, branch, said("r1", "claude-fable-5-2")))
	built("built by claude-opus-5-6 and claude-sonnet-5-6, 33 min, $42.00 at list price")

	// a sweep's builder, 3 minutes on a model with no price
	w.write(folder+"/b.jsonl", line(100, "sdk-cli", tree+branch, "HEAD", typed("Build bead x (y)"))+line(103, "sdk-cli", tree+branch, branch, said("b1", "claude-x-9")))
	built("built by claude-opus-5-6 and claude-sonnet-5-6 and claude-x-9, 36 min, cost not measured (no price or usage for claude-x-9)")
}

// builtLine knows a sweep's builder by how its prompt opens.
func TestBuilderPrompt(t *testing.T) {
	prompts := append(make([]string, 0, 5), buildPrompt(bead{ID: "b-1"}, "", "", ""), shipPrompt(bead{ID: "b-1"}, ""))
	for _, p := range []pr{{Mergeable: conflicting}, {Checks: []check{{Conclusion: "FAILURE"}}}, {}} {
		_, prompt := fixPrompt(p, "")
		prompts = append(prompts, prompt)
	}
	for _, p := range prompts {
		if !builderPrompt.MatchString(p) {
			t.Errorf("not taken for a builder's prompt: %.60s", p)
		}
	}
}
