package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Guard is the PreToolUse hook: it refuses a tool call that would print a
// secrets file, because a printed secret cannot be undone, and, where bd
// tracks the work, one that opens a PR past sdlc ship, which checks its shape.
// It also refuses a branch switch in a repo's main checkout, whose HEAD every
// session shares; a worktree has its own.
type Guard struct{}

var (
	opensPR  = regexp.MustCompile(`(?m)(^|[;&|(])\s*gh\s+pr\s+create\b`)
	shellSep = regexp.MustCompile(`&&|\|\||[;|&\n]`)
	redirect = regexp.MustCompile(`&?\d*[<>]+&?\s*[^\s;&|]+`)
	// waitLoop captures a loop up to its done; selfMatch is a
	// pgrep -f in it whose pattern does not open with a bracket.
	waitLoop  = regexp.MustCompile(`(?s)\b(?:until|while|for)\b(.*?)\bdone\b`)
	doKeyword = regexp.MustCompile(`[;\n]\s*do\b`)
	loopEnd   = regexp.MustCompile(`\b(?:break|exit|return)\b`)
	selfMatch = regexp.MustCompile(`\bpgrep\s+(?:-\S+\s+)*?-[A-Za-z]*f[A-Za-z]*\s+["']?[^\[\s"']`)
)

