package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Deploy copies a plugin over every install of it, under any marketplace,
// and a plugin with no install says how to get one.
func TestDeploy(t *testing.T) {
	have := map[string]installed{
		"x@a":     {ID: "x@a", Path: "/c/a/x/1"},
		"x@b":     {ID: "x@b", Path: "/c/b/x/2"},
		"xy@a":    {ID: "xy@a", Path: "/c/a/xy/1"},
		"other@a": {ID: "other@a", Path: "/c/a/other/1"},
	}
	if got := installPaths(have, "x"); !slices.Equal(got, []string{"/c/a/x/1", "/c/b/x/2"}) {
		t.Errorf("installPaths = %v", got)
	}
	if got := deployOne(context.Background(), t.TempDir(), "x", nil, ""); !strings.Contains(got, "not installed") {
		t.Errorf("no install: %q", got)
	}

	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	src, dst := t.TempDir(), t.TempDir()
	for f, body := range map[string]string{filepath.Join(src, "new.md"): "new", filepath.Join(dst, "old.md"): "old", filepath.Join(dst, ".bin", "x"): "stale"} {
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got := deployOne(context.Background(), src, "x", []string{dst}, "abc"); !strings.HasPrefix(got, "deployed x") {
		t.Fatalf("deploy: %q", got)
	}
	if !exists(filepath.Join(dst, "new.md")) || exists(filepath.Join(dst, "old.md")) || exists(filepath.Join(dst, ".bin")) {
		t.Error("the install is not the source: want new.md, and no old.md or .bin")
	}
	if b, _ := os.ReadFile(filepath.Join(dst, stampFile)); string(b) != "abc\n" {
		t.Errorf("the install is not stamped with the main it was deployed against: %q", b)
	}
}
