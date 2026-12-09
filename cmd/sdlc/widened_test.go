package main

import (
	"strings"
	"testing"
)

// A fix that adds a clause calling a function it adds, at any place in an
// old condition, blames no one: sdlc's fixes #851, #868 and #875 each
// taught the widened check one more place a clause can go, and each missed
// the next (#875 found the clause #851 put before #843's). This puts one
// at every place and in every shape at once.
func TestWidenedAnywhere(t *testing.T) {
	clauses := []string{"a(x)", "!b(x)", "c(x) > 0"}
	old := "\treturn a(x) && !b(x) || c(x) > 0"
	ends := []int{len("\treturn a(x)"), len("\treturn a(x) && !b(x)"), len(old)} // where each clause ends
	for _, name := range []string{"f", "a", "b", "bb", "c"} {                    // names that share text with a neighbour
		name += "New"
		for _, add := range []string{"!" + name + "(x)", name + "(x)", name + "(x, \"&& !\")"} {
			for _, op := range []string{"&&", "||"} {
				fixes := make([]string, 0, 1+len(clauses))
				fixes = append(fixes, "\treturn "+add+" "+op+" "+old[len("\treturn "):])
				for i := range clauses {
					fixes = append(fixes, old[:ends[i]]+" "+op+" "+add+old[ends[i]:])
				}
				for _, fixed := range fixes {
					body := fixed + "\n}\n\nfunc " + name + "(x string, _ ...string) bool {\n\treturn x == \"\"\n}\n"
					diff := "--- a/x.go\n+++ b/x.go\n@@ -1 +1,5 @@\n-" + old + "\n+" + strings.ReplaceAll(strings.TrimSuffix(body, "\n"), "\n", "\n+") + "\n"
					if got := changed(diff, unextended(diff, func(string) string { return body }, func(string) bool { return false })); len(got) != 0 {
						t.Errorf("%s\n -> %s\nblames %v, want no one", old, fixed, got)
					}
				}
			}
		}
	}
}
