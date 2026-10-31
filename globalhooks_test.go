package sdlc

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The global hooks are not in this repo (README, Where things are), so this
// reads the copy installed on this machine, and skips where there is none, as
// on CI. A real commit in a scratch repo runs through them with a loto that
// only records how it was called.
func TestGlobalHooksSkipStagedLockCheck(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), "git", "config", "--global", "--get", "core.hooksPath").Output()
	hooks := strings.TrimSpace(string(out))
	if err != nil || hooks == "" {
		t.Skip("no global core.hooksPath on this machine")
	}
	if _, err := os.Stat(filepath.Join(hooks, "lib", "forward-to-repo-hook.sh")); err != nil {
		t.Skip("the global hooks are not installed on this machine")
	}
	for _, name := range []string{"pre-commit", "lib/forward-to-repo-hook.sh"} {
		data, err := os.ReadFile(filepath.Join(hooks, name))
		if err != nil {
			t.Fatal(err)
		}
		for _, gone := range []string{"loto_staged_guard", "10-loto-staged-locks", "loto_guard_probe pre-commit"} {
			if strings.Contains(string(data), gone) {
				t.Errorf("%s still has %s", name, gone)
			}
		}
	}

	dir := t.TempDir()
	calls := filepath.Join(dir, "loto-calls")
	writeScript(t, filepath.Join(dir, "bin", "loto"), `echo "$*" >>`+calls)
	repo := filepath.Join(dir, "repo")
	env := append(gitFreeEnv(), "PATH="+filepath.Join(dir, "bin")+":"+os.Getenv("PATH"),
		"GIT_CONFIG_GLOBAL=/dev/null", "CLAUDE_CODE_SESSION_ID=scratch")
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir, cmd.Env = repo, env
		got, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, got)
		}
		return string(got)
	}
	writeScript(t, filepath.Join(repo, ".githooks", "pre-commit"), `touch "$(git rev-parse --git-dir)/pre-commit-ran"`)
	git("init", "-q", "-b", "main")
	git("config", "user.name", "a")
	git("config", "user.email", "a@b")
	git("config", "commit.gpgsign", "false")
	git("config", "core.hooksPath", hooks)
	if err := os.WriteFile(filepath.Join(repo, "f"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	git("add", "f")
	git("commit", "-q", "-m", "fix: a commit passes the global hooks")

	if _, err := os.Stat(filepath.Join(repo, ".git", "pre-commit-ran")); err != nil {
		t.Error("the commit did not reach the repo's own pre-commit:", err)
	}
	got, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal("no global hook called loto:", err)
	}
	if strings.Contains(string(got), "--staged") {
		t.Errorf("a commit asked loto for the staged-lock check:\n%s", got)
	}
	if !strings.Contains(string(got), "hook ref") {
		t.Errorf("reference-transaction's ref guard did not run:\n%s", got)
	}

	probe := exec.CommandContext(t.Context(), filepath.Join(hooks, "pre-commit"))
	probe.Dir, probe.Env = repo, append(slices.Clone(env), "LOTO_HOOK_PROBE=1")
	answer, err := probe.CombinedOutput()
	if err != nil {
		t.Errorf("pre-commit probe: %v\n%s", err, answer)
	}
	if strings.Contains(string(answer), "inline") {
		t.Errorf("pre-commit still answers the probe for the inline gate: %s", answer)
	}
}

// writeScript writes an executable shell script, and the folders it needs.
func writeScript(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil { //nolint:gosec // a hook must be executable
		t.Fatal(err)
	}
}

// gitFreeEnv is this process's env without what would tie a nested git or hook
// to the commit that may be running this test.
func gitFreeEnv() []string {
	return slices.DeleteFunc(os.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, "GIT_") || strings.HasPrefix(kv, "SDLC_HOOK_ACTIVE_") ||
			strings.HasPrefix(kv, "PATH=") || strings.HasPrefix(kv, "CLAUDE_CODE_")
	})
}
