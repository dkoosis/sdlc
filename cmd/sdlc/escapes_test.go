package main

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// A fix opened before the last 50 PRs but merged after one of them still
// counts; a bug fix merged before the oldest of them is not a candidate.
func TestBugFixesOutsidePage(t *testing.T) {
	merged := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	byID := map[string]bead{"sdlc-b": {ID: "sdlc-b", Type: "bug"}}
	prs := []pr{{Number: 30, MergedAt: merged}}
	all := []pr{
		{Number: 31, MergedAt: merged.Add(time.Hour)},
		{Number: 5, Title: "fix: old branch", MergedAt: merged.Add(2 * time.Hour), Body: "Closes: sdlc-b"},
		{Number: 4, Title: "fix: before", MergedAt: merged.Add(-time.Hour), Body: "Closes: sdlc-b"},
	}
	fixes := bugFixes(all, prs, byID)
	got := make([]int, 0, len(fixes))
	for _, p := range fixes {
		got = append(got, p.Number)
	}
	if !slices.Equal(got, []int{5}) {
		t.Errorf("got %v, want [5]", got)
	}
}

// A fix is a later merged PR titled fix: …, whether or not it closes a bug
// bead (#9, #10), or one that closes a bug bead under another type (#11);
// a feat: PR closing a task is not (#8). A fix blames only a PR merged
// within 30 days before it: #12 blames #3, merged 10 days before, and #13,
// 40 days after #3, blames none.
func TestBugFixesByTitle(t *testing.T) {
	merged := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)
	byID := map[string]bead{"sdlc-a": {ID: "sdlc-a", Type: "task"}, "sdlc-b": {ID: "sdlc-b", Type: "bug"}}
	prs := []pr{
		{Number: 11, Title: "refactor: the bug", MergedAt: merged.Add(3 * time.Hour), Body: "Closes: sdlc-b"},
		{Number: 10, Title: "fix: follow-on", MergedAt: merged.Add(2 * time.Hour), Body: "Closes: sdlc-a"},
		{Number: 9, Title: "fix: no bead", MergedAt: merged.Add(time.Hour)},
		{Number: 8, Title: "feat: more", MergedAt: merged.Add(time.Hour), Body: "Closes: sdlc-a"},
		{Number: 3, Title: "feat: a", MergedAt: merged},
	}
	var got []int
	for _, p := range bugFixes(prs, prs, byID) {
		got = append(got, p.Number)
	}
	if !slices.Equal(got, []int{11, 10, 9}) {
		t.Errorf("bugFixes = %v, want [11 10 9]", got)
	}
	fixes := []fix{
		{number: 12, at: merged.AddDate(0, 0, 10), wrote: []string{"(#3)"}},
		{number: 13, at: merged.AddDate(0, 0, 40), wrote: []string{"(#3)"}},
	}
	if got := blamed(prs, fixes); !slices.Equal(got, []escape{{12, 3}}) {
		t.Errorf("blamed = %v, want [{12 3}]", got)
	}
}

func TestMergedAs(t *testing.T) {
	if m := mergedAs.FindStringSubmatch("fix: wrap leaves alone a worktree (#193)"); len(m) < 2 || m[0] != "(#193)" {
		t.Errorf("got %v, want (#193)", m)
	}
	if m := mergedAs.FindStringSubmatch("fix: x (#7)"); len(m) < 2 || m[1] != "7" {
		t.Errorf("got %v, want 7", m)
	}
}

