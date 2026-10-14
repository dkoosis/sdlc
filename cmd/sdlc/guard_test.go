package main

import (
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
