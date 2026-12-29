package main

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alecthomas/kong"
)

// documentsReading is the North Star reading of the references in a repo's
// documents to a path, an sdlc command or flag, or a rule number that no
// longer exists (R96): a measure, ranked with the repo's others.
const documentsReading = "documents hold: dead references"

// documentsEvidence is where health writes the repo at dir's dead
// references, one a line.
func documentsEvidence(dir string) string {
	return filepath.Join(stateDir(), "health", "documents", filepath.Base(dir)+".txt")
}

// documentsOf is the repo at dir's documents, relative to it: README.md,
// SPEC.md, AGENTS.md, CLAUDE.md and REVIEWERS.md at its root, and every .md
// under spec/ and skills/, those that exist. A skill's references/exemplar.md
// and assets/ quote other repos' files on purpose, so they are not read. Dated reports elsewhere, such
// as docs/feedback, may name what has since gone, so they are not read.
func documentsOf(dir string) []string {
	var files []string
	for _, f := range []string{"README.md", "SPEC.md", "AGENTS.md", "CLAUDE.md", "REVIEWERS.md"} {
		if info, err := os.Stat(filepath.Join(dir, f)); err == nil && !info.IsDir() {
			files = append(files, f)
		}
	}
	for _, sub := range []string{"spec", "skills"} {
		_ = filepath.WalkDir(filepath.Join(dir, sub), func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil //nolint:nilerr // what cannot be walked holds no document to read
			}
			if d.IsDir() {
				if sub == "skills" && d.Name() == "assets" {
					return filepath.SkipDir
				}
				return nil
			}
			rel, _ := filepath.Rel(dir, path)
			exemplar := sub == "skills" && d.Name() == "exemplar.md" && filepath.Base(filepath.Dir(path)) == "references"
			if strings.HasSuffix(path, ".md") && !exemplar {
				files = append(files, rel)
			}
			return nil
		})
	}
	return files
}

// keepDocuments reads the repo at dir's documents for dead references and
// is its reading. Unless dry it writes the evidence file, by rename, and
// appends the reading's row to the ledger; a file it cannot write still
// leaves the row.
func (h Health) keepDocuments(dir string, start time.Time) ledgerReading {
	dead := deadReferences(dir)
	day := start.Format(time.DateOnly)
	value := strconv.Itoa(len(dead.found))
	if !h.DryRun {
		evidence := documentsEvidence(dir)
		_ = writeWhole(evidence, []byte(strings.Join(append(dead.found, dead.unread...), "\n")+"\n")) // the row is the reading; its evidence is a help
		_ = appendLedger([][]string{{day, realDir(dir), documentsReading, value, dirDown, day, "repo documents", evidence, ""}})
	}
	return ledgerReading{runDay(start), documentsReading, value, dirDown, day, "repo documents"}
}

// dead is what deadReferences found: each dead reference as
// "<file>:<line>: <reference>: <why>", and each file it could not read.
type dead struct{ found, unread []string }

var (
	// docSpan is a backtick span, docLink a Markdown link's target.
	docSpan = regexp.MustCompile("`([^`\n]+)`")
	docLink = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	// optionalFile is a file a document says only some repos hold: "in a
	// repo with `docs/voice.md`", which may break across lines.
	optionalFile = regexp.MustCompile("(?i)\\bin\\s+a\\s+repo\\s+with\\s+`([^`\n]+)`")
	// ruleRef is a rule number; ruleDef its definition in a SPEC.
	ruleRef = regexp.MustCompile(`\bR(\d+[a-z]?)\b`)
	ruleDef = regexp.MustCompile(`\*\*R(\d+[a-z]?)\.\*\*`)
	// otherSpec names a repo's SPEC: "sdlc SPEC R61", "mnemd's SPEC".
	otherSpec = regexp.MustCompile(`\b([A-Za-z0-9_-]+)(?:'s)? SPEC(?:[\s,;:)]|$)`)
	// sdlcCall is an sdlc command line in a span, from sdlc at the span's
	// start or after a shell joint up to the next joint, which it leaves
	// for the next command: in "mnemd --filer sdlc --clear" sdlc is an
	// argument, not the command.
	sdlcCall = regexp.MustCompile(`(?:^|[(;&|]\s*)(?:\./)?(?:bin/)?sdlc(\s[^;&|]*|$)`)
	cmdWord  = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	longFlag = regexp.MustCompile(`(?:^|\s)--([a-z][a-z0-9-]*)`)
	// scheme starts a URL; pathExt is a file extension a document names, so
	// a path ending in one is no Go symbol.
	scheme  = regexp.MustCompile(`^[a-z][a-z0-9+.-]*:`)
	pathExt = regexp.MustCompile(`\.(md|go|sh|py|js|ts|json|jsonl|toml|ya?ml|txt|tsv|csv|mod|sum|plist|html|css|sql|lock)$`)
	lineAt  = regexp.MustCompile(`:\d+(-\d+)?$`)
	// symbolName is a path's last element that is a package and an exported
	// name in it, with any members: llm.Client, review.Reviewer.Run.
	symbolName = regexp.MustCompile(`^\w+\.[A-Z]\w*(\.\w+)*(\(\))?$`)
)

