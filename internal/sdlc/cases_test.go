package sdlc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// testCase is one file in cases/ (see cases/README.md).
type testCase struct {
	Snapshot Snapshot `json:"snapshot"`
	Expect   string   `json:"expect"`
	Source   struct {
		Repo string `json:"repo"`
		Ref  string `json:"ref"`
		Note string `json:"note"`
	} `json:"source"`
}

// TestCases checks the corpus against the table (§8): every case routes to
// its expected action, every rule is required by some case, and every case
// comes from a registered development repo, never the held-out benchmark.
func TestCases(t *testing.T) {
	var sources struct {
		Development []string `json:"development"`
	}
	readJSON(t, "../../cases/sources.json", &sources)

	used := map[string]bool{}
	paths, _ := filepath.Glob("../../cases/*.json")
	for _, path := range paths {
		if filepath.Base(path) == "sources.json" {
			continue
		}
		var c testCase
		readJSON(t, path, &c)
		if !slices.Contains(sources.Development, c.Source.Repo) {
			t.Errorf("%s: source %q is not a registered development repo", path, c.Source.Repo)
		}
		r, err := Route(c.Snapshot)
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		used[r.Name] = true
		if r.Action != c.Expect {
			t.Errorf("%s: rule %q routes to %q, want %q", path, r.Name, r.Action, c.Expect)
		}
	}

	for _, r := range slices.Concat(escalationRules, workRules) {
		if !used[r.Name] {
			t.Errorf("rule %q has no case that requires it; add the case or delete the rule", r.Name)
		}
	}
}

// readJSON decodes strictly, so a case naming an unknown fact fails.
func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}
