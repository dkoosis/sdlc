package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Size counts, at HEAD and at the last commit on main 30 days old, the
// non-test and test Go lines of code in cmd/sdlc/ (a comment or blank line
// is not counted; a code line with a trailing comment is), the spec's numbered requirements
// and words (SPEC.md and spec/*.md), and the skills, each count beside its old value.
func TestSize(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", gitConfig)
	_, err := command(t.Context(), "git", "init", "-q", "-b", "main")
	must(t, err)
	now := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)
	commitOn(t, now.AddDate(0, 0, -40), map[string]string{
		"SPEC.md":            "# Spec\n\n**R1.** It MUST do a.\n",
		"cmd/sdlc/a.go":      "package a\n\n// A is a.\nfunc A() {}\n",
		"cmd/sdlc/a_test.go": "package a\n",
		"skills/x/SKILL.md":  "# x\n",
	})
	commitOn(t, now.AddDate(0, 0, -2), map[string]string{
		"SPEC.md":            "# Spec\n\n**R1.** It MUST do a.\n\n**R2.** It MUST do b.\n\nNot **R3.** mid-line.\n",
		"cmd/sdlc/b.go":      "package a\n\n\n// B is b.\nfunc B() {\n\t// inside\n\treturn // stays\n}\n",
		"skills/y/SKILL.md":  "# y\n",
		"cmd/sdlc/b_test.go": "package a\n\n// t\n",
		"README.md":          "# a\n",
		"spec/plan.md":       "**R4.** It MUST do d.\n",
	})
	m := withoutReadings(sizeMeasure(t.Context(), now))
	want := measure{
		name: "size",
		now:  "6 lines of Go code (2 30 days ago), 2 lines of test Go code (1 30 days ago), 3 requirements (1 30 days ago), 20 words of SPEC.md (7 30 days ago), 2 skills (1 30 days ago)",
	}
	if m != want {
		t.Errorf("sizeMeasure =\n%+v\nwant\n%+v", m, want)
	}
}