// deadReferences reads the repo at dir's documents for references to a path,
// an sdlc command or flag, or a rule number that does not exist.
func deadReferences(dir string) dead {
	rules := rulesOf(dir)
	model := sdlcModel()
	var d dead
	for _, file := range documentsOf(dir) {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			d.unread = append(d.unread, fmt.Sprintf("%s: not read: %v", file, err))
			continue
		}
		lines := strings.Split(string(data), "\n")
		fenced := false
		for n, line := range lines { // a fenced example is blanked, so nothing in it is read
			fence := strings.HasPrefix(strings.TrimSpace(line), "```")
			if fence || fenced {
				lines[n] = ""
			}
			fenced = fenced != fence
		}
		optional := map[string]bool{}
		for _, m := range optionalFile.FindAllStringSubmatch(strings.Join(lines, "\n"), -1) {
			optional[m[1]] = true
		}
		for n, line := range lines {
			for _, why := range lineDead(dir, file, line, optional, rules, model) {
				d.found = append(d.found, fmt.Sprintf("%s:%d: %s", file, n+1, why))
			}
		}
	}
	return d
}

// lineDead is each dead reference on one line of file, as "<reference>: <why>".
// A span naming a path in optional, the files the document says only some
// repos hold, is none; a link to one is, as a link must lead somewhere.
func lineDead(dir, file, line string, optional, rules map[string]bool, model *kong.Node) []string {
	var found []string
	for _, m := range docSpan.FindAllStringSubmatch(line, -1) {
		text := m[1]
		if model != nil && sdlcCall.MatchString(text) {
			found = append(found, callDead(text, model)...)
			continue
		}
		if p, ok := pathRef(text); ok && !optional[p] && !goSymbol(p) && !docExists(dir, filepath.Dir(file), p) {
			found = append(found, "`"+text+"`: no such file")
		}
	}
	for _, m := range docLink.FindAllStringSubmatch(line, -1) {
		target, _, _ := strings.Cut(m[1], "#")
		if p, ok := pathRef(target); ok && !docExists(dir, filepath.Dir(file), p) {
			found = append(found, "`"+target+"`: no such file")
		}
	}
	if rules != nil && !namesOtherSpec(line, dir) {
		for _, m := range ruleRef.FindAllStringSubmatch(line, -1) {
			if !rules[m[1]] && !rules[m[1]+"a"] { // R59 names R59a, R59b and R59c
				found = append(found, "R"+m[1]+": no rule R"+m[1]+" in SPEC.md or spec/")
			}
		}
	}
	return found
}

// pathRef is text as a path a document names, with any :line suffix cut:
// relative, holding a slash, and no placeholder, glob, variable, home, URL
// scheme or Go package pattern (./...). A bare file name is none: it mostly
// names a file a program writes at runtime.
func pathRef(text string) (string, bool) {
	text = lineAt.ReplaceAllString(strings.TrimSpace(text), "")
	switch {
	case text == "", strings.HasSuffix(text, "/..."), strings.ContainsAny(text, "<>*$~ \t{}[]|\"'`"), scheme.MatchString(text),
		filepath.IsAbs(text), !strings.Contains(text, "/"):
		return "", false
	}
	return text, true
}

// goSymbol is whether p is a Go qualified symbol, such as internal/llm.Client,
// rather than a path: its last element is a package and an exported name, and
// ends in no extension a document names. A lower-case part after the dot, as in
// register.tsx, is a file's. Only a span is read for one, as a link's target is
// always a path.
func goSymbol(p string) bool {
	slash := strings.LastIndex(p, "/")
	return slash >= 0 && symbolName.MatchString(p[slash+1:]) && !pathExt.MatchString(p)
}

// docExists is whether p names a file or folder from the repo at dir's root
// or from the folder of it the document is in, from; a skill names its own
// files from its folder. A path whose first folder is in neither is taken
// for another place's path, not this repo's: origin/main, plugins/sdlc/x.md.
func docExists(dir, from, p string) bool {
	first, _, nested := strings.Cut(strings.TrimPrefix(p, "./"), "/")
	ours := !nested // ./missing.md is this repo's; a folder such as projects/ may be any place's
	for _, base := range []string{dir, filepath.Join(dir, from)} {
		if _, err := os.Stat(filepath.Join(base, p)); err == nil { //nolint:gosec // a stat only, of a path a document in dk's own repo names
			return true
		}
		if _, err := os.Stat(filepath.Join(base, first)); err == nil || first == ".." { //nolint:gosec // a stat only, as above
			ours = true
		}
	}
	return !ours
}

