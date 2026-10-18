package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Review has a Claude that wrote none of the branch read its diff against
// Base, as skills/review tells it, and prints the defects it finds, one a
// line (sdlc-c6t.2). It posts nothing; its exit status is what an agent, or
// ship, acts on: 1 for a P1 or P2, 2 when there is no review to read.
type Review struct {
	Base string `default:"main" help:"The branch the diff is taken against."`
}

// reviewWait is the longest a review may run before it is stopped.
var reviewWait = 10 * time.Minute

// reviewModels is the model that reads a diff at each rating (sdlc-c6t); a
// diff rated none gets no review.
var reviewModels = map[string]string{"low": "haiku", "medium": "sonnet", "high": "opus"}

// reviewTools is all the reviewer may run: reads, and the commands its
// skill names that write nothing. Any other call is refused (dontAsk).
const reviewTools = "Read,Grep,Glob,Bash(git diff *),Bash(git log *),Bash(git show *),Bash(gh pr diff *),Bash(bd show *)," +
	"Bash(snipe impact *),Bash(snipe callers *),Bash(snipe tests *),Bash(snipe pack *)"

// finding is one defect the reviewer reports, one JSON object a line, as
// skills/review/SKILL.md fixes it; the line {"findings":0} says it found none.
type finding struct {
	Path     string `json:"path"`
	Line     int    `json:"line"`
	Severity string `json:"severity"`
	Title    string `json:"title"`
	Body     string `json:"body"`
}

// blocks is whether f stops a push: a P1 or a P2.
func (f finding) blocks() bool { return f.Severity == "P1" || f.Severity == "P2" }

// run prints each finding, then the review's model, time and cost, and
// returns the exit status: 1 when a finding blocks, 2 when there is no
// review to read, and why.
func (r Review) run(ctx context.Context, out io.Writer) int {
	fs, last, err := r.review(ctx)
	if err != nil {
		_ = write(out, "not reviewed: "+err.Error()+"\n")
		return 2
	}
	code := 0
	var b strings.Builder
	for _, f := range fs {
		fmt.Fprintf(&b, "%s %s:%d %s\n", f.Severity, f.Path, f.Line, f.Title)
		if f.blocks() {
			code = 1
		}
	}
	if write(out, b.String()+last+"\n") != nil {
		return 2
	}
	return code
}

// review runs the reviewer on the diff of HEAD against r.Base, on the
// model the diff's rating names, and returns its findings and its closing
// line, as the sweep closes a builder's. A diff rated none is not read.
func (r Review) review(ctx context.Context) ([]finding, string, error) {
	base, err := command(ctx, "git", "merge-base", r.Base, "HEAD")
	if err != nil {
		return nil, "", fmt.Errorf("HEAD and %s have no merge base: %w", r.Base, err)
	}
	p, err := branchPR(ctx, base)
	if err != nil {
		return nil, "", err
	}
	level, _ := rate(p)
	model := reviewModels[level]
	if model == "" {
		return nil, "rated none: no review", nil
	}
	exe, _ := os.Executable()
	exe, _ = filepath.EvalSymlinks(exe)
	skill := filepath.Join(filepath.Dir(filepath.Dir(exe)), "skills", "review") // exe is <root>/.bin/sdlc
	text, err := os.ReadFile(filepath.Join(skill, "SKILL.md"))
	if err != nil {
		return nil, "", fmt.Errorf("no review skill: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, reviewWait)
	defer cancel()
	settings, err := sdlcOnly(ctx)
	if err != nil {
		return nil, "", err
	}
	argv := []string{"claude", "-p", "--permission-mode", "dontAsk", "--tools", "Read,Grep,Glob,Bash", "--allowedTools", reviewTools,
		"--add-dir", skill, "--output-format", "stream-json", "--verbose", "--strict-mcp-config", "--settings", settings, "--model", model}
	prompt := string(text) + "\nThis skill's folder is " + skill + ". The base is " + r.Base + ".\n"
	branch, _ := command(ctx, "git", "branch", "--show-current")
	log := filepath.Join(filepath.Dir(benchFile()), "review", strings.ReplaceAll(cmp.Or(branch, "HEAD"), "/", "-")+".log")
	_ = os.MkdirAll(filepath.Dir(log), 0o755) // Create says why if it failed
	f, err := os.Create(log)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = f.Close() }()
	took, result, _, err := headless(ctx, argv, prompt, f, io.Discard)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return nil, "", fmt.Errorf("stopped at the time limit (%s), see %s", reviewWait, log)
	case err != nil:
		return nil, "", fmt.Errorf("claude failed (%w), see %s", err, log)
	}
	fs, ok := findings(result)
	if !ok {
		return nil, "", errors.New("claude printed no findings to read, see " + log)
	}
	return fs, fmt.Sprintf("%s: %d findings%s", model, len(fs), took), nil
}

// branchPR is the diff of HEAD against base as rate reads a PR: the files
// it changes, snipe's score and the rules it changes.
func branchPR(ctx context.Context, base string) (pr, error) {
	stat, err := command(ctx, "git", "diff", "--numstat", "--no-renames", base, "HEAD")
	if err != nil {
		return pr{}, err
	}
	var p pr
	for line := range strings.Lines(stat) {
		f := strings.SplitN(strings.TrimSuffix(line, "\n"), "\t", 3)
		if len(f) == 3 {
			add, _ := strconv.Atoi(f[0]) // a binary file's "-" counts 0
			del, _ := strconv.Atoi(f[1])
			p.Files = append(p.Files, file{Path: f[2], Additions: add, Deletions: del})
		}
	}
	p.Score, p.Unscored = score(ctx, base, "HEAD")
	p.Rules = rules(ctx, base, "HEAD")
	return p, nil
}

// findings reads the reviewer's answer: a finding on each line that holds
// a JSON object, or the line {"findings":0}. Other lines are not read. It
// is not ok when no line says either, or a line that holds an object is
// not one of the two: a finding that does not parse may be a P1.
func findings(answer string) (fs []finding, ok bool) {
	for line := range strings.Lines(answer) {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var f struct {
			finding
			Findings *int `json:"findings"`
		}
		switch err := json.Unmarshal([]byte(line), &f); {
		case err != nil:
			return nil, false
		case f.Findings != nil && *f.Findings == 0 && f.Path == "":
			ok = true
		case f.Path == "" || f.Title == "" || f.Severity != "P1" && f.Severity != "P2" && f.Severity != "P3":
			return nil, false
		default:
			fs, ok = append(fs, f.finding), true
		}
	}
	return fs, ok
}
