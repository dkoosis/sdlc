package sdlc

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

type caseFile struct {
	Snapshot json.RawMessage `json:"snapshot"`
	Expect   string          `json:"expect"`
	Source   struct {
		Repo string `json:"repo"`
		Ref  string `json:"ref"`
		Note string `json:"note"`
	} `json:"source"`
}

type sourceRegistry struct {
	Development       []string `json:"development"`
	BenchmarkReserved []string `json:"benchmark_reserved"`
}

var casesDir = filepath.Join(repoRoot, "cases")

func decodeStrict(t *testing.T, data []byte, v any) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatal(err)
	}
}

// loadCases returns every case in cases/, keyed by file name.
func loadCases(t *testing.T) map[string]caseFile {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(casesDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]caseFile{}
	for _, p := range paths {
		if filepath.Base(p) == "sources.json" {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var c caseFile
		decodeStrict(t, data, &c)
		cases[filepath.Base(p)] = c
	}
	return cases
}

func snapshotOf(t *testing.T, name string, c caseFile) Snapshot {
	t.Helper()
	var s Snapshot
	if len(c.Snapshot) == 0 {
		t.Fatalf("%s: no snapshot", name)
	}
	decodeStrict(t, c.Snapshot, &s)
	return s
}

// TestCasesRouteToExpected: every case is an executable assertion (§8).
func TestCasesRouteToExpected(t *testing.T) {
	for name, c := range loadCases(t) {
		r, err := Route(snapshotOf(t, name, c))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if r.Action != c.Expect {
			t.Errorf("%s: routed to %q by rule %q, want %q", name, r.Action, r.Name, c.Expect)
		}
	}
}

// TestEveryRuleHasCase: a rule with no case is deleted (§8).
func TestEveryRuleHasCase(t *testing.T) {
	used := map[string]bool{}
	for name, c := range loadCases(t) {
		if r, err := Route(snapshotOf(t, name, c)); err == nil {
			used[r.Name] = true
		}
	}
	for _, r := range slices.Concat(escalationRules, workRules) {
		if !used[r.Name] {
			t.Errorf("rule %q has no case that requires it; add the case or delete the rule", r.Name)
		}
	}
}

// TestCaseSourcesAreHeldOut: cases come from development tasks, never the
// held-out benchmark suite (§8).
func TestCaseSourcesAreHeldOut(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(casesDir, "sources.json"))
	if err != nil {
		t.Fatal(err)
	}
	var reg sourceRegistry
	if err := json.Unmarshal(data, &reg); err != nil {
		t.Fatal(err)
	}
	for _, repo := range reg.BenchmarkReserved {
		if slices.Contains(reg.Development, repo) {
			t.Errorf("sources.json: %s is both a development and a benchmark-reserved source", repo)
		}
	}
	for name, c := range loadCases(t) {
		switch {
		case c.Source.Repo == "" || c.Source.Ref == "":
			t.Errorf("%s: source needs repo and ref", name)
		case slices.Contains(reg.BenchmarkReserved, c.Source.Repo):
			t.Errorf("%s: source %s is reserved for the benchmark", name, c.Source.Repo)
		case !slices.Contains(reg.Development, c.Source.Repo):
			t.Errorf("%s: source %s is not a registered development repo", name, c.Source.Repo)
		}
	}
}
