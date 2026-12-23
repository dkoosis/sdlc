package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// term is one of the project's words, read from its nug in the vault's
// terms folder (sdlc-egey.5): the word, its meaning, the phrases its
// Avoid: line refuses, and that line's closing note in parentheses.
type term struct {
	word, meaning, note string
	avoid               []string
}

// String is t as a prompt lists it, on one line: '<word>: <meaning>.
// Avoid: …'.
func (t term) String() string {
	s := t.word + ": " + strings.TrimSuffix(t.meaning, ".") + "."
	if len(t.avoid) > 0 {
		s += " Avoid: " + strings.Join(t.avoid, ", ")
		if t.note != "" {
			s += " (" + t.note + ")"
		}
	}
	return s
}

// readTerms is each term nug in <vault>/projects/dk/<repo>/terms: its
// heading, the first paragraph after it as its meaning, and its Avoid:
// line. A 'Not:' in the meaning is meaning, not a refusal. No vault or no
// folder gives none.
func readTerms(vault, repo string) []term {
	if vault == "" || repo == "" {
		return nil
	}
	paths, _ := filepath.Glob(filepath.Join(vault, "projects", "dk", repo, "terms", "*.md"))
	var ts []term
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var t term
		var para []string
		for line := range strings.Lines(string(b)) {
			line = strings.TrimSpace(line)
			switch {
			case t.word == "":
				if w, ok := strings.CutPrefix(line, "# "); ok {
					t.word = strings.TrimSpace(w)
				}
			case strings.HasPrefix(line, "Avoid:"):
				t.avoid, t.note = avoidPhrases(strings.TrimPrefix(line, "Avoid:"))
			case t.meaning == "" && t.avoid == nil && line != "":
				para = append(para, line)
			case t.meaning == "" && len(para) > 0:
				t.meaning = strings.Join(para, " ")
			}
		}
		if t.meaning == "" {
			t.meaning = strings.Join(para, " ")
		}
		if t.word != "" {
			ts = append(ts, t)
		}
	}
	return ts
}

// avoidPhrases splits an Avoid: line's text into its phrases and the note
// in parentheses that closes it, if one does.
func avoidPhrases(s string) (phrases []string, note string) {
	s = strings.TrimSpace(s)
	if strings.HasSuffix(s, ")") {
		if i := strings.LastIndex(s, "("); i >= 0 {
			s, note = strings.TrimSpace(s[:i]), s[i+1:len(s)-1]
		}
	}
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			phrases = append(phrases, p)
		}
	}
	return phrases, note
}

// projectTerms is the terms of this checkout's project, named for the
// folder of its main checkout, so a worktree reads the same ones.
func projectTerms(ctx context.Context, vault string) []term {
	common, err := commonDir(ctx)
	if err != nil {
		return nil
	}
	return readTerms(vault, filepath.Base(filepath.Dir(common)))
}

// termsPrompt is the lines a prompt gives the project's terms in, one
// term a line; "" when it has none.
func termsPrompt(ts []term) string {
	if len(ts) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("The project's terms, one a line; use each in its sense, and none of the phrases it avoids:\n")
	for _, t := range ts {
		b.WriteString("- " + t.String() + "\n")
	}
	return b.String()
}

// hit is an Avoid phrase on a line the branch adds.
type hit struct {
	path   string
	line   int
	phrase string
	term   term
}

func (h hit) String() string {
	say := "say " + h.term.word
	if h.term.note != "" {
		say += " (" + h.term.note + ")"
	}
	return fmt.Sprintf("%s:%d: %q: %s", h.path, h.line, h.phrase, say)
}

// codeSpan is a Markdown code span, which names code, not a term.
var codeSpan = regexp.MustCompile("`[^`]*`")

// avoided is each Avoid phrase of ts on a line diff adds to a Markdown
// file, matched whole and in any case, outside code spans and fenced
// blocks. Code is out: its words come from the language and its APIs, and
// the review's prompt holds the terms for it. A phrase that is itself a
// term's word is out too, since it names that term. diff is git diff
// -U0's output, so fence state lasts one hunk: a fence opened on an
// unchanged line is not seen, and one changed alone hides nothing past it.
func avoided(diff string, ts []term) []hit {
	type pat struct {
		re     *regexp.Regexp
		phrase string
		term   term
	}
	var pats []pat
	for _, t := range ts {
		for _, p := range t.avoid {
			if slices.ContainsFunc(ts, func(u term) bool { return strings.EqualFold(u.word, p) }) {
				continue
			}
			// A phrase that is not UTF-8 makes no pattern, and no text holds it.
			if re, err := regexp.Compile(`(?i)(^|\W)` + regexp.QuoteMeta(p) + `($|\W)`); err == nil {
				pats = append(pats, pat{re, p, t})
			}
		}
	}
	if len(pats) == 0 {
		return nil
	}
	var hits []hit
	hunk, fenced := 0, false
	for d := range diffLines(diff) {
		if d.hunk != hunk {
			hunk, fenced = d.hunk, false
		}
		switch {
		case d.sign != '+':
		case strings.HasPrefix(strings.TrimSpace(d.text), "```"):
			fenced = !fenced
		case strings.HasSuffix(d.newPath, ".md") && !fenced:
			text := codeSpan.ReplaceAllString(d.text, " ")
			for _, p := range pats {
				if p.re.MatchString(text) {
					hits = append(hits, hit{d.newPath, d.new, p.phrase, p.term})
				}
			}
		}
	}
	return hits
}

// checkWords refuses the ship when a line the branch adds to origin/main
// holds a phrase the project's terms avoid (vocabulary).
func (s Ship) checkWords(ctx context.Context, out io.Writer) error {
	ts := projectTerms(ctx, s.vault)
	if len(ts) == 0 {
		return nil
	}
	diff, err := command(ctx, "git", "diff", "-U0", "--no-color", "--no-ext-diff", "origin/main...HEAD")
	said, refused := s.vocabulary(diff, err, ts)
	if err := write(out, said); err != nil {
		return err
	}
	if refused {
		return errors.New("not shipped: an added line holds a phrase the project's terms avoid: say the term, or ship again with --despite '<phrase>: <why it stands>'")
	}
	return nil
}

// vocabulary is what ship says of the Avoid phrases on the lines the
// branch adds to origin/main: each hit, and whether one that no --despite
// '<phrase>: <why>' declines refuses the push. Lines in the vault are not
// in the diff, so a term's own nug never trips it. A diff that failed
// (err) refuses nothing, and what it says so.
func (s Ship) vocabulary(diff string, err error, ts []term) (said string, refused bool) {
	if err != nil {
		return "vocabulary not checked: " + err.Error() + "; shipped unchecked\n", false
	}
	var b strings.Builder
	for _, h := range avoided(diff, ts) {
		if why, ok := s.declined(h.phrase); ok {
			fmt.Fprintf(&b, "declined %s: %s\n", h, why)
			continue
		}
		refused = true
		fmt.Fprintf(&b, "%s\n", h)
	}
	return b.String(), refused
}