// Beads closed per session hour and per list-price dollar in the last 30
// days; older time, tokens and beads count nowhere. A gap over 30 minutes
// adds no time; a reply written over two lines counts once; a headless
// session's time and tokens count, as
// nothing names its parent; an unreadable transcript is skipped and counted.
// A model with no price leaves out only its own replies and says so; a reply
// with no usage leaves the dollars with no data and says why.
func TestValuePerHour(t *testing.T) {
	now := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)
	folder := t.TempDir()
	at := func(d int, mins int) string {
		return now.AddDate(0, 0, -d).Add(time.Duration(mins) * time.Minute).Format(time.RFC3339)
	}
	line := func(when string) string { return `{"type":"user","timestamp":"` + when + `"}` + "\n" }
	said := func(when, id, model, usage string) string {
		return `{"type":"assistant","timestamp":"` + when + `","message":{"id":"` + id + `","model":"` + model + `"` + usage + `}}` + "\n"
	}
	write := func(name, s string) {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(folder, name)), 0o755))
		must(t, os.WriteFile(filepath.Join(folder, name), []byte(s), 0o644))
	}
	// 20 minutes and $4: the 40-minute gap adds nothing, m1 is one reply.
	opus := `,"usage":{"input_tokens":1000000,"output_tokens":0}`
	write("a.jsonl", line(at(1, 0))+said(at(1, 10), "m1", "claude-opus-5-5", opus)+said(at(1, 10), "m1", "claude-opus-5-5", opus)+line(at(1, 50))+line(at(1, 60)))
	// A headless builder's 20 minutes and $1.
	write("h.jsonl", `{"type":"user","entrypoint":"sdk-cli","timestamp":"`+at(1, 120)+`"}`+"\n"+said(at(1, 140), "m2", "claude-sonnet-5-5", `,"usage":{"output_tokens":100000}`))
	// 30 minutes, a gap of exactly the limit, and $2 of input and cache read, 40 days back: counted nowhere.
	write("b.jsonl", line(at(40, 0))+said(at(40, 30), "m3", "claude-fable-5-1", `,"usage":{"input_tokens":100000,"cache_read_input_tokens":1000000}`))
	// A subagent's cache writes, $0.33 (half cached for an hour), with its session.
	write("a/subagents/s.jsonl", said(at(1, 0), "m4", "claude-haiku-5-5", `,"usage":{"cache_creation_input_tokens":2000000,"cache_creation":{"ephemeral_1h_input_tokens":1000000}}`)+line(at(1, 0)))
	must(t, os.Mkdir(filepath.Join(folder, "unreadable.jsonl"), 0o755))
	closed := []bead{{ClosedAt: at(2, 0)}, {ClosedAt: at(3, 0)}, {ClosedAt: at(35, 0)}, {ClosedAt: at(70, 0)}, {}}
	want := measure{
		name:   "dk's attention and cost",
		now:    "2 beads closed in 0.7 session hours, 3.00 an hour, 0.0 of dk's minutes a closed bead (p90 0.0), and 0.376 a list-price dollar ($5.33 at API list price, not dk's bill, $2.66 a closed bead) in the last 30 days",
		before: "no earlier reading",
		note:   "1 unreadable transcripts skipped; 1 headless sessions counted, as no transcript names the session that started one",
	}
	if got := valueMeasure(readSessions(now, folder), closed, nil, now); withoutReadings(got) != want {
		t.Errorf("valueMeasure =\n%+v\nwant\n%+v", got, want)
	}
	write("c.jsonl", line(at(3, 0))+said(at(3, 12), "n2", "claude-x-9", opus))
	got := valueMeasure(readSessions(now, folder), closed, nil, now)
	if got.now != "2 beads closed in 0.9 session hours, 2.31 an hour, 0.0 of dk's minutes a closed bead (p90 0.0), and 0.376 a list-price dollar ($5.33 at API list price, not dk's bill, $2.66 a closed bead) in the last 30 days" {
		t.Errorf("with no price, now = %q", got.now)
	}
	if !strings.HasPrefix(got.note, "dollars leave out the replies of claude-x-9, not in the price table; ") {
		t.Errorf("with no price, note = %q", got.note)
	}
	write("d.jsonl", said(at(3, 6), "n1", "claude-opus-5-5", ""))
	got = valueMeasure(readSessions(now, folder), closed, nil, now)
	if got.now != "2 beads closed in 0.9 session hours, 2.31 an hour, 0.0 of dk's minutes a closed bead (p90 0.0) in the last 30 days" {
		t.Errorf("with no usage, now = %q", got.now)
	}
	if !strings.HasPrefix(got.note, "no data for dollars: a reply in d.jsonl has no usage; dollars leave out the replies of claude-x-9") {
		t.Errorf("with no usage, note = %q", got.note)
	}
}

