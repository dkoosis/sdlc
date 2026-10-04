package main

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Guard is the PreToolUse hook: it refuses a tool call that would print a
// secrets file, because a printed secret cannot be undone, and, where bd
// tracks the work, one that opens a PR past sdlc ship, which checks its shape.
type Guard struct{}

var opensPR = regexp.MustCompile(`(?m)(^|[;&|(])\s*gh\s+pr\s+create\b`)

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
	case "Bash":
		file = secretCommand(call.Input.Command)
	}
	reason := file + " is a secrets file, and a printed secret cannot be undone. Ask only whether a name is set: rg -c NAME " + file
	switch {
	case call.Tool == "Bash" && opensPR.MatchString(call.Input.Command) && exists(filepath.Join(call.Cwd, ".beads")):
		reason = "gh pr create skips the check of the PR's shape. Write the body with /sdlc:pr and open the PR with sdlc ship, body on stdin: sdlc ship --closes <bead id, or none> --title \"<subject>\""
	case file == "":
		return nil
	}
	b, err := json.Marshal(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": reason}})
	if err != nil {
		return fmt.Errorf("guard json: %w", err)
	}
	return write(out, string(b)+"\n")
}

// secretCommand is the secrets file a shell command names, "" when it
// names none or only counts a name in it (rg -c, grep -c, or -q).
func secretCommand(cmd string) string {
	words := strings.FieldsFunc(cmd, func(r rune) bool { return strings.ContainsRune(" \t\n'\"|;&<>()`$=", r) })
	file := secretIn(words)
	if file == "" || len(words) == 0 {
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
// variants (not the examples), .envrc, and keys. A key file has a name
// before its suffix: the bare suffix is how jq names a field.
func secretIn(paths []string) string {
	for _, p := range paths {
		b := filepath.Base(p)
		switch {
		case strings.HasSuffix(b, ".example"), strings.HasSuffix(b, ".sample"), strings.HasSuffix(b, ".template"), b == ".pem", b == ".key":
		case b == ".env", b == ".envrc", strings.HasPrefix(b, ".env."),
			strings.HasSuffix(b, ".pem"), strings.HasSuffix(b, ".key"):
			return p
		}
	}
	return ""
}
