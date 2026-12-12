package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Who writes a test and who judges it each get the boundary rule from sdlc,
// since a builder loads no other plugin (SPEC R38, R39, R26).
func TestSkillsCarryTheBoundaryRule(t *testing.T) {
	for path, wants := range map[string][]string{
		"skills/task/SKILL.md": {"highest boundary", "only for a parser, an injected fault or a race", "Add a case to a boundary test before adding a test", "contract test"},
		"skills/review/SKILL.md": {"highest boundary", "only for a parser, an injected fault or a race", "contract test", "`low:`",
			"Write a test for a suspected P1 or P2", "scratch copy of the branch", "A passing test drops the finding", "`failing`"},
	} {
		text := strings.Join(strings.Fields(readRepoFile(t, path)), " ")
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q", path, want)
			}
		}
	}
}

// The task recipe's exemplar is a bead body written for Claude (R23): no
// heading says What, and no paragraph (a run of non-blank lines that is not a heading or a
// list item) in the body before its acceptance criteria runs past two
// sentences. The epic template holds the requirements SPEC.md gains, and
// neither README nor a skill names the old shape's lines. A bead that writes
// a file carries a Fails safe: clause (sdlc-5xm), and the exemplar shows one.
func TestSkillsWriteTerseBeads(t *testing.T) {
	exemplar := readRepoFile(t, "skills/task/references/exemplar.md")
	for _, c := range []struct {
		bead string
		ok   bool
	}{
		{"## Goal\n\nThe run writes the index file.\n\n## Acceptance Criteria\n\nA test shows the index.", false},
		{"## Goal\n\nThe run writes the index file.\n\n## Acceptance Criteria\n\nFails safe: a failed run leaves the last index.", true},
		{"## Goal\n\nThe run writes `index.md`.\n\n## Acceptance Criteria\n\nA test shows the index.", false},
		{"## Goal\n\nThe run creates index.json.\n\n## Acceptance Criteria\n\nA test shows the index.", false},
		{"## Goal\n\nThe banner names the epic.\n\n## Acceptance Criteria\n\nA test shows the banner.", true},
	} {
		if got := !writesFile(c.bead) || failsSafe(c.bead); got != c.ok {
			t.Errorf("bead %q: passes = %v, want %v", c.bead, got, c.ok)
		}
	}
	if !failsSafe(exemplar) {
		t.Error("the task exemplar has no Fails safe: clause")
	}
	// each criterion is a plain sentence: the why is the Goal's, said once,
	// and the source one field, so neither crowds a line (R23, R45)
	_, ac, _ := strings.Cut(exemplar, "## Acceptance Criteria")
	for line := range strings.Lines(strings.TrimSpace(ac)) {
		if strings.Contains(line, "so that") || strings.Contains(line, "(source:") {
			t.Errorf("an exemplar criterion carries its why or its source: %s", line)
		}
	}
	// a change to the lines a person reads quotes them in their own
	// section, names its golden file, and has them read cold before dk
	// sees them; the review compares them (R44)
	for path, wants := range map[string][]string{
		"skills/task/SKILL.md":               {"`## Lines dk reads`", "Quote each line exactly", "`Golden: <path>`", "a fresh subagent", "in its own words"},
		"skills/task/references/exemplar.md": {"## Lines dk reads", "Golden: `"},
		"skills/review/SKILL.md":             {"`Golden: <path>`", "compare each line the diff adds or alters"},
		"spec/plan.md":                       {"**R44.**", "`## Lines dk reads`", `So that: "dk's attention": no build waits on dk for wording`},
	} {
		text := strings.Join(strings.Fields(readRepoFile(t, path)), " ")
		for _, want := range wants {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q", path, want)
			}
		}
	}
	// a requirement names its source, a task bead once in its Goal; a
	// contract change cites a decision (R45)
	for path, source := range map[string]string{"skills/epic/SKILL.md": "(source: mine)", "skills/task/SKILL.md": "`Source: …`"} {
		text := strings.Join(strings.Fields(readRepoFile(t, path)), " ")
		// a dk source is his own dated words read where he wrote them, never
		// a plan, summary or Claude's text; else it is mine, a proposal
		for _, want := range []string{source, "`Follows: <id>` or `Reopens: <id>`", "Only a `dk:` source makes a MUST", "read in his own message or transcript", "A plan step, a summary or your own earlier text is not dk", "marked as your proposal"} {
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q", path, want)
			}
		}
	}
	body := exemplar[strings.LastIndex(exemplar, "\n---\n"):]
	body, _, _ = strings.Cut(body, "## Acceptance Criteria")
	for _, p := range paragraphs(body) {
		if n := strings.Count(p, ". ") + strings.Count(p, "? ") + strings.Count(p, "! ") + 1; n > 2 {
			t.Errorf("the task exemplar has a paragraph of %d sentences: %q", n, p)
		}
	}
	if !strings.Contains(readRepoFile(t, "skills/epic/assets/template.md"), "\n## Requirements\n") {
		t.Error("the epic template has no ## Requirements section")
	}
	if !strings.Contains(readRepoFile(t, "skills/charter/SKILL.md"), "project/charter") {
		t.Error("skills/charter/SKILL.md does not name kind project/charter")
	}
	old := regexp.MustCompile(`Brief: nug|Charter: nug|Spec: |## What`)
	files := []string{"README.md"}
	must(t, filepath.WalkDir(filepath.Join("..", "..", "skills"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".md") {
			files = append(files, strings.TrimPrefix(path, filepath.Join("..", "..")+string(filepath.Separator)))
		}
		return err
	}))
	for _, f := range files {
		for i, line := range strings.Split(readRepoFile(t, f), "\n") {
			if old.MatchString(line) {
				t.Errorf("%s:%d names the old shape: %s", f, i+1, line)
			}
		}
	}
}