// dk's replies in the last 30 days, and the share that only confirmed a
// recommendation: a turn he typed and an AskUserQuestion answer are
// replies; "yes" after text ending in ? or saying it recommends, or the
// (Recommended) option, only confirms; a longer reply, another option, or a
// "yes" after a statement does not; in a session where sdlc:charter or
// sdlc:triage ran, none does; a headless session and a subagent's have no
// dk; a transcript it cannot read is skipped and counted. No text is in the
// line.
func TestUnneededAsks(t *testing.T) {
	now := time.Date(2026, 10, 24, 0, 0, 0, 0, time.UTC)
	folder := t.TempDir()
	at := func(d int) string { return now.AddDate(0, 0, -d).Format(time.RFC3339) }
	said := func(d int, text string) string {
		return `{"type":"assistant","timestamp":"` + at(d) + `","message":{"id":"m","model":"claude-opus-5-5","content":[{"type":"text","text":"` + text + `"}]}}` + "\n"
	}
	dk := func(d int, text string) string {
		return `{"type":"user","timestamp":"` + at(d) + `","message":{"role":"user","content":"` + text + `"}}` + "\n"
	}
	askQ := func(d int, id string) string {
		return `{"type":"assistant","timestamp":"` + at(d) + `","message":{"id":"` + id + `","model":"claude-opus-5-5","content":[{"type":"tool_use","id":"` + id + `","name":"AskUserQuestion","input":{"questions":[{"question":"Which?","options":[{"label":"A (Recommended)"},{"label":"B"}]}]}}]}}` + "\n"
	}
	answer := func(d int, id, pick string) string {
		return `{"type":"user","timestamp":"` + at(d) + `","message":{"role":"user","content":[{"tool_use_id":"` + id + `","type":"tool_result","content":"User has answered your questions: \"Which?\"=\"` + pick + `\". You can now continue."}]},"toolUseResult":{"questions":[{"options":[{"label":"A (Recommended)"}]}]}}` + "\n"
	}
	write := func(name, s string) {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(folder, name)), 0o755))
		must(t, os.WriteFile(filepath.Join(folder, name), []byte(s), 0o644))
	}
	// Last 30 days: 13 replies, 6 only confirming ("Yes.", "go", the Recommended
	// option and five "yes" to a recommendation, one said before later text
	// and one sent with an image; Claude Code's own block, a compaction summary
	// and a task notification are no reply; a turn dk queued while Claude
	// worked is, with an image or not, and a "yes" after it answers nothing);
	// "ok" after a statement is a reply that confirms nothing, a command is no
	// reply, and an interrupted AskUserQuestion call is none, the turn after it
	// is; text ending in ? before an AskUserQuestion call is one recommendation
	// with it.
	write("a.jsonl", said(1, "Ship it?")+dk(1, "Yes.")+
		said(1, "Rename it?")+dk(1, "yes, and also rename the test")+
		said(2, "Done.")+dk(2, "ok")+
		said(2, "Next?")+dk(2, "<command-name>/clear</command-name>")+dk(2, "go")+
		askQ(3, "t1")+answer(3, "t1", "A (Recommended)")+
		askQ(3, "t2")+answer(3, "t2", "B")+
		said(3, "Which one?")+askQ(3, "t4")+answer(3, "t4", "B")+dk(3, "ok")+
		said(4, "I recommend the first. It is smaller.")+dk(4, "yes")+
		said(4, "I recommend the second.")+dk(4, "yes, and rename the test")+
		said(5, "I recommend merging #12.")+said(5, "Waiting on CI.")+dk(5, "yes")+
		said(6, "I recommend the smaller one.")+`{"type":"user","timestamp":"`+at(6)+`","message":{"role":"user","content":[{"type":"text","text":"yes"},{"type":"image","source":{}}]}}`+"\n"+
		`{"type":"user","isMeta":true,"timestamp":"`+at(6)+`","message":{"role":"user","content":[{"type":"text","text":"Base directory for this skill"}]}}`+"\n"+
		said(7, "I recommend the first.")+dk(7, "yes")+
		`{"type":"user","isCompactSummary":true,"timestamp":"`+at(7)+`","message":{"role":"user","content":"This session is being continued"}}`+"\n"+
		said(7, "I recommend the second.")+`{"type":"attachment","timestamp":"`+at(7)+`","attachment":{"type":"queued_command","prompt":"use the third instead","origin":{"kind":"human"}}}`+"\n"+dk(7, "yes")+
		said(8, "I recommend the first.")+`{"type":"attachment","timestamp":"`+at(8)+`","attachment":{"type":"queued_command","prompt":[{"type":"text","text":"yes"},{"type":"image","source":{}}],"origin":{"kind":"human"}}}`+"\n"+
		`{"type":"attachment","timestamp":"`+at(7)+`","attachment":{"type":"queued_command","prompt":"<task-notification>done</task-notification>","origin":{"kind":"task-notification"}}}`+"\n"+
		askQ(5, "t5")+`{"type":"user","timestamp":"`+at(5)+`","message":{"role":"user","content":[{"tool_use_id":"t5","type":"tool_result","content":"[Request interrupted by user for tool use]"}]}}`+"\n"+dk(5, "use B instead, and rename it"))
	must(t, os.Mkdir(filepath.Join(folder, "z.jsonl"), 0o755))
	// 10 days back, a charter: 2 replies, none counted.
	write("b.jsonl", `{"type":"assistant","timestamp":"`+at(10)+`","message":{"id":"s","model":"claude-opus-5-5","content":[{"type":"tool_use","id":"s","name":"Skill","input":{"skill":"sdlc:charter"}}]}}`+"\n"+
		said(10, "Is that the goal?")+dk(10, "yes")+askQ(11, "t3")+answer(11, "t3", "A (Recommended)"))
	// A triage typed as a command, 15 days back: 1 reply, not counted.
	write("c.jsonl", dk(15, "<command-name>/sdlc:triage</command-name>")+said(15, "Merge it?")+dk(15, "approve"))
	// The retired name, typed as a command in an old session, 16 days back: 1 reply, not counted.
	write("d.jsonl", dk(16, "<command-name>/sdlc:brief</command-name>")+said(16, "Is that the goal?")+dk(16, "yes"))
	// A charter run through help, which reads its SKILL.md, 17 days back: 1 reply, not counted.
	write("e.jsonl", `{"type":"assistant","timestamp":"`+at(17)+`","message":{"id":"h","model":"claude-opus-5-5","content":[{"type":"tool_use","id":"h","name":"Skill","input":{"skill":"sdlc:help"}},{"type":"tool_use","id":"r","name":"Read","input":{"file_path":"/p/sdlc/skills/charter/SKILL.md"}}]}}`+"\n"+
		said(17, "Is that the goal?")+dk(17, "yes"))
	// The same with help typed as a command, 18 days back: 1 reply, not counted.
	write("f.jsonl", dk(18, "<command-name>/sdlc:help</command-name>")+
		`{"type":"assistant","timestamp":"`+at(18)+`","message":{"id":"r","model":"claude-opus-5-5","content":[{"type":"tool_use","id":"r","name":"Read","input":{"file_path":"/p/sdlc/skills/triage/SKILL.md"}}]}}`+"\n"+
		said(18, "Is that the goal?")+dk(18, "yes"))
	// A tool result that quotes the help command is not help, 19 days back: 1 reply, counted.
	write("g.jsonl", `{"type":"user","timestamp":"`+at(19)+`","message":{"role":"user","content":[{"tool_use_id":"q","type":"tool_result","content":"<command-name>/sdlc:help</command-name>"}]}}`+"\n"+
		`{"type":"assistant","timestamp":"`+at(19)+`","message":{"id":"r","model":"claude-opus-5-5","content":[{"type":"tool_use","id":"r","name":"Read","input":{"file_path":"/p/sdlc/skills/charter/SKILL.md"}}]}}`+"\n"+
		said(19, "Is that the goal?")+dk(19, "yes"))
	// No dk: a headless session and a subagent's.
	write("h.jsonl", `{"type":"user","entrypoint":"sdk-cli","timestamp":"`+at(1)+`"}`+"\n"+said(1, "Ok?")+dk(1, "yes"))
	write("a/subagents/s.jsonl", said(1, "Ok?")+dk(1, "yes"))
	want := measure{
		name:   "dk's attention: replies that only confirmed",
		now:    "9 of 24 replies only confirmed a recommendation (37%) in the last 30 days",
		before: "no earlier reading",
		note:   "1 unreadable transcripts skipped",
	}
	if got := asksMeasure(readSessions(now, folder), nil, now); withoutReadings(got) != want {
		t.Errorf("asksMeasure =\n%+v\nwant\n%+v", got, want)
	}
	empty := t.TempDir()
	must(t, os.Mkdir(filepath.Join(empty, "z.jsonl"), 0o755))
	if got := asksMeasure(readSessions(now, empty), nil, now).none; got != "no reply of dk's in the last 30 days; 1 unreadable transcripts skipped" {
		t.Errorf("with only an unreadable transcript, none = %q", got)
	}
	line := starLines(asksMeasure(readSessions(now, folder), nil, now))
	if !strings.Contains(line, "North Star, dk's attention: replies that only confirmed: 9 of 24 replies only confirmed a recommendation (37%) in the last 30 days; 1 unreadable transcripts skipped; no earlier reading\n") || strings.Contains(line, "Ship it") || strings.Contains(line, "Which") || strings.Contains(line, "recommend the") {
		t.Errorf("starLines asks line:\n%s", line)
	}
}

// withoutReadings is m with its readings cleared: TestNorthstarReadings reads
// them, through run().
func withoutReadings(m measure) measure {
	m.readings = [3]starReading{}
	return m
}
