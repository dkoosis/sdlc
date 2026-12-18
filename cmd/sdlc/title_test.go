package main

import (
	"slices"
	"strings"
	"testing"
)

// A PR title needs a standard type, no scope, and 80 characters behind its
// type, as a bead's title has.
func TestTitleFault(t *testing.T) {
	for title, bad := range map[string]bool{
		"fix: banner shows the handoff after an epic closes":      false,
		"feat!: sdlc plugin loads three rules into every session": false,
		"banner shows the handoff":                                true,
		"doc: SPEC.md replaces assignment.md":                     true,
		"feat(wrap): sdlc wrap writes the handoff":                true,
		"feat: " + strings.Repeat("é", 80):                        false,
		"feat: " + strings.Repeat("é", 81):                        true,
	} {
		if got := titleFault(title); (got != "") != bad {
			t.Errorf("titleFault(%q) = %q, want a fault: %v", title, got, bad)
		}
	}
}

func TestDecodeJSONArrayFindsTheArrayAfterProse(t *testing.T) {
	var got []struct{ Epic string }
	answer := "On [mn-41re.18](http://x/?bead=mn-41re.18), [closed] holds:\n```json\n[{\"epic\": \"mn-41re\"}]\n```"
	if !decodeJSONArray(answer, &got) || len(got) != 1 || got[0].Epic != "mn-41re" {
		t.Fatalf("decodeJSONArray = %v", got)
	}
	got = nil
	answer = "```json\n[{\"epic\":\"mn-41re\"}]\n```\nThe open child is [mn-41re.18](http://x/?bead=mn-41re.18)."
	if !decodeJSONArray(answer, &got) || len(got) != 1 || got[0].Epic != "mn-41re" {
		t.Fatalf("decodeJSONArray missed a fenced array with a link after it: %v", got)
	}
	var stands []int
	if !decodeJSONArray("Ask [1] is carried by a bead, so it does not stand. [] none else.\n[2, 3]", &stands) || !slices.Equal(stands, []int{2, 3}) {
		t.Fatalf("decodeJSONArray took prose for the answer: %v", stands)
	}
	if decodeJSONArray("Bash\n{\"command\": \"grep '[a]'\"}", &got) {
		t.Fatal("decodeJSONArray took a tool call for an answer")
	}
}
