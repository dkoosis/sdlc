package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// beadIDInProse reads whole bead IDs, a hyphenated prefix and a child number
// included, so a bead is not matched inside another's ID (sdlc-xotn).
func TestBeadIDInProse(t *testing.T) {
	for prose, want := range map[string][]string{
		"The second half of my-app-x1y2's goal.": {"my-app-x1y2"},
		"that sits in mn-41re.2, as planned":     {"mn-41re.2"},
		"(mn-y3ma) and sdlc-xotn.":               {"mn-y3ma", "sdlc-xotn"},
	} {
		if got := beadIDInProse.FindAllString(prose, -1); !slices.Equal(got, want) {
			t.Errorf("%q: got %q, want %q", prose, got, want)
		}
	}
}

// The epic check finds a repo's North Star from a recall record that holds
// its path alone, as the banner's lookup does: it reads nothing else.
func TestNorthStarNugByPathAlone(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	ns := filepath.Join(dir, "ns.md")
	for name, src := range map[string]string{
		"ns.md": "---\nkind: project/north-star\nproject: sdlc\n---\n",
		"mnemd": "#!/bin/sh\necho '{\"path\":\"" + ns + "\"}'\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := northStarNug(context.Background(), "/p/dk/sdlc"); err != nil || got != ns {
		t.Errorf("northStarNug = %q, %v; want %q", got, err, ns)
	}
}
