package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestScenarioStayCurrent runs sdlc health over repos behind on Go and on
// dependencies, with go and gh faked and git and make real: each repo that is
// behind, active or not, is bumped in a scratch worktree, pushed and merged
// through sdlc merge; one whose gates fail gets one bead and no PR; a major
// version, a repo already current and a repo with a bump PR open are left
// alone; a dry run changes nothing (R57).
func TestScenarioStayCurrent(t *testing.T) {
	w := newWorld(t)
	releases := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(rw, `[{"version":"go1.27rc1","stable":false},{"version":"go1.26.1","stable":true},{"version":"go1.25.7","stable":true}]`)
	}))
	t.Cleanup(releases.Close)
	w.script("go", `d=$(basename "$PWD")
case "$1 $2 $3" in
"mod edit -json") cat "$WORLD/json-$d";;
"mod edit -toolchain="*) echo "$d $*" >> "$WORLD/go.log"; echo "// $3" >> go.mod;;
"mod tidy "*) echo "$d tidy" >> "$WORLD/go.log";;
"list -m -u") cat "$WORLD/list-$d" 2>/dev/null || true;;
get*) echo "$d $*" >> "$WORLD/go.log"; echo "// $2" >> go.mod;;
esac`)
	w.script("gh", `echo "$*" >> "$WORLD/gh.log"
case "$1 $2" in
"pr list") [ -e "$WORLD/open-$(basename "$PWD")" ] && echo 1 || echo 0;;
"pr create") echo "https://github.com/dk/x/pull/7";;
esac`)
	w.script("sdlcfake", `echo "$(basename "$PWD") $*" >> "$WORLD/merge.log"`)
	w.env = append(w.env, "SDLC_BIN="+w.dir+"/bin/sdlcfake")
	root := w.dir + "/projects"
	w.must(w.dir, "mkdir", "-p", root+"/dk", w.dir+"/origins")
	repo := func(name string, files map[string]string) string {
		dir := root + "/dk/" + name
		if _, ok := files[".beads"]; ok {
			w.must(w.dir, "cp", "-R", w.work, dir)
			w.must(dir, "git", "remote", "remove", "origin")
		} else {
			w.must(w.dir, "mkdir", "-p", dir)
			w.must(dir, "git", "init", "-q", "-b", "main")
		}
		w.must(w.dir, "git", "init", "-q", "--bare", "origins/"+name+".git")
		w.must(dir, "git", "remote", "add", "origin", w.dir+"/origins/"+name+".git")
		for f, body := range files {
			if f != ".beads" {
				w.write("projects/dk/"+name+"/"+f, body)
			}
		}
		w.must(dir, "git", "add", "-A")
		w.must(dir, "git", "commit", "-q", "-m", "one")
		w.must(dir, "git", "push", "-q", "-u", "origin", "main")
		return dir
	}
	gates := "check:\n\t@! [ -e $(WORLD)/fail-$(notdir $(CURDIR)) ]\n\nvuln:\n\t@true\n"
	files := map[string]string{"go.mod": "module m\n", "Makefile": gates}
	behind := "example.com/m v1.2.0 v1.3.0\nexample.com/n v1.0.0 v2.0.0\nexample.com/o v1.0.0 v1.0.1-rc1\n"
	w.write("json-a", `{"Go":"1.25.0","Toolchain":"go1.25.0"}`)
	w.write("json-b", `{"Go":"1.25.0"}`)
	w.write("json-c", `{"Go":"1.25.0","Toolchain":"go1.26.1"}`)
	w.write("json-d", `{"Go":"1.26.1","Toolchain":"go1.26.1"}`)
	w.write("json-f", `{"Go":"1.25.0","Toolchain":"go1.25.0"}`)
	w.write("list-a", behind)
	w.write("list-b", behind)
	w.write("list-d", "example.com/n v1.0.0 v2.0.0\n") // a major version is left alone
	w.write("list-f", behind)
	a := repo("a", files)
	repo("b", map[string]string{"go.mod": files["go.mod"], "Makefile": gates, ".beads": ""})
	repo("c", files)
	repo("d", files)
	repo("e", map[string]string{"main.py": "x = 1\n"})
	repo("f", files)
	w.write("fail-b", "")
	w.write("open-f", "")

	health := func(args ...string) string {
		t.Helper()
		out, err := w.run(a, "", sdlcBin, append([]string{"health", "--root", root, "--go-releases", releases.URL}, args...)...)
		if err != nil {
			t.Fatalf("sdlc health %v: %v\n%s", args, err, out)
		}
		return out
	}
	bumpTo := "toolchain go1.26.1 and 1 dependency (example.com/m@v1.3.0)"
	got := health("--dry-run")

	for _, want := range []string{
		"dk/a: stay current: would bump " + bumpTo,
		"dk/b: stay current: would bump " + bumpTo,
		"dk/c: stay current: current",
		"dk/d: stay current: current",
		"dk/f: stay current: a bump PR is already open",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("dry run lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "dk/e: stay current") {
		t.Errorf("a repo that is not Go was read:\n%s", got)
	}
	if log, _ := os.ReadFile(w.dir + "/gh.log"); strings.Contains(string(log), "pr create") || w.must(a, "git", "ls-remote", "origin", "refs/heads/"+currentBranch) != "" {
		t.Errorf("a dry run pushed or opened a PR")
	}

	got = health()
	m := regexp.MustCompile(`dk/b: stay current: failed at make check \(make check: exit status \d\); filed (\S+)`).FindStringSubmatch(got)
	if m == nil {
		t.Fatalf("b was not filed:\n%s", got)
	}
	id := m[1]
	for _, want := range []string{
		"dk/a: stay current: bumped " + bumpTo + "; PR #7 merged",
		"dk/c: stay current: current",
		"dk/d: stay current: current",
		"dk/f: stay current: a bump PR is already open",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("run lacks %q:\n%s", want, got)
		}
	}
	if m, _ := os.ReadFile(w.dir + "/merge.log"); strings.TrimSpace(string(m)) != "a merge 7" {
		t.Errorf("merge ran as:\n%s", m)
	}
	// the bump is one commit on the branch, with the toolchain, the dependency and the tidy
	if br := w.must(a, "git", "ls-remote", "origin", "refs/heads/"+currentBranch); br == "" {
		t.Error("the bump was not pushed")
	}
	w.must(a, "git", "fetch", "-q")
	if tip := w.must(a, "git", "log", "-1", "--format=%s", "origin/"+currentBranch); !strings.HasPrefix(tip, "chore: bump toolchain go1.26.1") {
		t.Errorf("the bump's commit is %q", tip)
	}
	gl, _ := os.ReadFile(w.dir + "/go.log")
	for _, want := range []string{"a mod edit -toolchain=go1.26.1", "a get example.com/m@v1.3.0", "a tidy"} {
		if !strings.Contains(string(gl), want) {
			t.Errorf("go did not run %q:\n%s", want, gl)
		}
	}
	if strings.Contains(string(gl), "example.com/n") || strings.Contains(string(gl), "rc1") || strings.Contains(string(gl), "c mod edit") {
		t.Errorf("a major version, a prerelease or a current repo was bumped:\n%s", gl)
	}
	// the failing repo has one bead and no PR; a second run files no second
	b := root + "/dk/b"
	if list := w.must(b, "bd", "list", "--json", "--limit", "0"); !strings.Contains(list, id) || !strings.Contains(list, bumpFailTitle) {
		t.Errorf("no bead %s in b:\n%s", id, list)
	}
	if again := health(); !strings.Contains(again, "dk/b: stay current: failed at make check (make check: exit status 2); "+id+" already open") {
		t.Errorf("second run:\n%s", again)
	}
	if n := strings.Count(w.must(b, "bd", "list", "--all", "--json", "--limit", "0"), bumpFailTitle); n != 1 {
		t.Errorf("the failure was filed %d times", n)
	}
}
