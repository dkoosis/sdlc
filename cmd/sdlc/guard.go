package main

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
)

// Guard is the PreToolUse hook: it refuses a tool call that would print a
// secrets file, because a printed secret cannot be undone.
type Guard struct{}

func (Guard) run(in io.Reader, out io.Writer) error {
	var call struct {
		Tool  string `json:"tool_name"`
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
	if file == "" {
		return nil
	}
	var h struct {
		Specific struct {
			Event    string `json:"hookEventName"`
			Decision string `json:"permissionDecision"`
			Reason   string `json:"permissionDecisionReason"`
		} `json:"hookSpecificOutput"`
	}
	h.Specific.Event = "PreToolUse"
	h.Specific.Decision = "deny"
	h.Specific.Reason = file + " is a secrets file, and a printed secret cannot be undone. Ask only whether a name is set: rg -c NAME " + file
	b, err := json.Marshal(h)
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
// variants (not the examples), .envrc, and keys.
func secretIn(paths []string) string {
	for _, p := range paths {
		b := filepath.Base(p)
		switch {
		case strings.HasSuffix(b, ".example"), strings.HasSuffix(b, ".sample"), strings.HasSuffix(b, ".template"):
		case b == ".env", b == ".envrc", strings.HasPrefix(b, ".env."),
			strings.HasSuffix(b, ".pem"), strings.HasSuffix(b, ".key"):
			return p
		}
	}
	return ""
}