// writesFile reports whether a line of a bead says the work writes a file,
// by the word or by a name with an extension.
func writesFile(bead string) bool {
	return regexp.MustCompile(`(?i)\b(writes?|creates?|saves?|replaces?|overwrites?)\b[^\n]*(\bfiles?\b|\w\.[a-z]{1,5}\b)`).MatchString(bead)
}

// failsSafe reports whether a bead's acceptance criteria hold a Fails safe: clause.
func failsSafe(bead string) bool {
	_, ac, _ := strings.Cut(bead, "## Acceptance Criteria")
	return regexp.MustCompile(`(?m)^Fails safe: \S`).MatchString(ac)
}

// paragraphs splits a markdown body into its paragraphs, each with its lines
// joined by a space; headings and list items are not paragraphs.
func paragraphs(body string) []string {
	var out, cur []string
	flush := func() {
		if len(cur) > 0 {
			out = append(out, strings.Join(cur, " "))
			cur = nil
		}
	}
	numbered := regexp.MustCompile(`^\d+\. `)
	for line := range strings.Lines(body) {
		line = strings.TrimSpace(line)
		switch {
		case line == "", strings.HasPrefix(line, "#"), strings.HasPrefix(line, "- "), numbered.MatchString(line):
			flush()
		default:
			cur = append(cur, line)
		}
	}
	flush()
	return out
}

func readRepoFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", name))
	must(t, err)
	return string(b)
}

