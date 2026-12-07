package main

import (
	"iter"
	"strconv"
	"strings"
)

// diffLine is a line inside a hunk of a unified diff: its file's old and
// new paths ("" for /dev/null, so a new file has no old path and a deleted
// file no new one), the hunk it is in, numbered from 1 through the whole
// diff, its sign ('+', '-' or ' ' for context) and its text, without the
// sign or the line's end. old and new are its line numbers in the old and
// new file; on the side a line is not in, the number is the position after
// the last line kept there, so a "-" line's new is the line its deletion
// comes before.
type diffLine struct {
	oldPath, newPath string
	hunk, old, new   int
	sign             byte
	text             string
}

// diffLines is each line inside a hunk of diff, a unified diff from git
// (-U0 or with context) or GitHub, in order. A hunk ends when its header's
// counts are read, so a removed line that starts "--" is not a file header.
// "\ No newline at end of file" is not a diff line.
func diffLines(diff string) iter.Seq[diffLine] {
	return func(yield func(diffLine) bool) {
		var d diffLine
		oldLeft, newLeft := 0, 0 // the hunk's lines yet to read, by side
		for line := range strings.Lines(diff) {
			line = strings.TrimSuffix(line, "\n")
			if oldLeft > 0 || newLeft > 0 {
				sign := byte(' ') // an empty line in a hunk is context whose space was trimmed
				if line != "" {
					sign = line[0]
				}
				d.sign, d.text = sign, strings.TrimPrefix(line, string(sign))
				switch sign {
				case '\\':
					continue
				case '-', '+', ' ':
					if !yield(d) {
						return
					}
					if sign != '+' {
						d.old++
						oldLeft--
					}
					if sign != '-' {
						d.new++
						newLeft--
					}
					continue
				}
				oldLeft, newLeft = 0, 0 // not a hunk's line: the counts were wrong, and the headers go on
			}
			switch {
			case strings.HasPrefix(line, "diff --git "):
				d.oldPath, d.newPath = "", ""
			case strings.HasPrefix(line, "--- "):
				d.oldPath = diffPath(line[len("--- "):], "a/")
			case strings.HasPrefix(line, "+++ "):
				d.newPath = diffPath(line[len("+++ "):], "b/")
			case strings.HasPrefix(line, "@@ -"):
				// "@@ -a,b +c,d @@": b old lines from a, d new from c; a side
				// of 0 lines names the line before it
				minus, rest, _ := strings.Cut(line[len("@@ -"):], " +")
				plus, _, _ := strings.Cut(rest, " ")
				d.hunk++
				d.old, oldLeft = hunkRange(minus)
				d.new, newLeft = hunkRange(plus)
			}
		}
	}
}

// hunkRange is the first line and count of a hunk header's side, "a,b" or
// "a" for one line; a side of no lines starts after the line it names.
func hunkRange(s string) (start, n int) {
	a, b, ok := strings.Cut(s, ",")
	start, _ = strconv.Atoi(a)
	n = 1
	if ok {
		n, _ = strconv.Atoi(b)
	}
	if n == 0 {
		start++
	}
	return max(start, 0), max(n, 0) // a line number below 0 is no line
}

// diffPath is the path a "---" or "+++" header names, without its a/ or b/
// prefix; "" for /dev/null.
func diffPath(s, prefix string) string {
	s = strings.TrimSpace(s)
	if s == "/dev/null" {
		return ""
	}
	return strings.TrimPrefix(s, prefix)
}
