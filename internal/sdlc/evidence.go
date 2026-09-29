package sdlc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Controller evidence and the harness config live in .git/sdlc/, outside the
// working tree, so writing them never makes the tree dirty (§5). Evidence is
// only ever appended; there is no rewrite (§10).

// Config is recorded by the harness at claim time. Until the harness exists,
// dk writes .git/sdlc/config.json by hand.
type Config struct {
	Check string `json:"check"` // public check command, run with sh -c
	Base  string `json:"base"`  // tree the task started from (§3)
}

// ReadConfig reads the config for the checkout at dir.
func ReadConfig(ctx context.Context, dir string) (Config, error) {
	var c Config
	d, err := evidenceDir(ctx, dir)
	if err != nil {
		return c, err
	}
	b, err := os.ReadFile(filepath.Join(d, "config.json"))
	if err != nil {
		return c, fmt.Errorf("read config: %w", err)
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("parse config: %w", err)
	}
	return c, nil
}

// appendEvidence adds v as one JSON line to the named evidence file.
func appendEvidence(ctx context.Context, dir, name string, v any) error {
	d, err := evidenceDir(ctx, dir)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(d, 0o750); err != nil {
		return fmt.Errorf("evidence dir: %w", err)
	}
	line, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("encode evidence: %w", err)
	}
	f, err := os.OpenFile(filepath.Join(d, name), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("open evidence: %w", err)
	}
	_, err = f.Write(append(line, '\n'))
	return errors.Join(err, f.Close())
}

// evidenceDir is .git/sdlc/ for the checkout at dir.
func evidenceDir(ctx context.Context, dir string) (string, error) {
	gitDir, err := git(ctx, dir, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	return filepath.Join(gitDir, "sdlc"), nil
}

// git runs a git command in dir and returns its trimmed output.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}
