package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The guard refuses a call that would print a secrets file and lets a
// name-only query through.
func TestGuard(t *testing.T) {
	for call, deny := range map[string]bool{
		`{"tool_name":"Read","tool_input":{"file_path":"/repo/.env"}}`:                       true,
		`{"tool_name":"Bash","tool_input":{"command":"cat .env | head"}}`:                    true,
		`{"tool_name":"Bash","tool_input":{"command":"rg -c OPENAI_API_KEY .env"}}`:          false,
		`{"tool_name":"Bash","tool_input":{"command":"rg -c KEY .env; cat .env"}}`:           true,
		`{"tool_name":"Read","tool_input":{"file_path":"/repo/.env.example"}}`:               false,
		`{"tool_name":"Bash","tool_input":{"command":"echo x | jq .key"}}`:                   false,
		`{"tool_name":"Read","tool_input":{"file_path":"/repo/server.pem"}}`:                 true,
		`{"tool_name":"Read","tool_input":{"file_path":"id.key"}}`:                           true,
		`{"tool_name":"Bash","tool_input":{"command":"cat ~/.codex/auth.json"}}`:             true,
		`{"tool_name":"Read","tool_input":{"file_path":"/Users/a/.codex/auth.json"}}`:        true,
		`{"tool_name":"Read","tool_input":{"file_path":"/repo/auth.json"}}`:                  false,
		`{"tool_name":"Grep","tool_input":{"path":".env","output_mode":"content"}}`:          true,
		`{"cwd":"../..","tool_name":"Bash","tool_input":{"command":"cd x && gh pr create"}}`: true,
		`{"cwd":"/","tool_name":"Bash","tool_input":{"command":"gh pr create"}}`:             false,
	} {
		var out strings.Builder
		if err := (Guard{}).run(strings.NewReader(call), &out); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(out.String(), `"deny"`); got != deny {
			t.Errorf("%s: denied %v, want %v", call, got, deny)
		}
	}
}

// The guard refuses a branch switch aimed at a repo's main checkout, by
// the cwd, cd X && or git -C X, and allows it in a worktree or onto main.
func TestGuardBranchSwitch(t *testing.T) {
	root := t.TempDir()
	main, tree := filepath.Join(root, "main"), filepath.Join(root, "tree")
	for _, dir := range []string{filepath.Join(main, ".git"), tree} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(tree, ".git"), []byte("gitdir: x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(main, "a.go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	shapes := []string{
		"git checkout feat",
		"git checkout -b feat",
		"git switch feat",
		"git switch -c feat",
		"cd DIR && git checkout -b feat",
		"git -C DIR switch feat",
		"git switch -",
	}
	call := func(cwd, cmd string) bool {
		in, _ := json.Marshal(map[string]any{"cwd": cwd, "tool_name": "Bash", "tool_input": map[string]string{"command": cmd}})
		var out strings.Builder
		if err := (Guard{}).run(strings.NewReader(string(in)), &out); err != nil {
			t.Fatal(err)
		}
		return strings.Contains(out.String(), `"deny"`)
	}
	for _, shape := range shapes {
		for dir, deny := range map[string]bool{main: true, tree: false} {
			cwd := dir
			if strings.Contains(shape, "DIR") {
				cwd = root
			}
			cmd := strings.ReplaceAll(shape, "DIR", dir)
			if got := call(cwd, cmd); got != deny {
				t.Errorf("%s in %s: denied %v, want %v", cmd, cwd, got, deny)
			}
		}
	}
	for _, cmd := range []string{"git checkout main", "git switch main", "git checkout -- a.go", "git checkout a.go", "git checkout HEAD -- a.go", "git status"} {
		if call(main, cmd) {
			t.Errorf("%s in the main checkout: denied, want allowed", cmd)
		}
	}
}
