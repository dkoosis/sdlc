package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The guard refuses a call that would print a secrets file and lets a
// name-only query through.
func TestGuard(t *testing.T) {
	for call, deny := range map[string]bool{
		`{"tool_name":"Read","tool_input":{"file_path":"/repo/.env"}}`:                                                                           true,
		`{"tool_name":"Bash","tool_input":{"command":"cat .env | head"}}`:                                                                        true,
		`{"tool_name":"Bash","tool_input":{"command":"rg -c OPENAI_API_KEY .env"}}`:                                                              false,
		`{"tool_name":"Bash","tool_input":{"command":"rg -c KEY .env; cat .env"}}`:                                                               true,
		`{"tool_name":"Read","tool_input":{"file_path":"/repo/.env.example"}}`:                                                                   false,
		`{"tool_name":"Bash","tool_input":{"command":"echo x | jq .key"}}`:                                                                       false,
		`{"tool_name":"Read","tool_input":{"file_path":"/repo/server.pem"}}`:                                                                     true,
		`{"tool_name":"Read","tool_input":{"file_path":"id.key"}}`:                                                                               true,
		`{"tool_name":"Bash","tool_input":{"command":"cat ~/.codex/auth.json"}}`:                                                                 true,
		`{"tool_name":"Read","tool_input":{"file_path":"/Users/a/.codex/auth.json"}}`:                                                            true,
		`{"tool_name":"Read","tool_input":{"file_path":"/repo/auth.json"}}`:                                                                      false,
		`{"tool_name":"Grep","tool_input":{"path":".env","output_mode":"content"}}`:                                                              true,
		`{"cwd":"../..","tool_name":"Bash","tool_input":{"command":"cd x && gh pr create"}}`:                                                     true,
		`{"cwd":"/","tool_name":"Bash","tool_input":{"command":"gh pr create"}}`:                                                                 false,
		`{"tool_name":"Bash","tool_input":{"command":"until ! pgrep -f \"sdlc ship --commit /tmp/x\" >/dev/null; do sleep 10; done; tail log"}}`: true,
		`{"tool_name":"Bash","tool_input":{"command":"while pgrep -f 'sdlc ship' > /dev/null\ndo sleep 5\ndone"}}`:                               true,
		`{"tool_name":"Bash","tool_input":{"command":"pgrep -f x"}}`:                                                                             false,
		`{"tool_name":"Bash","tool_input":{"command":"until ! pgrep -f \"[s]dlc ship\"; do sleep 10; done"}}`:                                    false,
		`{"tool_name":"Bash","tool_input":{"command":"while true; do pgrep -f 'sdlc ship' >/dev/null || break; sleep 10; done"}}`:                true,
		`{"tool_name":"Bash","tool_input":{"command":"while true; do pgrep -f 'sdlc ship' >/dev/null || exit 0; sleep 10; done"}}`:               true,
		`{"tool_name":"Bash","tool_input":{"command":"for i in 1 2 3; do test -e /tmp/x && break; sleep 1; done; pgrep -f 'sdlc ship'"}}`:        false,
		`{"tool_name":"Bash","tool_input":{"command":"until ! pgrep -f \"do it\"; do sleep 1; done"}}`:                                           true,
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
	if err := os.MkdirAll(tree, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tree, ".git"), []byte("gitdir: /x/.git/worktrees/tree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(main, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(main, "a.go"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "a.go"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "a"}, {"branch", "feat"}} {
		if out, err := exec.Command("git", append([]string{"-C", main}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	// a.go is deleted from the tree, so git checkout a.go restores it.
	if err := os.Remove(filepath.Join(main, "a.go")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	shapes := []string{
		"git checkout feat",
		"git checkout -b feat",
		"git switch feat",
		"git switch -c feat",
		"cd DIR && git checkout -b feat",
		"git -C DIR switch feat",
		"git switch -",
		"cd ~/main && git checkout feat",
		"(cd DIR && git switch feat)",
		"git -c k=v checkout feat",
		"git checkout feat --",
		"git checkout --orphan new",
		"git checkout feat 2>&1",
		"git checkout feat > /dev/null",
		`git checkout "feat"`,
		"git switch --detach",
		"git checkout feat &>/dev/null",
		"git checkout feat &",
		"git checkout feat  # back to feat",
		`git commit -m "closes #12" && git checkout feat`,
		"git switch -d main",
		"git checkout --detach main",
		`cd "DIR" && git switch feat`,
	}
	call := func(cwd, cmd string) bool {
		in := marshalOrPanic(map[string]any{"cwd": cwd, "tool_name": "Bash", "tool_input": map[string]string{"command": cmd}})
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
			if strings.Contains(shape, "~") {
				cwd = tree
				if !deny {
					continue
				}
			}
			cmd := strings.ReplaceAll(shape, "DIR", dir)
			if got := call(cwd, cmd); got != deny {
				t.Errorf("%s in %s: denied %v, want %v", cmd, cwd, got, deny)
			}
		}
	}
	for _, cmd := range []string{"git checkout main", "git switch main", "git checkout -- a.go", "git checkout a.go", "git checkout HEAD -- a.go", "git checkout HEAD a.go", "git switch -C main feat", "git checkout -B main feat", "git checkout -p feat", "git checkout --patch feat", "git status"} {
		if call(main, cmd) {
			t.Errorf("%s in the main checkout: denied, want allowed", cmd)
		}
	}
	// A repo whose default branch is master switches back to it.
	old := filepath.Join(root, "old")
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "master"}, {"-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "a"}, {"branch", "feat"}, {"update-ref", "refs/remotes/origin/master", "HEAD"}, {"symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/master"}} {
		if out, err := exec.Command("git", append([]string{"-C", old}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if call(old, "git checkout master") || !call(old, "git checkout feat") {
		t.Error("in a repo whose default is master: want git checkout master allowed and git checkout feat denied")
	}
	// A main checkout made with --separate-git-dir has a .git file too.
	sep := filepath.Join(root, "sep")
	for _, args := range [][]string{{"init", "-q", "-b", "main", "--separate-git-dir", filepath.Join(root, "sep.git"), sep}, {"-C", sep, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-q", "--allow-empty", "-m", "a"}, {"-C", sep, "branch", "feat"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if !call(sep, "git checkout feat") {
		t.Error("git checkout feat in a main checkout with a separate git dir: allowed, want denied")
	}
}