// changed reads the old lines a diff changes or removes, from git's -U0 and
// from GitHub's, with 3 lines of context: a run of added lines is a hunk of
// 0 lines after the line it follows, and a new file changes no old line.
func TestChanged(t *testing.T) {
	diff := "--- a/README.md\n+++ b/README.md\n@@ -14 +14 @@ x\n-a\n+b\n@@ -20,3 +20,0 @@\n-c\n-d\n-e\n@@ -30,0 +31,2 @@\n+f\n+g\n" +
		"--- a/ctx.go\n+++ b/ctx.go\n@@ -10,7 +10,8 @@\n a\n b\n c\n-d\n+D\n+E\n e\n f\n g\n" +
		"--- /dev/null\n+++ b/new.go\n@@ -0,0 +1 @@\n+n\n"
	got := changed(diff, nil)
	want := map[string][]hunk{"README.md": {{14, 1}, {20, 3}, {30, 0}}, "ctx.go": {{13, 1}}}
	if len(got) != 2 || !slices.Equal(got["README.md"], want["README.md"]) || !slices.Equal(got["ctx.go"], want["ctx.go"]) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// blameLines reads each line's commit, place, file and subject from git
// blame --line-porcelain; a subject with no "(#N)" names no PR.
func TestBlameLines(t *testing.T) {
	sha := strings.Repeat("a", 40)
	blame := sha + " 3 7 1\nauthor dk\nsummary feat: a thing (#3)\nprevious " + strings.Repeat("b", 40) + " x.go\nfilename x.go\n\tline\n" +
		strings.Repeat("c", 40) + " 5 8\nsummary fix: no PR\nfilename y.go\n\t\tsecond\n"
	got := blameLines(blame)
	want := []blameLine{{sha: sha, file: "x.go", summary: "feat: a thing (#3)", text: "line", orig: 3, final: 7},
		{sha: strings.Repeat("c", 40), file: "y.go", summary: "fix: no PR", text: "\tsecond", orig: 5, final: 8}}
	if len(got) != 2 || !slices.Equal(got, want) || mergedAs.FindString(got[0].summary) != "(#3)" || mergedAs.FindString(got[1].summary) != "" {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

// A bug fix blames, SZZ style, the PR that wrote a code line it deleted
// or changed: #3 deletes a line #1 wrote; in the same fix it reindents a
// line, rewords a comment, adds a field it declares to the end of a literal
// and changes a test, all #2's, changes a line of
// README.md and SPEC.md and a skill's heading #6 wrote, all docs, as any
// markdown is, and bumps plugin.json's version, which
// blame no one. Each blamed pair is listed, and counts against each reviewer of the
// blamed PR, merged within 30 days before the fix (#5 blames #1 40 days
// late, so not), on that reviewer's own last PRs, not the last 50 merged.
func TestEscapes(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", gitConfig)
	commit := func(subject string, files map[string]string) {
		for path, s := range files {
			must(t, os.WriteFile(path, []byte(s), 0o644))
		}
		for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", subject}} {
			_, err := command(t.Context(), "git", args...)
			must(t, err)
		}
	}
	_, err := command(t.Context(), "git", "init", "-q", "-b", "main")
	must(t, err)
	must(t, os.MkdirAll("skills/x", 0o755))
	commit("docs: start (#0)", map[string]string{"README.md": "# a\n\nIt does a.\n", "SPEC.md": "R1 a.\n"})
	commit("feat: a (#1)", map[string]string{"a.go": "package a\n\nfunc A() int {\n\tx := 1\n\treturn x\n}\n"})
	commit("feat: b (#2)", map[string]string{
		"b.go":        "package a\n\n// B is two.\nfunc B() int {\n\treturn 2\n}\n\ntype T struct {\n\ta int\n}\n\nvar t = T{a: 1}\n",
		"b_test.go":   "package a\n\nvar y = 1\n",
		"b.test.ts":   "const y = 1;\n",
		"plugin.json": "{\n  \"name\": \"b\",\n  \"version\": \"0.1.0\"\n}\n",
	})
	commit("feat: skill (#6)", map[string]string{"skills/x/SKILL.md": "# x\n\n## Steps\n\n1. Do x.\n"})
	commit("fix: a (#3)", map[string]string{
		"a.go":              "package a\n\nfunc A() int {\n\treturn 3\n}\n",
		"b.go":              "package a\n\n// B is 2.\nfunc B() int {\n    return 2\n}\n\ntype T struct {\n\ta int\n\tb int\n}\n\nvar t = T{a: 1, b: 2}\n",
		"b_test.go":         "package a\n\nvar y = 2\n",
		"b.test.ts":         "const y = 2;\n",
		"skills/x/SKILL.md": "# x\n\n## Then\n\n1. Do x.\n",
		"README.md":         "# a\n\nIt does b.\n",
		"SPEC.md":           "R1 b.\n",
		"plugin.json":       "{\n  \"name\": \"b\",\n  \"version\": \"0.1.1\"\n}\n",
	})
	day := func(d int) time.Time { return time.Date(2026, 9, d, 0, 0, 0, 0, time.UTC) }
	fixes, err := readFixes(t.Context(), []pr{{Number: 3, Title: "fix: a", MergedAt: day(10)}})
	must(t, err)
	if len(fixes) != 1 || !slices.Equal(fixes[0].wrote, []string{"(#1)"}) {
		t.Fatalf("readFixes = %+v, want #3 to blame #1 alone", fixes)
	}
	// A line a split moved to a new file blames the PR that wrote it, not the split.
	d := "package a\n\nfunc D() string {\n\treturn \"the moved line keeps its author\"\n}\n"
	commit("feat: d (#8)", map[string]string{"d.go": d})
	commit("refactor: split (#9)", map[string]string{"d.go": "package a\n", "e.go": d})
	commit("fix: d (#10)", map[string]string{"e.go": "package a\n\nfunc D() string {\n\treturn \"the moved line keeps its first author\"\n}\n"})
	if moved, err := readFixes(t.Context(), []pr{{Number: 10}}); err != nil || len(moved) != 1 || !slices.Equal(moved[0].wrote, []string{"(#8)"}) {
		t.Fatalf("readFixes = %+v, %v, want #10 to blame #8 alone", moved, err)
	}
	// A short line a split moved, inside a block it moved whole, blames the
	// PR that wrote it too (sdlc's fix #838 changed `return star, say + "\n"`,
	// which #786 moved from main.go to report.go, and blamed #786).
	kept := "package a\n\nfunc K() string {\n\tsay := \"the moved block keeps its author\"\n\tsay += \"and so does each line in it\"\n\treturn say\n}\n"
	commit("feat: k (#90)", map[string]string{"k.go": kept})
	commit("refactor: split k (#91)", map[string]string{"k.go": "package a\n", "l.go": kept})
	commit("fix: k (#92)", map[string]string{"l.go": strings.Replace(kept, "return say\n", "return say + \".\"\n", 1)})
	if moved, err := readFixes(t.Context(), []pr{{Number: 92}}); err != nil || len(moved) != 1 || !slices.Equal(moved[0].wrote, []string{"(#90)"}) {
		t.Fatalf("readFixes = %+v, %v, want #92 to blame #90 alone, not the split #91", moved, err)
	}
	// A fix to a part of a line, which a split moved and a later PR only
	// extended, steps back past that PR and through the split to the PR
	// that wrote the part (sdlc's fix #845 changed the start of a line #515
	// had extended with -C20 after #511 moved it, and blamed #511).
	m := "package a\n\nfunc M() []string {\n\targs := []string{\"blame\", \"--porcelain\", \"-w\"}\n\treturn args\n}\n"
	commit("feat: m (#93)", map[string]string{"m.go": m})
	commit("refactor: split m (#94)", map[string]string{"m.go": "package a\n", "n.go": m})
	m = strings.Replace(m, `"-w"}`, `"-w", "-C20"}`, 1)
	commit("fix: m (#95)", map[string]string{"n.go": m})
	commit("fix: m (#96)", map[string]string{"n.go": strings.Replace(m, `"blame"`, `"annotate"`, 1)})
	if moved, err := readFixes(t.Context(), []pr{{Number: 96}}); err != nil || len(moved) != 1 || !slices.Equal(moved[0].wrote, []string{"(#93)"}) {
		t.Fatalf("readFixes = %+v, %v, want #96 to blame #93 alone, not #95 nor the split #94", moved, err)
	}
	// A field the fix declares, added after a nested call, blames no one; a
	// flag added to the end of a list, which the fix declares nowhere, blames
	// the PR that left it out.
	commit("feat: g (#11)", map[string]string{"g.go": "package a\n\ntype G struct {\n\ta int\n}\n\nvar g = G{a: len(\"x\")}\n\nvar args = []string{\"blame\"}\n"})
	commit("fix: g (#12)", map[string]string{"g.go": "package a\n\ntype G struct {\n\ta int\n\tb int\n}\n\nvar g = G{a: len(\"x\"), b: 2}\n\nvar args = []string{\"blame\"}\n"})
	commit("fix: args (#13)", map[string]string{"g.go": "package a\n\ntype G struct {\n\ta int\n\tb int\n}\n\nvar g = G{a: len(\"x\"), b: 2}\n\nvar args = []string{\"blame\", \"-w\"}\n"})
	if g, err := readFixes(t.Context(), []pr{{Number: 12}, {Number: 13}}); err != nil || len(g) != 2 || len(g[0].wrote) != 0 || !slices.Equal(g[1].wrote, []string{"(#11)"}) {
		t.Fatalf("readFixes = %+v, %v, want #12 to blame no one and #13 to blame #11", g, err)
	}
	// A Makefile target the fix declares, added to a list of targets an old
	// line holds, blames no one (mnemd's fix #1223 added body-links to the
	// .PHONY line #1206 wrote); a name the fix declares nowhere still blames,
	// and so does a declared target added as a prerequisite of a target, or
	// an old target the fix rewrites and makes phony.
	commit("feat: m (#14)", map[string]string{"Makefile": ".PHONY: a b\n\na: b\n\techo a\n"})
	commit("fix: m (#15)", map[string]string{"Makefile": ".PHONY: a c b\n\na: b\n\techo a\n\nc: ## C\n\techo c\n"})
	commit("fix: n (#16)", map[string]string{"Makefile": ".PHONY: a c b d\n\na: b\n\techo a\n\nc: ## C\n\techo c\n"})
	commit("fix: p (#17)", map[string]string{"Makefile": ".PHONY: a c b d e\n\na: e b\n\techo a\n\nc: ## C\n\techo c\n\ne:\n\techo e\n"})
	commit("feat: q (#18)", map[string]string{"Makefile": ".PHONY: a c b d e\n\na: e b\n\techo a\n\nc: ## C\n\techo c\n\ne:\n\techo e\n\nz: a\n"})
	commit("fix: r (#19)", map[string]string{"Makefile": ".PHONY: a c b d e z\n\na: e b\n\techo a\n\nc: ## C\n\techo c\n\ne:\n\techo e\n\nz: b\n"})
	if m, err := readFixes(t.Context(), []pr{{Number: 15}, {Number: 16}, {Number: 17}, {Number: 19}}); err != nil || len(m) != 4 || len(m[0].wrote) != 0 || !slices.Equal(m[1].wrote, []string{"(#15)"}) || !slices.Equal(m[2].wrote, []string{"(#14)"}) || !slices.Contains(m[3].wrote, "(#17)") {
		t.Fatalf("readFixes = %+v, %v, want #15 to blame no one, #16 to blame #15, #17 to blame #14 and #19 to blame #17", m, err)
	}
	// A target-specific variable for an existing target declares no target:
	// making that target phony still blames the PR that wrote the .PHONY line.
	commit("fix: s (#20)", map[string]string{"Makefile": ".PHONY: a c b d e z y\n\na: e b\n\techo a\n\nc: ## C\n\techo c\n\ne:\n\techo e\n\nz: b\n\ny: X=1\n"})
	if m, err := readFixes(t.Context(), []pr{{Number: 20}}); err != nil || len(m) != 1 || !slices.Contains(m[0].wrote, "(#19)") {
		t.Fatalf("readFixes = %+v, %v, want #20 to blame #19", m, err)
	}
	// A return the fix moves into a new function, its values kept and only
	// its zeros reshaped, blames no one (sdlc's fix #798 moved #757's
	// "failed: " + exitWhy(err) return into readingsOf); a return whose
	// value the fix changes still blames, and so does one whose zero moves
	// in a return of the same count. A string ending in a backslash ends
	// where Go ends it.
	commit("feat: h (#21)", map[string]string{"h.go": "package a\n\nfunc H(err error) (string, error, error) {\n\treturn \"not read: \" + why(err) + \"\\\\\", nil, nil\n}\n\nfunc I() (string, error) {\n\treturn \"i\", nil\n}\n"})
	commit("fix: h (#22)", map[string]string{"h.go": "package a\n\nfunc H(err error) (string, error, error) {\n\treturn hOf(err), nil, nil\n}\n\nfunc hOf(err error) (string, string) {\n\treturn \"\", \"not read: \" + why(err) + \"\\\\\"\n}\n\nfunc I() (string, error) {\n\treturn \"i\", nil\n}\n"})
	commit("fix: i (#23)", map[string]string{"h.go": "package a\n\nfunc H(err error) (string, error, error) {\n\treturn hOf(err), nil, nil\n}\n\nfunc hOf(err error) (string, string) {\n\treturn \"\", \"not read: \" + why(err) + \"\\\\\"\n}\n\nfunc I() (string, error) {\n\treturn \"\", \"j\"\n}\n\nfunc J() (string, string) {\n\treturn \"x\", \"\"\n}\n"})
	commit("fix: j (#24)", map[string]string{"h.go": "package a\n\nfunc H(err error) (string, error, error) {\n\treturn hOf(err), nil, nil\n}\n\nfunc hOf(err error) (string, string) {\n\treturn \"\", \"not read: \" + why(err) + \"\\\\\"\n}\n\nfunc I() (string, error) {\n\treturn \"\", \"j\"\n}\n\nfunc J() (string, string) {\n\treturn \"\", \"x\"\n}\n"})
	if h, err := readFixes(t.Context(), []pr{{Number: 22}, {Number: 23}, {Number: 24}}); err != nil || len(h) != 3 || len(h[0].wrote) != 0 || !slices.Equal(h[1].wrote, []string{"(#21)"}) || !slices.Equal(h[2].wrote, []string{"(#23)"}) {
		t.Fatalf("readFixes = %+v, %v, want #22 to blame no one, #23 to blame #21 and #24 to blame #23", h, err)
	}
	// Lines the fix moves into a function it adds, whole or with defer in
	// front, blame no one (sdlc's fix #801 moved #793's bd dolt pull lines
	// into doltPull); a line moved within its own function still blames.
	commit("feat: p (#25)", map[string]string{"p.go": "package a\n\nfunc P(dirs []string) {\n\tfor _, dir := range dirs {\n\t\tpull, cancel := context.WithTimeout(ctx, pullTimeout)\n\t\t_, err := run(pull, dir, \"pull\")\n\t\tcancel()\n\t\tuse(err)\n\t}\n}\n"})
	commit("fix: p (#26)", map[string]string{"p.go": "package a\n\nfunc P(dirs []string) {\n\tfor _, dir := range dirs {\n\t\terr := pullIn(dir)\n\t\tuse(err)\n\t}\n}\n\nfunc pullIn(dir string) error {\n\tpull, cancel := context.WithTimeout(ctx, pullTimeout)\n\tdefer cancel()\n\t_, err := run(pull, dir, \"pull\")\n\treturn err\n}\n"})
	commit("fix: q (#27)", map[string]string{"p.go": "package a\n\nfunc P(dirs []string) {\n\tfor _, dir := range dirs {\n\t\terr := pullIn(dir)\n\t\tuse(err)\n\t}\n}\n\nfunc pullIn(dir string) error {\n\tpull, cancel := context.WithTimeout(ctx, pullTimeout)\n\t_, err := run(pull, dir, \"pull\")\n\tdefer cancel()\n\treturn err\n}\n"})
	// One line in a new function excuses one old line, not two (#29); a
	// lone "}" excuses none (#31), nor does a line whose defer the fix drops
	// (#33).
	commit("feat: r (#28)", map[string]string{"r.go": "package a\n\nfunc R() {\n\ta()\n\tuse(1)\n" + "\tuse(1)\n\tb()\n}\n"})
	commit("fix: r (#29)", map[string]string{"r.go": "package a\n\nfunc S() {\n\tuse(1)\n}\n\nfunc R() {\n\ta()\n\tb()\n}\n"})
	commit("feat: t (#30)", map[string]string{"t.go": "package a\n\nfunc T() {\n\tif a {\n\t\tx()\n\t}\n\ty()\n}\n"})
	commit("fix: t (#31)", map[string]string{"t.go": "package a\n\nfunc T() {\n\tif a {\n\t\tx()\n\ty()\n}\n\nfunc V() {\n\tif b {\n\t\tz()\n\t}\n}\n"})
	commit("feat: u (#32)", map[string]string{"u.go": "package a\n\nfunc U() {\n\tmu.Lock()\n\tdefer mu.Unlock()\n\twork()\n}\n"})
	commit("fix: u (#33)", map[string]string{"u.go": "package a\n\nfunc U() {\n\tmu.Lock()\n\twork()\n}\n\nfunc W() {\n\tmu.Unlock()\n}\n"})
	if m, err := readFixes(t.Context(), []pr{{Number: 26}, {Number: 27}, {Number: 29}, {Number: 31}, {Number: 33}}); err != nil || len(m) != 5 || len(m[0].wrote) != 0 || !slices.Equal(m[1].wrote, []string{"(#26)"}) || !slices.Equal(m[2].wrote, []string{"(#28)"}) || !slices.Equal(m[3].wrote, []string{"(#30)"}) || !slices.Equal(m[4].wrote, []string{"(#32)"}) {
		t.Fatalf("readFixes = %+v, %v, want #26 to blame no one, #27 to blame #26, #29 to blame #28, #31 to blame #30 and #33 to blame #32", m, err)
	}
	// So too a line the fix moves into a function it adds in another file,
	// even where git keeps that function's copy as an unchanged line
	// (sdlc's fix #845 moved #816's "for path, hunks := range
	// changed(diff, unextended(diff))" from reworkbench.go into fixBlame,
	// which took over readFixes' own copy); a line moved into a function
	// another file already has still blames (#199), as does a short line
	// whose like is in another file's new function (#201), and a line whose
	// like is in a function the fix only changed the signature of (#202).
	movedGo := func(body string) string {
		return "package a\n\nfunc E(xs []string) {\n\tbegin(xs)\n" + body + "\tend(xs)\n}\n"
	}
	commit("feat: c (#197)", map[string]string{
		"c.go":     "package a\n\nfunc C(xs []string) {\n\tuse(changedLines(xs, unextended(xs)))\n\tdone(xs)\n}\n",
		"moved.go": movedGo("\tuse(changedLines(xs, unextended(xs)))\n"),
	})
	commit("fix: c (#198)", map[string]string{
		"c.go":     "package a\n\nfunc C(xs []string) {\n\tshared(xs)\n\tdone(xs)\n}\n",
		"moved.go": movedGo("\tshared(xs)\n}\n\nfunc shared(xs []string) {\n\tuse(changedLines(xs, unextended(xs)))\n"),
	})
	commit("fix: c (#199)", map[string]string{
		"c.go":     "package a\n\nfunc C(xs []string) {\n\tshared(xs)\n}\n",
		"moved.go": movedGo("\tshared(xs)\n}\n\nfunc shared(xs []string) {\n\tuse(changedLines(xs, unextended(xs)))\n\tdone(xs)\n"),
	})
	if m, err := readFixes(t.Context(), []pr{{Number: 198}, {Number: 199}}); err != nil || len(m) != 2 || len(m[0].wrote) != 0 || !slices.Equal(m[1].wrote, []string{"(#197)"}) {
		t.Fatalf("readFixes = %+v, %v, want #198 to blame no one and #199 to blame #197", m, err)
	}
	commit("feat: g (#200)", map[string]string{
		"g.go": "package a\n\nfunc G(xs []string) {\n\twork(xs)\n\tdone(xs)\n}\n\nfunc H(xs []string) {\n\tuse(xs)\n}\n",
		"h.go": "package a\n\nfunc I(xs []string) {\n\tstep(xs)\n}\n",
	})
	commit("fix: g (#201)", map[string]string{
		"g.go": "package a\n\nfunc G(xs []string) {\n\tdone(xs)\n}\n\nfunc H(xs []string) {\n\tuse(xs)\n}\n",
		"h.go": "package a\n\nfunc I(xs []string) {\n\tstep(xs)\n}\n\nfunc J(xs []string) {\n\twork(xs)\n}\n",
	})
	commit("fix: h (#202)", map[string]string{
		"g.go": "package a\n\nfunc G(xs []string) {\n}\n\nfunc H(xs []string) error {\n\tuse(xs)\n\tdone(xs)\n}\n",
	})
	if m, err := readFixes(t.Context(), []pr{{Number: 201}, {Number: 202}}); err != nil || len(m) != 2 || !slices.Equal(m[0].wrote, []string{"(#200)"}) || !slices.Equal(m[1].wrote, []string{"(#200)"}) {
		t.Fatalf("readFixes = %+v, %v, want #201 and #202 to blame #200", m, err)
	}
	// A fix that changes a part of a line its last PRs did not write blames
	// the PR that wrote that part (sdlc's fix #805 changed s.Minutes <
	// s.full, which #514 had only extended with + seen, and #442 with why ==
	// atLimit && before it); a fix that changes the part the last PR wrote
	// blames it.
	k := func(kx, lx string) string {
		return "package a\n\nfunc K() string {\n\treturn " + kx + "\n}\n\nfunc L() string {\n\treturn " + lx + "\n}\n"
	}
	commit("feat: k (#34)", map[string]string{"k.go": k("keep(a, b < c), 0", "keep(a, b < c), 0")})
	commit("feat: seen (#35)", map[string]string{"k.go": k("keep(a, b < c) + seen, 0", "keep(a, b < c) + seen, 0")})
	commit("feat: x (#36)", map[string]string{"k.go": k("keep(x, a, b < c) + seen, 0", "keep(a, b < c) + seen, 0")})
	commit("fix: k (#37)", map[string]string{"k.go": k("keep(x, a, cut()) + seen, 0", "keep(a, b < c) + said, 0")})
	if got, err := readFixes(t.Context(), []pr{{Number: 37}}); err != nil || len(got) != 1 || !slices.Equal(got[0].wrote, []string{"(#34)", "(#35)"}) {
		t.Fatalf("readFixes = %+v, %v, want #37 to blame #34 for K and #35 for L", got, err)
	}
	// A line a PR added beside one it extended, in one hunk, is that PR's
	// alone (#40 blames #39); a comment added above the line extended, or
	// a reindent blame passes over, does not stop the walk back (#44
	// blames #41, past #42's + seen and #43's if).
	commit("feat: m (#38)", map[string]string{"m.go": "package a\n\nfunc M() int {\n\treturn alpha(a, b)\n}\n"})
	commit("feat: log (#39)", map[string]string{"m.go": "package a\n\nfunc M() int {\n\tlog(a, b)\n\treturn alpha(a, b) + seen\n}\n"})
	commit("fix: log (#40)", map[string]string{"m.go": "package a\n\nfunc M() int {\n\tlog(c, b)\n\treturn alpha(a, b) + seen\n}\n"})
	commit("feat: n (#41)", map[string]string{"n.go": "package a\n\nfunc N() int {\n\treturn keep(a, b < c), 0\n}\n"})
	commit("feat: seen (#42)", map[string]string{"n.go": "package a\n\nfunc N() int {\n\t// seen too\n\treturn keep(a, b < c) + seen, 0\n}\n"})
	commit("feat: if (#43)", map[string]string{"n.go": "package a\n\nfunc N() int {\n\t// seen too\n\tif ok {\n\t\treturn keep(a, b < c) + seen, 0\n\t}\n}\n"})
	commit("fix: n (#44)", map[string]string{"n.go": "package a\n\nfunc N() int {\n\t// seen too\n\tif ok {\n\t\treturn keep(a, cut()) + seen, 0\n\t}\n}\n"})
	if got, err := readFixes(t.Context(), []pr{{Number: 40}, {Number: 44}}); err != nil || len(got) != 2 || !slices.Equal(got[0].wrote, []string{"(#39)"}) || !slices.Equal(got[1].wrote, []string{"(#41)"}) {
		t.Fatalf("readFixes = %+v, %v, want #40 to blame #39 and #44 to blame #41", got, err)
	}
	// A condition a fix widens with "|| x" that calls a function the same
	// fix adds, even split over lines, blames no one (sdlc's fix #817 added
	// "|| ... listed(old, a)" to the return #816 wrote, and added listed);
	// one widened with a name the fix does not add still blames (#47).
	commit("feat: w (#45)", map[string]string{"w.go": "package a\n\nfunc W(a []int) bool {\n\tif a == nil {\n\t\treturn false\n\t}\n\treturn !any(a, func(b int) bool { return has(b) })\n}\n"})
	commit("fix: w (#46)", map[string]string{"w.go": "package a\n\nfunc W(a []int) bool {\n\tif a == nil {\n\t\treturn false\n\t}\n\treturn !any(a, func(b int) bool {\n\t\treturn has(b) || b > 0 && fresh(b)\n\t})\n}\n\nfunc fresh(b int) bool {\n\treturn b > 1\n}\n"})
	commit("fix: w (#47)", map[string]string{"w.go": "package a\n\nfunc W(a []int) bool {\n\tif a == nil || len(a) == 0 {\n\t\treturn false\n\t}\n\treturn !any(a, func(b int) bool {\n\t\treturn has(b) || b > 0 && fresh(b)\n\t})\n}\n\nfunc fresh(b int) bool {\n\treturn b > 1\n}\n"})
	if got, err := readFixes(t.Context(), []pr{{Number: 46}, {Number: 47}}); err != nil || len(got) != 2 || len(got[0].wrote) != 0 || !slices.Equal(got[1].wrote, []string{"(#45)"}) {
		t.Fatalf("readFixes = %+v, %v, want #46 to blame no one and #47 to blame #45", got, err)
	}
	// So too a condition a fix narrows with "&& x", x a call to a function
	// it adds (sdlc's fix #843 added "&& !moved(path, old)" to the "})" #817
	// wrote, and added moved); one narrowed with no new function still
	// blames (#196).
	commit("feat: x (#194)", map[string]string{"x.go": "package a\n\nfunc X(a []int) bool {\n\treturn !any(a, func(b int) bool {\n\t\treturn has(b)\n\t})\n}\n"})
	commit("fix: x (#195)", map[string]string{"x.go": "package a\n\nfunc X(a []int) bool {\n\tstale := func(a []int) bool { return len(a) > 9 }\n\treturn !any(a, func(b int) bool {\n\t\treturn has(b)\n\t}) && !stale(a)\n}\n"})
	commit("fix: x (#196)", map[string]string{"x.go": "package a\n\nfunc X(a []int) bool {\n\tstale := func(a []int) bool { return len(a) > 9 }\n\treturn !any(a, func(b int) bool {\n\t\treturn has(b)\n\t}) && !stale(a) && len(a) > 0\n}\n"})
	// The same, with "&& !x" inserted before an "&& !" the line had, which
	// reads as "x && !" inserted one clause later (sdlc's fix #851 added
	// "&& !split(…)" before #843's "&& !moved(path, old)"): #296 blames no one.
	commit("fix: x (#296)", map[string]string{"x.go": "package a\n\nfunc X(a []int) bool {\n\tstale := func(a []int) bool { return len(a) > 9 }\n\treturn !any(a, func(b int) bool {\n\t\treturn has(b)\n\t}) && !fresh(a) && !stale(a) && len(a) > 0\n}\n\nfunc fresh(a []int) bool {\n\treturn len(a) < 2\n}\n"})
	// An "&&" inside a string the fix changes, past an escaped quote, is no clause: #298 still
	// blames #297.
	commit("feat: q (#297)", map[string]string{"q.go": "package a\n\nfunc Q(s string) bool {\n\treturn strings.Contains(s, \"say \\\" && done\")\n}\n"})
	commit("fix: q (#298)", map[string]string{"q.go": "package a\n\nfunc Q(s string) bool {\n\treturn strings.Contains(s, \"say \\\" && \"+status()+\" && done\")\n}\n\nfunc status() string {\n\treturn \"open\"\n}\n"})
	if got, err := readFixes(t.Context(), []pr{{Number: 195}, {Number: 196}, {Number: 296}, {Number: 298}}); err != nil || len(got) != 4 || len(got[0].wrote) != 0 || !slices.Equal(got[1].wrote, []string{"(#195)"}) || len(got[2].wrote) != 0 || !slices.Equal(got[3].wrote, []string{"(#297)"}) {
		t.Fatalf("readFixes = %+v, %v, want #195 and #296 to blame no one, #196 to blame #195 and #298 #297", got, err)
	}
	// A fix that cuts a line down to its own tail, the cut line starting with
	// the tail's first letter, blames the PR that wrote it and does not panic
	// (mnemd's --outcomes did, on "routine, rel, expect string" cut to
	// "rel, expect string").
	commit("feat: y (#203)", map[string]string{"y.go": "package a\n\nfunc Y(\n\troutine, rel, expect string,\n) {\n\tgo y()\n}\n"})
	commit("fix: y (#204)", map[string]string{"y.go": "package a\n\nfunc Y(\n\trel, expect string,\n) {\n\tgo y()\n}\n"})
	if got, err := readFixes(t.Context(), []pr{{Number: 204}}); err != nil || len(got) != 1 || !slices.Equal(got[0].wrote, []string{"(#203)"}) {
		t.Fatalf("readFixes = %+v, %v, want #204 to blame #203", got, err)
	}
	// A line a fix changes only to carry a new value, a return or an
	// assignment that gains names the fix declares or zeros, or a function
	// that gains a result, blames no one (sdlc's fix #834 carried a running
	// run's ID through the lines #617 wrote); a return that gains a name
	// the fix does not declare still blames (#50).
	carry := func(f, g string) string {
		return "package a\n\nvar other = 1\n\nfunc F(xs []string) string {\n" + f + "\n}\n\nfunc g(x string) " + g + "\n}\n"
	}
	running := "\tjob, _ := fRunning(xs)\n\treturn job\n}\n\nfunc fRunning(xs []string) (job string, running int) {\n\tfor _, x := range xs {\n\t\tjob, running = g(x)\n\t\tif job != \"\" {\n\t\t\treturn job, running\n\t\t}\n\t}\n\treturn \"\", 0"
	commit("feat: f (#48)", map[string]string{"f.go": carry("\tfor _, x := range xs {\n\t\tjob := g(x)\n\t\tif job != \"\" {\n\t\t\treturn job\n\t\t}\n\t}\n\treturn \"\"", "string {\n\treturn x")})
	commit("fix: f (#49)", map[string]string{"f.go": carry(running, "(string, int) {\n\treturn x, 0")})
	commit("fix: g (#50)", map[string]string{"f.go": carry(running, "(string, int) {\n\treturn x, 0, other")})
	// A type assertion that gains ", ok", on a name (#52) or on a call's
	// result (#53), changes what the line does and still blames #51. Of
	// two lines with one text, the one the fix changes in value blames its
	// writer (#55) and the one it carries does not (#54), with grouped
	// results (running, n int); a return that gains a parameter the
	// function already had still blames (#58), as does one that gains a
	// name the fix declares only in another function, its caller (#60).
	v := func(a, b string) string {
		return "package a\n\nfunc V(x any) string {\n\t" + a + "\n\tuse(s)\n\treturn s\n}\n\nfunc U() string {\n\t" + b + "\n\tuse(t)\n\treturn t\n}\n"
	}
	commit("feat: v (#51)", map[string]string{"v.go": v("s := x.(string)", "t := f().(string)")})
	commit("fix: v (#52)", map[string]string{"v.go": v("s, ok := x.(string)", "t := f().(string)")})
	commit("fix: u (#53)", map[string]string{"v.go": v("s, ok := x.(string)", "t, ok := f().(string)")})
	commit("feat: c (#54)", map[string]string{"c.go": "package a\n\nfunc C(x string) string {\n\treturn \"\"\n}\n"})
	commit("feat: c (#55)", map[string]string{"c.go": "package a\n\nfunc C(x string) string {\n\tif x == \"\" {\n\t\treturn \"\"\n\t}\n\treturn \"\"\n}\n"})
	commit("fix: c (#56)", map[string]string{"c.go": "package a\n\nfunc C(x string) (got string, running, n int) {\n\tif x == \"\" {\n\t\treturn \"x\", 0, 0\n\t}\n\treturn \"\", running, n\n}\n"})
	commit("feat: d (#57)", map[string]string{"d2.go": "package a\n\nfunc D(x string, other int) string {\n\treturn x\n}\n"})
	commit("fix: d (#58)", map[string]string{"d2.go": "package a\n\nfunc D(x string, other int) (string, int) {\n\treturn x, other\n}\n"})
	e := func(ret, call string) string {
		return "package a\n\nfunc count(xs []string) " + ret + "\n\nfunc caller(xs []string) {\n\t" + call + "\n\tuse(s)\n}\n"
	}
	commit("feat: e (#59)", map[string]string{"e.go": e("string {\n\tn := len(xs)\n\tuse(n)\n\treturn xs[0]\n}", "s := count(xs)")})
	commit("fix: e (#60)", map[string]string{"e.go": e("(string, int) {\n\tn := len(xs)\n\tuse(n)\n\treturn xs[0], n\n}", "s, n := count(xs)")})
	if got, err := readFixes(t.Context(), []pr{{Number: 49}, {Number: 50}, {Number: 52}, {Number: 53}, {Number: 56}, {Number: 58}, {Number: 60}}); err != nil || len(got) != 7 || len(got[0].wrote) != 0 || !slices.Equal(got[1].wrote, []string{"(#49)"}) ||
		!slices.Equal(got[2].wrote, []string{"(#51)"}) || !slices.Equal(got[3].wrote, []string{"(#51)"}) || !slices.Equal(got[4].wrote, []string{"(#55)"}) || !slices.Equal(got[5].wrote, []string{"(#57)"}) || !slices.Equal(got[6].wrote, []string{"(#59)"}) {
		t.Fatalf("readFixes = %+v, %v, want #49 to blame no one, #50 #49, #52 and #53 #51, #56 #55 alone, #58 #57 and #60 #59", got, err)
	}
	// A fix that threads a new value through an if's init, a ":=" turned
	// "=" for a new named result, a part it names first and an error that
	// only gains a note from a function it adds blames no one (sdlc's fix
	// #836 carried a held bead's holder through the lines #503 wrote, #62
	// here); the same fix with a message it rewords (#63) or a part it
	// names as something else (#64) still blames #61.
	h := func(step, bead, in string) string {
		return "package a\n\n" + step + "func closeBead(dir string) " + bead + "\n}\n\nfunc closeIn(dir string) " + in + "\n}\n"
	}
	before := h("",
		"error {\n\terr := closeIn(\"\")\n\tif err != nil {\n\t\tif err = closeIn(dir); err != nil {\n\t\t\treturn fmt.Errorf(\"not closed in %s: %w\", dir, err)\n\t\t}\n\t}\n\treturn nil",
		"error {\n\terr := bd(\"close\", dir)\n\tif err != nil {\n\t\tif m := held(err); m != nil {\n\t\t\terr = bd(\"--actor\", m[1], \"close\", dir)\n\t\t}\n\t}\n\treturn err")
	commit("feat: h (#61)", map[string]string{"h1.go": before, "h2.go": before, "h3.go": before})
	fixed := func(message, part string) string {
		return h("func step(holder string) string {\n\treturn holder\n}\n\n",
			"error {\n\tholder, err := closeIn(\"\")\n\tif err != nil {\n\t\tif holder, err = closeIn(dir); err != nil {\n\t\t\treturn fmt.Errorf(\""+message+"\", dir, err, step(holder))\n\t\t}\n\t}\n\treturn nil",
			"(holder string, err error) {\n\terr = bd(\"close\", dir)\n\tif err != nil {\n\t\tif m := held(err); m != nil {\n\t\t\tholder = "+part+"\n\t\t\terr = bd(\"--actor\", holder, \"close\", dir)\n\t\t}\n\t}\n\treturn holder, err")
	}
	commit("fix: h (#62)", map[string]string{"h1.go": fixed("not closed in %s: %w%s", "m[1]")})
	commit("fix: h (#63)", map[string]string{"h2.go": fixed("not closed in %s, %w%s", "m[1]")})
	commit("fix: h (#64)", map[string]string{"h3.go": fixed("not closed in %s: %w%s", "m[2]")})
	// A name the fix then counts up (#66), or an if's init turned "=" to
	// set a result it shadowed (#67), changes what the line does and
	// still blames #65.
	commit("feat: k (#65)", map[string]string{
		"k1.go": "package a\n\nfunc count(xs []int) int {\n\tfor range xs {\n\t\tuse()\n\t}\n\treturn 0\n}\n",
		"k2.go": "package a\n\nfunc check() error {\n\tif err := run(); err != nil {\n\t\tlog(err)\n\t}\n\treturn nil\n}\n",
	})
	commit("fix: k (#66)", map[string]string{"k1.go": "package a\n\nfunc count(xs []int) int {\n\tfor range xs {\n\t\tuse()\n\t\tn++\n\t}\n\tn := 0\n\treturn n\n}\n"})
	commit("fix: k (#67)", map[string]string{"k2.go": "package a\n\nfunc check() (err error) {\n\tif err = run(); err != nil {\n\t\tlog(err)\n\t}\n\treturn nil\n}\n"})
	if got, err := readFixes(t.Context(), []pr{{Number: 62}, {Number: 63}, {Number: 64}, {Number: 66}, {Number: 67}}); err != nil || len(got) != 5 || len(got[0].wrote) != 0 ||
		!slices.Equal(got[1].wrote, []string{"(#61)"}) || !slices.Equal(got[2].wrote, []string{"(#61)"}) ||
		!slices.Equal(got[3].wrote, []string{"(#65)"}) || !slices.Equal(got[4].wrote, []string{"(#65)"}) {
		t.Fatalf("readFixes = %+v, %v, want #62 to blame no one, #63 and #64 #61, #66 and #67 #65", got, err)
	}
	// A fix that puts a step between a list and its return, by building it
	// in a new list first, and notes a new true beside what it assigns,
	// blames no one (sdlc's fix #979 marked the merged beads of #941's
	// stalled ones, #71 here). A new list never given back drops what the
	// old one held (#72), as does one given back only before the end (#74),
	// and a new value that is not a literal may change what is set (#73):
	// each still blames #70.
	g := func(decl, add, ret, where, set string) string {
		return "package a\n\nfunc owed(found, quiet []string) ([]string, string) {\n" + decl + "\tfor _, q := range quiet {\n\t\t" + add + "\n\t}\n" + ret + "}\n\nfunc at(brs []string) string {\n\t" + where + "\n\tfor _, br := range brs {\n\t\t" + set + "\n\t}\n\treturn where\n}\n"
	}
	plain := g("", "found = append(found, q)", "\treturn found, \"\"\n", `where := "none"`, "where = br")
	commit("feat: g (#70)", map[string]string{"g1.go": plain, "g2.go": plain, "g3.go": plain, "g4.go": plain})
	marked := "\tif err := mark(left); err != nil {\n\t\treturn found, \"unread\"\n\t}\n\treturn append(found, left...), \"\"\n"
	commit("fix: g (#71)", map[string]string{"g1.go": g("\tvar left []string\n", "left = append(left, q)", marked, `where, worked := "none", false`, "where, worked = br, true")})
	commit("fix: g (#72)", map[string]string{"g2.go": g("\tvar left []string\n", "left = append(left, q)", "\tmark(left)\n\treturn found, \"\"\n", `where := "none"`, "where = br")})
	commit("fix: g (#73)", map[string]string{"g3.go": g("", "found = append(found, q)", "\treturn found, \"\"\n", `where, n := "none", size(brs)`, "where, n = br, size(br)")})
	early := "\tif len(left) > 1 {\n\t\treturn append(found, left...), \"\"\n\t}\n\treturn found, \"\"\n"
	commit("fix: g (#74)", map[string]string{"g4.go": g("\tvar left []string\n", "left = append(left, q)", early, `where := "none"`, "where = br")})
	if got, err := readFixes(t.Context(), []pr{{Number: 71}, {Number: 72}, {Number: 73}, {Number: 74}}); err != nil || len(got) != 4 || !slices.Equal(got[3].wrote, []string{"(#70)"}) || len(got[0].wrote) != 0 ||
		!slices.Equal(got[1].wrote, []string{"(#70)"}) || !slices.Equal(got[2].wrote, []string{"(#70)"}) {
		t.Fatalf("readFixes = %+v, %v, want #71 to blame no one and #72, #73 and #74 #70", got, err)
	}
	// A fix that turns a call's place-held arguments into named fields,
	// each value kept, blames no one for the argument lines (sdlc's fix
	// #855 turned #809's "}, peer != \"\", func(wt, branch string) bool {"
	// into "unattended: peer != \"\"" and "t.occupied = func(…"): #401
	// blames only #399, who wrote the call's first line. One that changes a
	// value as it does so (#402) still blames #400.
	tidyCall := func(quiet string) string {
		return "package a\n\nfunc Clean(ctx context.Context, peer string, fetch bool) {\n\tgot := tidy(ctx, func(b string) bool {\n\t\treturn b != \"\"\n\t}, " + quiet + ", func(wt, branch string) bool {\n\t\treturn wt == branch\n\t}, fetch, func(b string) bool { return closed(ctx, b) })\n\tuse(got)\n}\n"
	}
	commit("feat: tidy (#399)", map[string]string{"t1.go": tidyCall("peer == \"x\""), "t2.go": tidyCall("peer == \"x\"")})
	commit("fix: tidy (#400)", map[string]string{"t1.go": tidyCall("peer != \"\""), "t2.go": tidyCall("peer != \"\"")})
	named := func(quiet string) string {
		return "package a\n\nfunc Clean(ctx context.Context, peer string, fetch bool) {\n\tt := &tidier{ctx: ctx, quiet: " + quiet + ", fetch: fetch}\n\tt.prs = func(b string) bool {\n\t\treturn b != \"\"\n\t}\n\tt.occupied = func(wt, branch string) bool {\n\t\treturn wt == branch\n\t}\n\tt.closed = func(b string) bool { return closed(ctx, b) }\n\tgot := t.tidy()\n\tuse(got)\n}\n"
	}
	commit("fix: tidy (#401)", map[string]string{"t1.go": named("peer != \"\"")})
	commit("fix: tidy (#402)", map[string]string{"t2.go": named("peer == \"\"")})
	// A fix that drops an argument from a call, and names the same value
	// in another function, still blames the line it dropped (#405 blames #404).
	commit("feat: run (#404)", map[string]string{"r.go": "package a\n\nfunc Run(ctx context.Context, fetch bool) {\n\tgot := run(ctx, func() {\n\t\tuse()\n\t}, fetch)\n\tuse(got)\n}\n"})
	commit("fix: run (#405)", map[string]string{"r.go": "package a\n\nfunc Run(ctx context.Context, fetch bool) {\n\tgot := run(ctx, func() {\n\t\tuse()\n\t})\n\tuse(got)\n}\n\nfunc other(fetch bool) {\n\tuse(opts{fetch: fetch})\n}\n"})
	if got, err := readFixes(t.Context(), []pr{{Number: 401}, {Number: 402}, {Number: 405}}); err != nil || len(got) != 3 || !slices.Equal(got[0].wrote, []string{"(#399)"}) || !slices.Equal(got[1].wrote, []string{"(#399)", "(#400)"}) || !slices.Equal(got[2].wrote, []string{"(#404)"}) {
		t.Fatalf("readFixes = %+v, %v, want #401 to blame #399 alone, #402 #399 and #400, and #405 #404", got, err)
	}
	// A part of a line the fix moves into a function it adds, which returns
	// that part with the call's arguments as its parameters, blames no one
	// (sdlc's fix #869 moved #867's -L range into padded); a part it
	// changes as it moves it still blames (#412 blames #410).
	pad := func(call, fn string) string {
		return "package a\n\nfunc L(lo, hi, last int) []string {\n\treturn append(args, \"-L\", " + call + ")\n}\n" + fn
	}
	commit("feat: pad (#410)", map[string]string{
		"p1.go": pad(`fmt.Sprintf("%d,%d", max(1, lo-pad), min(last, hi+pad))`, ""),
		"p2.go": pad(`fmt.Sprintf("%d,%d", max(1, lo-pad), min(last, hi+pad))`, ""),
	})
	commit("fix: pad (#411)", map[string]string{"p1.go": pad("padded(lo, hi, last)", "\nfunc padded(a, b, n int) string {\n\treturn fmt.Sprintf(\"%d,%d\", max(1, a-pad), min(n, b+pad))\n}\n")})
	commit("fix: pad (#412)", map[string]string{"p2.go": pad("spread(lo, hi, last)", "\nfunc spread(a, b, n int) string {\n\treturn fmt.Sprintf(\"%d,%d\", max(1, a-pad), min(n, b+pad+1))\n}\n")})
	// A function the fix only changes the func line of is not one it adds:
	// moving a part into it still blames (#414 blames #413 and #415).
	commit("feat: pad (#413)", map[string]string{"p3.go": pad(`fmt.Sprintf("%d,%d", max(1, lo-pad), min(last, hi+pad))`, "")})
	spaced := func(params string) string {
		return "package a\n\nfunc spaced(" + params + " int) string {\n\treturn fmt.Sprintf(\"%d,%d\", max(1, a-pad), min(n, b+pad))\n}\n"
	}
	commit("feat: pad (#415)", map[string]string{"p4.go": spaced("a, b")})
	commit("fix: pad (#414)", map[string]string{"p3.go": pad("spaced(lo, hi, last)", ""), "p4.go": spaced("a, b, n")})
	if got, err := readFixes(t.Context(), []pr{{Number: 411}, {Number: 412}, {Number: 414}}); err != nil || len(got) != 3 || len(got[0].wrote) != 0 || !slices.Equal(got[1].wrote, []string{"(#410)"}) || !slices.Equal(got[2].wrote, []string{"(#413)", "(#415)"}) {
		t.Fatalf("readFixes = %+v, %v, want #411 to blame no one, #412 to blame #410 and #414 #413 and #415", got, err)
	}
	// A moved part whose free name the old function declares blames: in
	// the new function that name is the package's (#417 blames #416).
	shadowed := func(call, fn string) string {
		return "package a\n\nconst pad = 2\n\nfunc L(lo int) int {\n\tpad := 5\n\treturn " + call + "\n}\n" + fn
	}
	commit("feat: pad (#416)", map[string]string{"p5.go": shadowed("lo - pad", "")})
	commit("fix: pad (#417)", map[string]string{"p5.go": shadowed("sub(lo)", "\nfunc sub(a int) int {\n\treturn a - pad\n}\n")})
	if got, err := readFixes(t.Context(), []pr{{Number: 417}}); err != nil || len(got) != 1 || !slices.Equal(got[0].wrote, []string{"(#416)"}) {
		t.Fatalf("readFixes = %+v, %v, want #417 to blame #416", got, err)
	}
	// A fix that adds a case by a const it declares blames no one for the
	// lines it widens to serve that case alone (mnemd's fix #1313 added
	// face-page-size): a condition widened by "|| code == codeNew"
	// (#601's), a message whose literal case name becomes the code the if
	// tests (#602's), and a call whose argument is first named, then added
	// to only under "if flag() == codeNew" (#603's). The same fix with a
	// new const for a value the code already had, a reworded message and an
	// add not under the new case still blames each (#605).
	rf := func(cond, msg, extra, ret string) string {
		return "package a\n\nconst codeOld = \"old\"\n\nconst codeOther = \"other\"\n\nfunc R(code, body string) string {\n\tif " + cond + " {\n\t\tsay(" + msg + ")\n\t}\n" + extra + "\treturn " + ret + "\n}\n"
	}
	msg := `"old: polish rewrites it, by rule old"`
	for _, c := range [][3]string{{"#601", "", "body"}, {"#602", msg, "body"}, {"#603", msg, "rewrite(body)"}} {
		f := rf("code == codeOld", c[1], "", c[2])
		commit("feat: r ("+c[0]+")", map[string]string{"rf1.go": f, "rf2.go": f})
	}
	widen := func(cond, msg, guard string) string {
		return rf(cond, msg, "\t// the history goes with it\n\ttext := body\n\tif "+guard+" {\n\t\ttext += history\n\t}\n", "rewrite(text)")
	}
	commit("fix: r (#604)", map[string]string{"rf1.go": strings.Replace(widen("code == codeOld || code == codeNew", `code + ": polish rewrites it, by rule " + code`, "flag() == codeNew"), "\n\nconst codeOther", "\n\nconst codeNew = \"face-new\"\n\nconst codeOther", 1)})
	commit("fix: r (#605)", map[string]string{"rf2.go": strings.Replace(widen("code == codeOld || code == codeAgain", `code + ": polish skips it, by rule " + code`, "body != \"\""), "\n\nconst codeOther", "\n\nconst codeAgain = \"other\"\n\nconst codeOther", 1)})
	if got, err := readFixes(t.Context(), []pr{{Number: 604}, {Number: 605}}); err != nil || len(got) != 2 || len(got[0].wrote) != 0 || !slices.Equal(got[1].wrote, []string{"(#601)", "(#602)", "(#603)"}) {
		t.Fatalf("readFixes = %+v, %v, want #604 to blame no one and #605 #601, #602 and #603", got, err)
	}
	fixes = append(fixes, fix{number: 5, at: day(1).AddDate(0, 0, 40), wrote: []string{"(#1)"}})
	by := func(login string) []say {
		s := say{}
		s.Author.Login = login
		return []say{s}
	}
	// The last 50 merged PRs (prs) hold only #4, which no one reviewed; cubic's
	// own last PRs, older, hold #1, whose escape counts on cubic's line.
	prs := []pr{{Number: 4, MergedAt: day(3)}}
	all := append(slices.Clone(prs),
		pr{Number: 2, MergedAt: day(2), Reviews: by("cubic-dev-ai")},
		pr{Number: 1, MergedAt: day(1), Reviews: by("cubic-dev-ai"), Body: "## Pre-push review\n\nsonnet, $0.10: 1 findings, 1 fixed, 0 declined\n"})
	for n := range 8 {
		all = append(all, pr{Number: 100 - n, MergedAt: day(1), Reviews: by("cubic-dev-ai")})
	}
	es := blamed(all, fixes)
	want := reviewerHead +
		"cubic via github-app, on 10 PRs (#93 to #2): 0 findings, 0 addressed, 0 declined, $40.00 for none addressed; escape ratio 0 addressed of 1, 1 escaped\n" +
		"pre-push via unrecorded, on 1 PRs: too few to judge\n"
	if got := addressed(lastReviewed(all, nil), all, nil, nil, es); got != want {
		t.Errorf("addressed =\n%s\nwant\n%s", got, want)
	}
	if got := noReviewer(prs, nil, es); got != "no reviewer: 0 escaped, on 1 PRs\n" {
		t.Errorf("noReviewer = %q", got)
	}
}
