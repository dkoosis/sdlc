package main

import (
	"slices"
	"testing"
)

func TestDiffLines(t *testing.T) {
	type l = diffLine
	for _, tc := range []struct {
		name, diff string
		want       []diffLine
	}{
		{"a -U0 hunk", "diff --git a/x.go b/x.go\n--- a/x.go\n+++ b/x.go\n@@ -3,2 +3 @@\n-a\n--- b\n+c\n",
			[]l{{"x.go", "x.go", 1, 3, 3, '-', "a"}, {"x.go", "x.go", 1, 4, 3, '-', "-- b"}, {"x.go", "x.go", 1, 5, 3, '+', "c"}}},
		{"a hunk with context lines", "--- a/x.go\n+++ b/x.go\n@@ -1,3 +1,3 @@\n a\n-b\n+B\n\n",
			[]l{{"x.go", "x.go", 1, 1, 1, ' ', "a"}, {"x.go", "x.go", 1, 2, 2, '-', "b"}, {"x.go", "x.go", 1, 3, 2, '+', "B"}, {"x.go", "x.go", 1, 3, 3, ' ', ""}}},
		{"an added file", "diff --git a/n.go b/n.go\nnew file mode 100644\n--- /dev/null\n+++ b/n.go\n@@ -0,0 +1,2 @@\n+x\n+y\n",
			[]l{{"", "n.go", 1, 1, 1, '+', "x"}, {"", "n.go", 1, 1, 2, '+', "y"}}},
		{"a deleted file", "diff --git a/d.go b/d.go\ndeleted file mode 100644\n--- a/d.go\n+++ /dev/null\n@@ -1 +0,0 @@\n-x\n",
			[]l{{"d.go", "", 1, 1, 1, '-', "x"}}},
		{"a pure deletion, then a second hunk", "--- a/x.go\n+++ b/x.go\n@@ -5,2 +4,0 @@\n-a\n-b\n@@ -9,0 +8 @@\n+c\n",
			[]l{{"x.go", "x.go", 1, 5, 5, '-', "a"}, {"x.go", "x.go", 1, 6, 5, '-', "b"}, {"x.go", "x.go", 2, 10, 8, '+', "c"}}},
		{"a no-newline line", "--- a/x.go\n+++ b/x.go\n@@ -1 +1 @@\n-a\n\\ No newline at end of file\n+b\n\\ No newline at end of file\n",
			[]l{{"x.go", "x.go", 1, 1, 1, '-', "a"}, {"x.go", "x.go", 1, 2, 1, '+', "b"}}},
	} {
		if got := slices.Collect(diffLines(tc.diff)); !slices.Equal(got, tc.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", tc.name, got, tc.want)
		}
	}
}
