package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// termVault is a vault whose project r has the term review, with an Avoid:
// line, and the term pace, with a Not: in its meaning and no Avoid: line.
func termVault(t *testing.T, r string) string {
	t.Helper()
	vault := t.TempDir()
	dir := filepath.Join(vault, "projects", "dk", r, "terms")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"review.md": "---\nkind: 'reference/term'\n---\n\n# review\n\nA reader who did not write a change judges it.\nIt reports findings.\n\nAvoid: quick look, cold glance, pace (say cold read)\n\nSee also [[cold read]].\n",
		"pace.md":   "# pace\n\nHow fast a bot reviews. Not: speed.\n",
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return vault
}

// The review's and the builder's prompts list each term on one line, its
// meaning then its Avoid: line; a Not: is meaning, not a refusal.
func TestTermsPrompt(t *testing.T) {
	got := termsPrompt(readTerms(termVault(t, "sdlc"), "sdlc"))
	for _, want := range []string{
		"- pace: How fast a bot reviews. Not: speed.\n",
		"- review: A reader who did not write a change judges it. It reports findings. Avoid: quick look, cold glance, pace (say cold read)\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the prompt lacks %q:\n%s", want, got)
		}
	}
	if !strings.Contains(buildPrompt(bead{ID: "e.7"}, "", got, ""), got) {
		t.Error("the builder's prompt lacks the terms")
	}
}

// A repo with no terms folder gives no terms, and so no prompt lines and
// no hits: it ships as before.
func TestNoTerms(t *testing.T) {
	ts := readTerms(termVault(t, "sdlc"), "other")
	if len(ts) != 0 || termsPrompt(ts) != "" {
		t.Errorf("got %v", ts)
	}
	if said, refused := (Ship{}).vocabulary("+++ b/a.go\n@@ -0,0 +1 @@\n+a quick look\n", nil, ts); said != "" || refused {
		t.Errorf("got %q %v", said, refused)
	}
	if readTerms("", "sdlc") != nil {
		t.Error("no vault gave terms")
	}
}

// Ship refuses an added Markdown line that holds an Avoid phrase, in any
// case and only whole, naming file, line, phrase and term; a removed line,
// a longer word, a code span, a fenced block, a code file or a phrase that
// is itself a term does not trip it, and --despite '<phrase>: <why>'
// passes it.
func TestShipVocabulary(t *testing.T) {
	ts := readTerms(termVault(t, "sdlc"), "sdlc")
	diff := "diff --git a/x.md b/x.md\n--- a/x.md\n+++ b/x.md\n@@ -3,0 +4,2 @@\n+fine\n+then a Quick Look runs\n" +
		"@@ -9 +11,5 @@\n-a quick look\n+the quick lookup\n+run `quick look` and set the pace\n+```\n+a quick look\n+```\n" +
		"+++ b/x.go\n@@ -0,0 +1 @@\n+quickLook := \"quick look\"\n" +
		"+++ b/y.md\n@@ -3 +3 @@\n-```\n+```sh\n@@ -40,0 +41 @@\n+a quick look\n"
	said, refused := (Ship{}).vocabulary(diff, nil, ts)
	if !refused || said != "x.md:5: \"quick look\": say review (say cold read)\n"+
		"y.md:41: \"quick look\": say review (say cold read)\n" {
		t.Errorf("got %q %v", said, refused)
	}
	said, refused = (Ship{Despite: []string{"quick look: it quotes the old name"}}).vocabulary(diff, nil, ts)
	if refused || !strings.Contains(said, "declined x.md:5") {
		t.Errorf("--despite: got %q %v", said, refused)
	}
	said, refused = (Ship{}).vocabulary("", errors.New("no origin/main"), ts)
	if refused || said != "vocabulary not checked: no origin/main; shipped unchecked\n" {
		t.Errorf("failed diff: got %q %v", said, refused)
	}
}