// namesOtherSpec is whether line names the SPEC of a repo other than the
// one at dir: a word before "SPEC" that names a repo beside it under the
// same root, as sdlc in "sdlc SPEC R61"; "per SPEC R13" names none.
func namesOtherSpec(line, dir string) bool {
	for _, m := range otherSpec.FindAllStringSubmatch(line, -1) {
		if m[1] == filepath.Base(dir) {
			continue
		}
		if found, _ := filepath.Glob(filepath.Join(filepath.Dir(filepath.Dir(dir)), "*", m[1], ".git")); len(found) > 0 {
			return true
		}
	}
	return false
}

// rulesOf is each rule number SPEC.md and spec/**/*.md in the repo at dir
// define, or nil when they define none, so no R-number is read.
func rulesOf(dir string) map[string]bool {
	files := []string{filepath.Join(dir, "SPEC.md")}
	_ = filepath.WalkDir(filepath.Join(dir, "spec"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".md") {
			files = append(files, path)
		}
		return nil
	})
	rules := map[string]bool{}
	for _, f := range files {
		data, _ := os.ReadFile(f)
		for _, m := range ruleDef.FindAllStringSubmatch(string(data), -1) {
			rules[m[1]] = true
		}
	}
	if len(rules) == 0 {
		return nil
	}
	return rules
}

// sdlcModel is the running binary's command model, nil when it cannot be
// built, so no command is read.
func sdlcModel() *kong.Node {
	k, _, err := newKong(&CLI{}, io.Discard, io.Discard)
	if err != nil {
		return nil
	}
	return k.Model.Node
}

// callDead is each dead sdlc command or flag in a backtick span: a word
// after sdlc that is no command, and a --flag neither the command, its
// subcommands nor the top level has.
func callDead(text string, model *kong.Node) []string {
	var found []string
	for _, m := range sdlcCall.FindAllStringSubmatch(text, -1) {
		args := strings.Fields(m[1])
		node, say := model, "sdlc"
		if len(args) > 0 && strings.HasPrefix(args[0], "-") {
			// a top-level flag first, as sdlc --vault ~/v health: the
			// command is the first word that names one
			for _, a := range args {
				if c := child(model, a); c != nil {
					node, say = c, "sdlc "+a
					break
				}
			}
		} else if len(args) > 0 {
			word := args[0]
			if !cmdWord.MatchString(word) {
				continue // a placeholder or a path, not a command
			}
			node = child(model, word)
			if node == nil {
				found = append(found, "`sdlc "+word+"`: sdlc has no "+word+" command")
				continue
			}
			say = "sdlc " + word
		}
		have := flagsOf(node, model)
		for _, f := range longFlag.FindAllStringSubmatch(m[1], -1) {
			if !have[f[1]] {
				found = append(found, "`"+say+" --"+f[1]+"`: "+say+" has no --"+f[1]+" flag")
			}
		}
	}
	return found
}

// child is model's command named word, by name or alias, or nil.
func child(model *kong.Node, word string) *kong.Node {
	for _, c := range model.Children {
		if c.Name == word || slices.Contains(c.Aliases, word) {
			return c
		}
	}
	return nil
}

// flagsOf is every long flag name node, its subcommands and the top level
// take.
func flagsOf(node, top *kong.Node) map[string]bool {
	have := map[string]bool{}
	var walk func(n *kong.Node)
	walk = func(n *kong.Node) {
		for _, f := range n.Flags {
			have[f.Name] = true
			for _, a := range f.Aliases {
				have[a] = true
			}
		}
		if n != top { // bare sdlc takes no command's flags
			for _, c := range n.Children {
				walk(c)
			}
		}
	}
	walk(node)
	for _, f := range top.Flags {
		have[f.Name] = true
	}
	have["help"] = true
	return have
}

// withTarget is rs without its lead: rows and without each row health
// keeps itself (documents, bloat) from a run that read no target reading
// for the repo: a repo with no target, or whose target failed, has only
// those rows from the run, which are not its North Star read (repoStar,
// dayLine).
func withTarget(rs []ledgerReading) []ledgerReading {
	rs = withoutLeads(rs)
	own := func(r ledgerReading) bool { return r.name == documentsReading || r.name == bloatReading }
	read := map[time.Time]bool{}
	for _, r := range rs {
		if !own(r) {
			read[r.run] = true
		}
	}
	return slices.DeleteFunc(rs, func(r ledgerReading) bool { return own(r) && !read[r.run] })
}
