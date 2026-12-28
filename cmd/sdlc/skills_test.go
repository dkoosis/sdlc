package main

import (
	"fmt"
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
	// decision nugs are switched off, so a prior choice is found in closed
	// beads and merged PRs too, and cited by bead id or PR number (R45)
	for _, path := range []string{"skills/task/SKILL.md", "skills/epic/SKILL.md", "skills/triage/SKILL.md"} {
		text := strings.Join(strings.Fields(readRepoFile(t, path)), " ")
		for _, want := range []string{`bd search "<word>" --status closed`, `bd list --status closed --desc-contains "<word>"`,
			`gh pr list --state merged --search "<word>"`, "mnemd recall --kind reference/decision", "bead id or a PR number", "waits for dk"} {
			if path == "skills/triage/SKILL.md" && (want == "bead id or a PR number" || want == "waits for dk") {
				continue // triage cites no Follows: or Reopens:
			}
			if !strings.Contains(text, want) {
				t.Errorf("%s lacks %q", path, want)
			}
		}
	}
	if text := strings.Join(strings.Fields(readRepoFile(t, "spec/plan.md")), " "); !strings.Contains(text, "closed beads (title and description) and merged PRs, beside the decision nugs") || !strings.Contains(text, "a bead id or a PR number") {
		t.Error("R45 does not search closed beads and merged PRs")
	}
	if text := strings.Join(strings.Fields(readRepoFile(t, "skills/task/SKILL.md")), " "); !strings.Contains(text, "only come true after the merge, such as a deploy or a sign-in, goes on the epic") {
		t.Error("the task skill does not send an after-merge condition to the epic")
	}
	// a bead that waits on someone other than dk is held, not listed to build
	// (sdlc-hkdf)
	_, step8, _ := strings.Cut(readRepoFile(t, "skills/task/SKILL.md"), "\n8. ")
	step8, _, _ = strings.Cut(step8, "\n## ")
	step8 = strings.Join(strings.Fields(step8), " ")
	for _, want := range []string{"the answer of someone other than dk", "bd label add <this> hold", `bd comments add <this> "Held: <who must answer what>"`} {
		if !strings.Contains(step8, want) {
			t.Errorf("step 8 of the task skill lacks %q", want)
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

// Bruce is listed, so dk can address him by name, help names him, his skill
// runs intake, status, close and report in that order, and his two messages
// to dk name no requirement (R49). The checks read the skill's structure, not
// its sentences: the skill is a prompt, and rewording one leaves this green.
func TestSkillsCarryBruce(t *testing.T) {
	skill := readRepoFile(t, "skills/bruce/SKILL.md")
	if strings.Contains(skill, "\ndisable-model-invocation: true\n") {
		t.Error("skills/bruce/SKILL.md is unlisted: dk cannot address Bruce by name")
	}
	if help := readRepoFile(t, "skills/help/SKILL.md"); !strings.Contains(help, "(bruce)") || !strings.Contains(help, "`/sdlc:bruce`") {
		t.Error("skills/help/SKILL.md does not name bruce")
	}
	for _, f := range bruceSkillFaults(skill) {
		t.Error(f)
	}
	for _, want := range []string{"sdlc merge <pr> --dk '<his words>'", "Read the refusal line whole", "bd label add <bead> " + dkReads} {
		if !strings.Contains(skill, want) {
			t.Errorf("skills/bruce/SKILL.md does not tell Bruce %q, how a PR is held for dk and released", want)
		}
	}
	reworded := strings.Replace(skill, "1. Intake. Read the epic", "1. Intake. First read the epic", 1)
	if reworded == skill {
		t.Fatal("step 1 no longer opens with the sentence this test rewords")
	}
	if f := bruceSkillFaults(reworded); len(f) > 0 {
		t.Errorf("a reworded sentence in step 1 fails the check: %v", f)
	}
	i, j := strings.Index(skill, "\n3. Close."), strings.Index(skill, "\n4. Report.")
	if f := bruceSkillFaults(skill[:i] + skill[j:]); len(f) == 0 {
		t.Error("the skill without step 3 passes the check")
	}
}

var (
	bruceStep    = regexp.MustCompile(`(?m)^([0-9])\. ([A-Z][a-z]+)\.`)
	bruceMessage = regexp.MustCompile("(?m)^\\s*- when [^:]+: `([^`]+)`$")
)

// bruceSkillFaults returns what is missing from the structure of Bruce's
// skill: steps 1 to 4 (intake, status, close, report) in order, and two
// messages to dk in step 4, neither naming a requirement.
func bruceSkillFaults(skill string) []string {
	var faults []string
	wantSteps := []string{"1. Intake", "2. Status", "3. Close", "4. Report"}
	steps := bruceStep.FindAllStringSubmatch(skill, -1)
	got := make([]string, 0, len(steps))
	for _, m := range steps {
		got = append(got, m[1]+". "+m[2])
	}
	if strings.Join(got, ", ") != strings.Join(wantSteps, ", ") {
		return append(faults, fmt.Sprintf("the skill's steps are %v, not %v", got, wantSteps))
	}
	report := skill[bruceStep.FindAllStringIndex(skill, -1)[3][0]:]
	msgs := bruceMessage.FindAllStringSubmatch(report, -1)
	if len(msgs) != 2 {
		faults = append(faults, fmt.Sprintf("step 4 gives %d messages to dk, not 2", len(msgs)))
	}
	for _, m := range msgs {
		if r := regexp.MustCompile(`\bR[0-9]+\b`).FindString(m[1]); r != "" {
			faults = append(faults, fmt.Sprintf("the message %q names %s", m[1], r))
		}
	}
	return faults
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

// Each skill that files or settles a question says the same thing of which
// ones are dk's (R6), so a question only a recommendation answers is settled
// and not sent to him; Bruce also tests the questions others filed.
func TestSkillsSayWhichQuestionIsDKs(t *testing.T) {
	const rule = "A question is dk's only when it turns on his priorities, money, a message to a person, or lasting work he did not ask for (a new model, dependency, port, service or cost), or when its answer would reverse a decision of his or could not be undone."
	flat := func(path string) string { return strings.Join(strings.Fields(readRepoFile(t, path)), " ") }
	for _, path := range []string{"spec/plan.md", "skills/bruce/SKILL.md", "skills/epic/SKILL.md", "skills/task/SKILL.md", "skills/triage/SKILL.md"} {
		if !strings.Contains(flat(path), rule) {
			t.Errorf("%s does not say which questions are dk's: %q", path, rule)
		}
	}
	for want, why := range map[string]string{
		"Put each open needs-dk bead to the same test before you pass it on": "Bruce relays a question that was never dk's",
		"One that quotes dk keeping the call for himself stays his":          "Bruce closes a question dk kept for himself",
	} {
		if !strings.Contains(flat("skills/bruce/SKILL.md"), want) {
			t.Errorf("skills/bruce/SKILL.md lacks %q, so %s", want, why)
		}
	}
	for path, old := range map[string]string{
		"skills/review/SKILL.md":            "makes a decision he has not made",
		"spec/review.md":                    "makes a decision dk has not made",
		"skills/epic/SKILL.md":              "as is each of the charter's open questions",
		"skills/charter/assets/template.md": "Each becomes a needs-dk child",
	} {
		if strings.Contains(flat(path), old) {
			t.Errorf("%s still sends dk each question he has not ruled on: %q", path, old)
		}
	}
}