// Bruce is listed, so dk can address him by name, states his goal first, takes an epic or the whole
// backlog, and runs intake, status, close and report in that order; an
// approved plan becomes a build task, and status is one line (sdlc-02xg); his two messages to dk name no requirement (R49).
func TestSkillsCarryBruce(t *testing.T) {
	skill := readRepoFile(t, "skills/bruce/SKILL.md")
	text := strings.Join(strings.Fields(skill), " ")
	if strings.Contains(skill, "\ndisable-model-invocation: true\n") {
		t.Error("skills/bruce/SKILL.md is unlisted: dk cannot address Bruce by name")
	}
	if help := readRepoFile(t, "skills/help/SKILL.md"); !strings.Contains(help, "(bruce)") || !strings.Contains(help, "`/sdlc:bruce`") {
		t.Error("skills/help/SKILL.md does not name bruce")
	}
	_, body, _ := strings.Cut(strings.TrimPrefix(skill, "---\n"), "\n---\n")
	first, _, _ := strings.Cut(strings.TrimSpace(body), "\n\n")
	if first = strings.Join(strings.Fields(first), " "); !strings.Contains(first, "dk hands Bruce an epic, or the backlog, sees the sweep's progress in a session, and hears at the end that it landed") || !strings.Contains(first, "or a question that is his") {
		t.Errorf("the first paragraph is not the goal: %s", first)
	}
	if !strings.Contains(text, "`/sdlc:bruce` with no epic, or \"Bruce, clear the backlog\", takes the whole repo") {
		t.Error("Bruce takes no backlog: /sdlc:bruce with no epic is not the whole repo")
	}
	step := func(from, to string) string {
		i, j := strings.Index(text, from), strings.Index(text, to)
		if i < 0 || j < i {
			t.Fatalf("%q is not before %q", from, to)
		}
		return text[i:j]
	}
	for part, wants := range map[string][]string{
		step("1. Intake.", "2. Status."):   {"every question that is dk's at once", "--labels needs-dk", "sdlc sweep <epic>", "in the background", "Any other stop (a PR held for dk, say): file the line that stopped it as a needs-dk bead, under the bead it holds and under each other open bead of the epic it leaves unbuilt, a bead that waits on the held one among them", "File one question for each held PR, titled with that PR's part of the line as the sweep printed it, which opens with the held PR's number", "when dk answers, close the copies with the one he answered", "When the hold ends without his answer (the held PR merged or closed on GitHub), close the question and every copy", "each time you start, close those first", "`sdlc health` starts Bruce again only on work that waits on no open needs-dk bead", "relay each milestone and each status line the watch prints", "in the sweep skill's form", "and nothing between", "When dk approves a plan on a needs-dk bead, record his words on it", "the approved plan as its acceptance"},
		step("2. Status.", "3. Close."):    {"sdlc status <epic>", "`sdlc status` for the backlog", "never the sweep's output file", "in one line", "Say nothing of the beads still waiting unless dk asks"},
		step("3. Close.", "4. Report."):    {"every bead is merged", "its acceptance holds on main", "`sdlc status <epic>` shows no work not on GitHub"},
		step("4. Report.", "I merged #11"): {"relay each milestone and each status line in a session (step 1), not each event", "Mail Trixi only the closing message below, never a milestone", "that closing question, filed as a needs-dk bead first", "257f1a518473"},
	} {
		for _, want := range wants {
			if !strings.Contains(part, want) {
				t.Errorf("%.12s lacks %q", part, want)
			}
		}
	}
	// a recommended cut survives a skeptic who read its evidence at the
	// source before it reaches dk, in Bruce and in triage alike
	for _, f := range []string{"skills/bruce/SKILL.md", "skills/triage/SKILL.md"} {
		body := strings.Join(strings.Fields(readRepoFile(t, f)), " ")
		for _, want := range []string{"Give a fresh agent only the claim and where its evidence lives", "not your reasoning", "`Skeptic: stood | fell, <what it read>, confidence <n>%`", "about 75%", "`Skeptic: fell, read garden.jsonl: every failure is one expired login, confidence 90%`"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %q", f, want)
			}
		}
	}
	if spec := strings.Join(strings.Fields(readSpec(t)), " "); !strings.Contains(spec, "relay each line the watch prints to dk, one line each as it comes and not each sweep event: a PR held, a bead stopped or failed, the sweep's end and the status line every 30 minutes, but not a bead building, shipped or merged, which the board above the prompt and `sdlc status` show") {
		t.Error("SPEC.md R49 does not say Bruce relays each milestone and status line, not each event")
	}
	for _, m := range []string{"ex-e landed: notes save and list. I merged #11, #12, #13.", "dk, ex-e waits on one call from you. ex-e.11: sync notes on save or on a timer? I recommend on save; nothing is lost if the app dies."} {
		if !strings.Contains(text, "`"+m+"`") {
			t.Errorf("the skill lacks the message %q", m)
		}
		if r := regexp.MustCompile(`\bR[0-9]+\b`).FindString(m); r != "" {
			t.Errorf("the message %q names %s", m, r)
		}
	}
}

// The writer of a line a client's user reads writes it from docs/voice.md,
// and the agent that applies dk's correction from an epic's words review
// adds the corrected line there, so no correction is made twice.
func TestSkillsCarryTheVoiceFile(t *testing.T) {
	for path, want := range map[string]string{
		"skills/task/SKILL.md":     "write a line a client's user reads from docs/voice.md",
		"skills/findings/SKILL.md": "add the corrected line to docs/voice.md in the same PR",
	} {
		if text := strings.Join(strings.Fields(readRepoFile(t, path)), " "); !strings.Contains(text, want) {
			t.Errorf("%s lacks %q", path, want)
		}
	}
}
