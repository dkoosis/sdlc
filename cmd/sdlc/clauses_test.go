package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A test is changed when a hunk's lines fall inside it, not when the hunk
// only follows it, as a -U0 header naming the func would say (sdlc-gtj.4).
func TestChangedTestsReadsHunkLines(t *testing.T) {
	dir := t.TempDir()
	src := "package main\n\nfunc TestA(t *testing.T) {\n\tt.Log(1)\n}\n\nfunc helper() {}\n\nfunc TestB(t *testing.T) {\n\tt.Log(2)\n}\nfunc TestC(t *testing.T) { t.Log(3) }\n\nfunc after() {\n}\n"
	if err := os.WriteFile(dir+"/x_test.go", []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	names := []string{"TestA", "TestB", "TestC"}
	for _, c := range []struct{ hunk, lines, want string }{
		{"@@ -6,0 +7 @@ func TestA(t *testing.T) {", "+x", ""},
		{"@@ -4 +4 @@ func TestA(t *testing.T) {", "-x\n+y", "TestA"},
		{"@@ -10,2 +9,0 @@ func helper() {}", "-x\n-y", "TestB"},
		{"@@ -6,2 +5,0 @@ func TestA(t *testing.T) {", "-x\n-y", ""},
		{"@@ -9,0 +8 @@ func helper() {}", "+x", ""},
		{"@@ -15 +15 @@ func after() {", "-x\n+y", ""},
		{"@@ -0,0 +1,15 @@", strings.Repeat("+x\n", 14) + "+x", "TestA TestB TestC"},
	} {
		got := changedTests(dir, "+++ b/x_test.go\n"+c.hunk+"\n"+c.lines+"\n", names)
		if strings.Join(got, " ") != c.want {
			t.Errorf("%s: got %v, want %q", c.hunk, got, c.want)
		}
	}
}

// A clause's test runs in the package that declares it, in any repo, not
// only in sdlc's own ./cmd/sdlc/.
func TestClauseTestsRunWhereTheTestLives(t *testing.T) {
	dir := t.TempDir()
	for f, src := range map[string]string{
		"go.mod":              "module example.com/x\n\ngo 1.24\n",
		"top_test.go":         "package x\n\nimport \"testing\"\n\nfunc TestTop(t *testing.T) {}\n",
		"inner/pkg/a_test.go": "package pkg\n\nimport \"testing\"\n\nfunc TestInner(t *testing.T) {}\n",
		".hidden/b_test.go":   "package b\n\nimport \"testing\"\n\nfunc TestInner(t *testing.T) {}\n",
		"sub/go.mod":          "module example.com/sub\n\ngo 1.24\n",
		"sub/c_test.go":       "package sub\n\nimport \"testing\"\n\nfunc TestInner(t *testing.T) {}\n",
		"zdup/d_test.go":      "package zdup\n\nimport \"testing\"\n\nfunc TestTwice(t *testing.T) { t.Fail() }\n",
		"dup2/e_test.go":      "package dup2\n\nimport \"testing\"\n\nfunc TestTwice(t *testing.T) {}\n",
	} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, f)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, f), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := testDirs(dir, []string{"TestInner", "TestTop"}), []string{"./", "./inner/pkg/"}; !slices.Equal(got, want) {
		t.Errorf("testDirs = %v, want %v", got, want)
	}
	if got := testDirs(dir, []string{"TestNowhere"}); !slices.Equal(got, []string{"./..."}) {
		t.Errorf("testDirs for no match = %v, want ./...", got)
	}
	said, err := clauseTests(context.Background(), dir, []string{"TestInner", "TestTop"})
	if err != nil || !strings.Contains(said, "clause tests pass") {
		t.Errorf("got %q, %v", said, err)
	}
	// A name two packages declare fails when either copy fails.
	if said, err := clauseTests(context.Background(), dir, []string{"TestTwice"}); err == nil || !strings.Contains(err.Error(), "TestTwice") {
		t.Errorf("a failing copy shipped: %q, %v", said, err)
	}
}
