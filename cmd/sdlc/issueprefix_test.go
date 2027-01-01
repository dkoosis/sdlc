package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// The prefix comes from the repo's config file, with no bd call to wait on.
func TestIssuePrefixReadsConfigFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := "# issue-prefix: \"\"\nissue-prefix: \"mn\"\n"
	if err := os.WriteFile(filepath.Join(dir, ".beads", "config.yaml"), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir()) // no bd to ask
	if got, err := issuePrefix(context.Background(), dir); got != "mn" || err != nil {
		t.Errorf("issuePrefix = %q, %v; want mn", got, err)
	}
}