func (Guard) run(in io.Reader, out io.Writer) error {
	var call struct {
		Tool  string `json:"tool_name"`
		Cwd   string `json:"cwd"`
		Input struct {
			Path    string `json:"file_path"`
			Command string `json:"command"`
			Search  string `json:"path"`
			Mode    string `json:"output_mode"`
		} `json:"tool_input"`
	}
	if err := json.NewDecoder(in).Decode(&call); err != nil {
		return fmt.Errorf("guard: read the tool call: %w", err)
	}
	var file string
	switch call.Tool {
	case "Read":
		file = secretIn([]string{call.Input.Path})
	case "Grep":
		if call.Input.Mode == "content" {
			file = secretIn([]string{call.Input.Search})
		}
	case toolBash:
		file = secretCommand(call.Input.Command)
	}
	shared := ""
	if call.Tool == "Bash" {
		shared = switchesMain(call.Cwd, call.Input.Command)
	}
	reason := file + " is a secrets file, and a printed secret cannot be undone. Ask only whether a name is set: rg -c NAME " + file
	switch {
	case call.Tool == toolBash && pgrepLoop(call.Input.Command):
		reason = "A loop on pgrep -f matches its own command line (bash -c holds the pattern) and never ends. Run the command with Bash run_in_background: true (the harness re-invokes you when it exits), or use Monitor for state the harness can't see."
	case shared != "":
		reason = shared + " is a main checkout, and every session shares its HEAD. Switch branches in a worktree: git worktree add .claude/worktrees/<branch> <branch>"
	case call.Tool == "Bash" && opensPR.MatchString(call.Input.Command) && exists(filepath.Join(call.Cwd, ".beads")):
		reason = "gh pr create skips the check of the PR's shape. Write the body and open the PR with /sdlc:ship, body on stdin: sdlc ship --closes <bead id, or none> --title \"<subject>\""
	case file == "":
		return nil
	}
	return json.NewEncoder(out).Encode(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": reason}})
}

// pgrepLoop is whether a shell command has an until or while loop whose
// condition, or body that ends by break, exit or return, runs pgrep -f, unless the pattern opens with a bracket, which
// keeps the pattern from matching the shell that holds it.
func pgrepLoop(cmd string) bool {
	for _, m := range waitLoop.FindAllStringSubmatch(cmd, -1) {
		if !selfMatch.MatchString(m[1]) {
			continue
		}
		cond := doKeyword.Split(m[1], 2)[0]
		if selfMatch.MatchString(cond) || loopEnd.MatchString(m[1]) {
			return true
		}
	}
	return false
}

// secretCommand is the secrets file a shell command names, "" when it
// names none or only counts a name in it (rg -c, grep -c, or -q).
func secretCommand(cmd string) string {
	words := strings.FieldsFunc(cmd, func(r rune) bool { return strings.ContainsRune(" \t\n'\"|;&<>()`$=", r) })
	file := secretIn(words)
	if file == "" {
		return file
	}
	counts := slices.ContainsFunc(words[1:], func(w string) bool { return w == "-c" || w == "-q" })
	alone := !strings.ContainsAny(cmd, "|;&<>`$")
	if (words[0] == "rg" || words[0] == "grep") && counts && alone {
		return ""
	}
	return file
}

// secretIn is the first path that names a secrets file: .env and its
// variants (not the examples), .envrc, keys, and the Codex CLI's auth.json.
// A key file has a name before its suffix: the bare suffix is how jq names
// a field.
func secretIn(paths []string) string {
	for _, p := range paths {
		b := filepath.Base(p)
		switch {
		case strings.HasSuffix(b, ".example"), strings.HasSuffix(b, ".sample"), strings.HasSuffix(b, ".template"), b == ".pem", b == ".key":
		case b == ".env", b == ".envrc", strings.HasPrefix(b, ".env."), b == "auth.json" && filepath.Base(filepath.Dir(p)) == ".codex",
			strings.HasSuffix(b, ".pem"), strings.HasSuffix(b, ".key"):
			return p
		}
	}
	return ""
}

// switchesMain is the main checkout a shell command switches off main, by
// git checkout or git switch run in cwd, after cd X (in a subshell too), or
// with git -C X; "" when it switches none. git checkout restores files when
// it has --, -p or --patch, two names, or one name that is no commit or remote
// branch.
func switchesMain(cwd, cmd string) string {
	dir := cwd
	for _, seg := range shellSep.Split(redirect.ReplaceAllString(cmd, " "), -1) {
		words := strings.Fields(strings.NewReplacer("(", " ", ")", " ", `"`, "", "'", "").Replace(seg))
		if len(words) == 2 && words[0] == "cd" {
			dir = within(dir, words[1])
			continue
		}
		if len(words) < 2 || words[0] != "git" {
			continue
		}
		at, args := dir, words[1:]
		for len(args) > 1 && strings.HasPrefix(args[0], "-") {
			switch args[0] {
			case "-C":
				at, args = within(at, args[1]), args[2:]
			case "-c":
				args = args[2:]
			default:
				args = args[1:]
			}
		}
		if len(args) < 2 || args[0] != "checkout" && args[0] != "switch" {
			continue
		}
		if i := slices.Index(args, "--"); args[0] == "checkout" && i >= 0 && i < len(args)-1 {
			continue
		}
		if args[0] == "checkout" && (slices.Contains(args, "-p") || slices.Contains(args, "--patch")) {
			continue
		}
		target, names, made := "", 0, false
		for i, a := range args[1:] {
			if strings.HasPrefix(a, "#") {
				break
			}
			if a == "-b" || a == "-B" || a == "-c" || a == "-C" || a == "--orphan" {
				if i+2 < len(args) {
					target, made = args[i+2], true
				}
				break
			}
			if a == "-" || !strings.HasPrefix(a, "-") {
				if target == "" {
					target = a
				}
				names++
			}
		}
		if slices.Contains(args, "--detach") || args[0] == "switch" && slices.Contains(args, "-d") {
			if root := mainCheckout(at); root != "" {
				return root
			}
			continue
		}
		if target == "" {
			continue
		}
		root := mainCheckout(at)
		if root == "" || target == defaultBranch(root) {
			continue
		}
		if args[0] == "checkout" && !made && target != "-" && (names > 1 || !namesRef(at, target)) {
			continue
		}
		return root
	}
	return ""
}

// namesRef is whether name, in the repo at dir, is a commit or a branch
// git checkout would make from a remote's.
func namesRef(dir, name string) bool {
	if exec.CommandContext(context.Background(), "git", "-C", dir, "rev-parse", "--verify", "--quiet", name+"^{commit}").Run() == nil {
		return true
	}
	out, _ := exec.CommandContext(context.Background(), "git", "-C", dir, "for-each-ref", "--format=%(refname)", "refs/remotes/*/"+name).Output()
	return len(out) > 0
}

// defaultBranch is the branch origin's HEAD names in the repo at dir, or
// main when origin names none.
func defaultBranch(dir string) string {
	out, err := exec.CommandContext(context.Background(), "git", "-C", dir, "symbolic-ref", "--short", "refs/remotes/origin/HEAD").Output()
	if err != nil {
		return branchMain
	}
	return strings.TrimPrefix(strings.TrimSpace(string(out)), "origin/")
}

// within is path p seen from dir; a leading ~ is the home directory.
func within(dir, p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, p[1:])
	}
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(dir, p)
}

// mainCheckout is the repo root above dir when it is a main checkout; "" in a
// linked worktree, whose .git file points into a .git/worktrees/ directory. A
// main checkout made with --separate-git-dir has a .git file too.
func mainCheckout(dir string) string {
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		if b, err := os.ReadFile(filepath.Join(d, ".git")); err == nil {
			if strings.Contains(string(b), "/worktrees/") {
				return ""
			}
			return d
		} else if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d
		}
		if d == filepath.Dir(d) {
			return ""
		}
	}
}

const toolBash = "Bash"
