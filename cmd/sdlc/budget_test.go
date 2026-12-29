package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// hardBudget is GitHub's answer for an organization with a $50 hard stop on Actions.
const hardBudget = `{"budgets":[{"budget_product_sku":"packages","budget_scope":"organization","budget_amount":0,"prevent_further_usage":true},
{"budget_product_sku":"actions","budget_scope":"organization","budget_amount":50,"prevent_further_usage":true}],"has_next_page":false}`

// actionsUsage is GitHub's usage report with net dollars spent on Actions,
// on two lines, beside another product's.
func actionsUsage(net float64) string {
	return fmt.Sprintf(`{"usageItems":[{"product":"actions","grossAmount":90,"netAmount":30},{"product":"actions","netAmount":%g},{"product":"copilot","netAmount":45}]}`, net-30)
}

// With any of an organization's hard-stop Actions budget left, the sweep
// builds a bead; once it is spent it starts no other, prints the spend and
// the limit, and still waits for its open PR's CI and merges it, and a later
// read of the budget that fails starts none either (sdlc-s44y).
func TestScenarioSweepActionsBudget(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.bd("create", "Two", "--silent")
	w.write("gh/budgets", hardBudget)
	w.write("gh/usage", actionsUsage(49.5))
	w.write("gh/usage-after", actionsUsage(50))
	w.script("claude", noPlugins+`echo x >> "$WORLD/built"; mv "$WORLD/gh/usage-after" "$WORLD/gh/usage"`)
	// an open PR no bead waits on, its CI still running until the sweep has stopped building
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-green", pull(5, ""))
	w.write("gh/pr-view-5", strings.Replace(pull(5, ""), `{"status":"COMPLETED","conclusion":"SUCCESS"}`, `{"name":"check","status":"IN_PROGRESS","startedAt":"`+time.Now().UTC().Format(time.RFC3339)+`"}`, 1))
	w.script("gh", `case "$*" in "pr checks 5 --json name,bucket") [ -e "$WORLD/built" ] && cp "$WORLD/gh/pr-view-green" "$WORLD/gh/pr-view-5";;
"pr merge 5"*) echo '[]' > "$WORLD/gh/pr-list-open"; rm "$WORLD/gh/budgets";; esac
`+fakes["gh"])
	got, err := w.sdlc("", "sweep", "--builders", "1")
	if built, _ := os.ReadFile(w.dir + "/built"); err != nil || string(built) != "x\n" {
		t.Errorf("want one builder run, got %q: %v\n%s", built, err, got)
	}
	why := "$50.00 spent of the organization's $50.00 GitHub Actions budget this month: "
	said, merged, last := strings.Index(got, "next bead: not started: "+why), strings.Index(got, "#5 feat: x: merged"), strings.LastIndex(got, "\nno bead built: "+why)
	if said < 0 || merged < said || last < merged {
		t.Errorf("want the spend and limit, then #5 merged, then the spend as its last line:\n%s", got)
	}
}

// A sweep whose time runs out as it waits for a PR's CI still ends on the spend.
func TestScenarioSweepActionsBudgetTimesUp(t *testing.T) {
	w := newWorld(t)
	w.epic()
	w.write("gh/budgets", hardBudget)
	w.write("gh/usage", actionsUsage(50))
	w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
	w.write("gh/pr-view-5", strings.Replace(pull(5, ""), `{"status":"COMPLETED","conclusion":"SUCCESS"}`, `{"name":"check","status":"IN_PROGRESS","startedAt":"`+time.Now().UTC().Format(time.RFC3339)+`"}`, 1))
	// its CI's first read hangs until -t has passed
	w.script("gh", `case "$*" in "pr checks 5 --json name,bucket") [ -e "$WORLD/late" ] || { touch "$WORLD/late"; exec sleep 60; }
echo '[{"name":"check","bucket":"pass"}]'; exit 0;; esac
`+fakes["gh"])
	got, err := w.sdlc("", "sweep", "-t", "15s", "--replay", "15s")
	if err != nil || !strings.Contains(got, "#5 feat: x: waiting for its CI") || !strings.Contains(got[strings.LastIndex(got, "\n")+1:], "time's up, nothing merged in 15s: no bead built: $50.00 spent of the organization's $50.00") {
		t.Errorf("want the spend as the last line: %v\n%s", err, got)
	}
}

// A sweep that starts with 80% of the Actions budget spent says so in its
// first line, with less spent says nothing of it, and when the budget is not
// read says why; it builds its bead each time, and sdlc watch relays the line (sdlc-6phd).
// In a person's repo it reads no budget and says nothing of one (sdlc-0lod).
func TestScenarioSweepStartSaysActionsBudget(t *testing.T) {
	const why = "GitHub Actions budget not read (GitHub shows it only to an organization's admin, never for a person's repo): "
	for name, tc := range map[string]struct {
		budgets, usage, gh string // gh runs before the fake
		want               string // "" for no line
	}{
		"at four fifths":  {hardBudget, actionsUsage(40), "", "GitHub Actions budget: $40.00 of the organization's $50.00 is spent this month; GitHub refuses CI once all of it is"},
		"below that":      {hardBudget, actionsUsage(39.9), "", ""},
		"a person's repo": {"", "", `case "$*" in "api users/{owner} "*) echo User; exit 0;; esac`, ""},
		"not shown":       {"", "", "", why + "gh api orgs/{owner}/settings/billing/budgets?per_page=100: exit status 1: gh: Not Found (HTTP 404)"},
		"no scope":        {"", "", `case "$*" in *billing*) printf 'gh: Must have admin rights (HTTP 403)\nThis API operation needs the "admin:org" scope.\n' >&2; exit 1;; esac`, `Must have admin rights (HTTP 403) This API operation needs the "admin:org" scope.`},
		"GitHub is slow":  {hardBudget, actionsUsage(40), `case "$*" in *billing*) exec sleep 60;; esac`, "GitHub Actions budget not read: GitHub did not answer in 2s"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.epic()
			must(t, os.Remove(w.dir+"/gh/budgets"))
			if tc.budgets != "" {
				w.write("gh/budgets", tc.budgets)
				w.write("gh/usage", tc.usage)
			}
			if tc.gh != "" {
				w.script("gh", tc.gh+"\n"+fakes["gh"])
			}
			if strings.Contains(tc.gh, "sleep") {
				w.env = append(w.env, "SDLC_SOURCE_WAIT=1s")
			}
			w.script("claude", noPlugins+`echo x >> "$WORLD/built"`)
			got, err := w.sdlc("", "sweep", "--builders", "1")
			if _, unbuilt := os.Stat(w.dir + "/built"); err != nil || unbuilt != nil {
				t.Errorf("want its bead built: %v\n%s", err, got)
			}
			first, _, _ := strings.Cut(got, "\n")
			if tc.want == "" {
				if strings.Contains(got, "Actions budget") {
					t.Errorf("want no word of the budget:\n%s", got)
				}
				if strings.Contains(tc.gh, "echo User") && strings.Contains(w.calls(), "settings/billing") {
					t.Errorf("want no read of a person's budget:\n%s", w.calls())
				}
				return
			}
			if !strings.Contains(first, tc.want) || strings.Count(got, "Actions budget") != 1 {
				t.Errorf("want one line on the budget, first, with %q:\n%s", tc.want, got)
			}
			w.write("out", got+"\nsweep exited: 0\n")
			if relayed, err := w.sdlc("", "watch", w.dir+"/out"); err != nil || !strings.HasPrefix(relayed, first+"\n") {
				t.Errorf("want the watch to relay %q: %v\n%s", first, err, relayed)
			}
		})
	}
}

// A sweep of --pr says nothing of the budget, here one it cannot read: the
// sweep that runs it in another repo reads its output for the PR's own line.
func TestScenarioSweepPRLeavesActionsBudgetUnsaid(t *testing.T) {
	w := newWorld(t)
	must(t, os.Remove(w.dir+"/gh/budgets"))
	w.write("gh/pr-view-5", pull(5, ""))
	if got, err := w.sdlc("", "sweep", "--pr", "5"); err != nil || !strings.HasPrefix(got, "#5 ") || strings.Contains(got, "Actions budget") {
		t.Errorf("want #5's line first and no word of the budget: %v\n%s", err, got)
	}
}

// Once the budget is spent GitHub refuses a PR's jobs, which reads as CI
// failing, so no builder is paid to fix it; with some left one is. So it is
// when the budget cannot be read and GitHub says it started none of the jobs.
func TestScenarioSweepActionsBudgetRefusesCI(t *testing.T) {
	for name, tc := range map[string]struct {
		spent float64
		fixes bool
	}{"spent": {50, false}, "some left": {49.5, true}} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.write("gh/budgets", hardBudget)
			w.write("gh/usage", actionsUsage(tc.spent))
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
			w.write("gh/pr-view-5", strings.Replace(pull(5, ""), "SUCCESS", "FAILURE", 1))
			got, err := w.sdlc("", "sweep", "-t", "0")
			if err != nil || strings.Contains(got, "fixing its CI") != tc.fixes || strings.Contains(got, "no builder fixes it: $50.00 spent of the organization's $50.00") == tc.fixes {
				t.Errorf("want a builder on #5: %v; got %v\n%s", tc.fixes, err, got)
			}
		})
	}
	// with no budget to read, as in a person's repo, each failed job's
	// annotations say whether GitHub refused to start it (sdlc-ccqk)
	failed := func(id int) string {
		return fmt.Sprintf(`{"name":"job%d","status":"COMPLETED","conclusion":"FAILURE","detailsUrl":"https://github.com/o/r/actions/runs/55/job/%d"}`, id, id)
	}
	const (
		refusal = `[{"path":".github","annotation_level":"failure","message":"The job was not started because recent account payments have failed or your spending limit needs to be increased. Please check the 'Billing & plans' section in your settings"}]`
		broken  = `[{"path":".github","annotation_level":"failure","message":"Process completed with exit code 2."}]`
		left    = "#5 feat: x: waiting: CI is failing: gh pr checks 5, and no builder fixes it: GitHub did not start its jobs: recent account payments have failed or your spending limit needs to be increased. Rerun the failed jobs once that is settled"
	)
	for name, tc := range map[string]struct {
		first, second string // each failed job's annotations; "" cannot be read
		fixes         bool
	}{
		"no job started":             {refusal, refusal, false},
		"one job ran and failed":     {refusal, broken, true},
		"a job has no annotation":    {"[]", refusal, true},
		"a job that ran says so":     {refusal, strings.TrimSuffix(refusal, "]") + "," + strings.TrimPrefix(broken, "["), true},
		"annotations cannot be read": {"", "", true},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			must(t, os.Remove(w.dir+"/gh/budgets"))
			w.write("gh/pr-list-open", `[{"number":5,"isDraft":false}]`)
			w.write("gh/pr-view-5", strings.Replace(pull(5, ""), green, "["+failed(8)+","+failed(9)+"]", 1))
			for id, notes := range map[string]string{"8": tc.first, "9": tc.second} {
				if notes != "" {
					w.write("gh/annotations-"+id, notes)
				}
			}
			got, err := w.sdlc("", "sweep", "-t", "0")
			if err != nil || strings.Contains(got, "fixing its CI") != tc.fixes || strings.Contains(got, left) == tc.fixes {
				t.Errorf("want a builder on #5: %v; got %v\n%s", tc.fixes, err, got)
			}
		})
	}
}

// Holds the scenarios' fake annotations to GitHub's, on a job of this repo
// that GitHub refused to start. It runs as TestBeadPRContract does, but not in
// CI's audit: GitHub deletes old check runs, which would fail it there.
func TestJobsRefusedContract(t *testing.T) {
	gh := os.Getenv("SDLC_GH")
	if gh == "" || os.Getenv("GH_TOKEN") == "" {
		t.Skip("SDLC_GH names no gh, or GH_TOKEN is unset")
	}
	bin := t.TempDir()
	must(t, os.Symlink(gh, filepath.Join(bin, "gh")))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	p := pr{Checks: []check{{Name: "check", Status: "COMPLETED", Conclusion: "FAILURE", DetailsURL: "https://github.com/dkoosis/sdlc/actions/runs/45791261949/job/139810597451"}}}
	if why := jobsRefused(t.Context(), p); !strings.Contains(why, "recent account payments have failed") {
		t.Errorf("got %q", why)
	}
}

// Holds the scenarios' fake owner type to GitHub's, for a person and an
// organization. It runs as TestBeadPRContract does, in CI's audit too.
func TestOwnerTypeContract(t *testing.T) {
	gh := os.Getenv("SDLC_GH")
	if gh == "" || os.Getenv("GH_TOKEN") == "" {
		t.Skip("SDLC_GH names no gh, or GH_TOKEN is unset")
	}
	bin := t.TempDir()
	must(t, os.Symlink(gh, filepath.Join(bin, "gh")))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for repo, want := range map[string]bool{"dkoosis/sdlc": true, "cli/cli": false} {
		t.Setenv("GH_REPO", repo)
		if got := personsRepo(t.Context()); got != want {
			t.Errorf("%s: a person's repo %v, want %v", repo, got, want)
		}
	}
}

// Only GitHub's answer for an organization's hard-stop Actions budget, all of
// it spent, stops a bead. It parses GitHub's JSON, so it is tested
// here, not by a sweep for each answer.
func TestActionsSpent(t *testing.T) {
	dir := t.TempDir()
	fakeBins(t, dir+"/bin", map[string]string{"gh": fakes["gh"]})
	t.Setenv("WORLD", dir)
	must(t, os.Mkdir(dir+"/gh", 0o755))
	with := func(old, now string) string { return strings.ReplaceAll(hardBudget, old, now) }
	for _, tc := range []struct {
		name, budgets, usage string
		stops                bool
	}{
		{"all of it spent", hardBudget, actionsUsage(50), true},
		{"spent in many small charges", hardBudget, `{"usageItems":[{"product":"actions","netAmount":49}` + strings.Repeat(`,{"product":"actions","netAmount":0.01}`, 100) + `]}`, true},
		{"overspent", hardBudget, actionsUsage(51), true},
		{"a little left", hardBudget, actionsUsage(49.5), false},
		{"not a hard stop", with(`"prevent_further_usage":true`, `"prevent_further_usage":false`), actionsUsage(55), false},
		{"one repo's budget", with(`"organization"`, `"repository"`), actionsUsage(55), false},
		{"no Actions budget", with(`"actions"`, `"codespaces"`), actionsUsage(55), false},
		{"a budget of $0", with(`"budget_amount":50`, `"budget_amount":0`), actionsUsage(55), false},
		{"a person's repo, or no right to read it", "", actionsUsage(55), false},
		{"spend not readable", hardBudget, "", false},
	} {
		for f, s := range map[string]string{"/gh/budgets": tc.budgets, "/gh/usage": tc.usage} {
			_ = os.Remove(dir + f)
			if s != "" {
				must(t, os.WriteFile(dir+f, []byte(s), 0o644))
			}
		}
		if why := actionsSpent(t.Context(), ""); (why != "") != tc.stops {
			t.Errorf("%s: got %q, want it to stop a bead: %v", tc.name, why, tc.stops)
		}
		// a failed read keeps an earlier read's stop; a budget raised, removed or made soft lifts it
		unread := tc.budgets == "" || tc.usage == ""
		if why := actionsSpent(t.Context(), "was"); (why != "") != (tc.stops || unread) {
			t.Errorf("%s, once spent: got %q", tc.name, why)
		}
	}
}

// Holds the scenarios' fake billing answers to GitHub's. As with
// TestBeadPRContract, SDLC_GH names the real gh; GH_TOKEN must be an admin's
// of the organization that owns GH_REPO, and that organization must have a
// hard-stop Actions budget. CI has no such token, so it skips there.
func TestActionsBudgetContract(t *testing.T) {
	gh := os.Getenv("SDLC_GH")
	if gh == "" || os.Getenv("GH_TOKEN") == "" || os.Getenv("GH_REPO") == "" {
		t.Skip("SDLC_GH names no gh, or GH_TOKEN or GH_REPO is unset")
	}
	bin := t.TempDir()
	must(t, os.Symlink(gh, filepath.Join(bin, "gh")))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	spent, limit, err := actionsBudget(t.Context())
	if err != nil || limit <= 0 {
		t.Fatalf("spent %v of %v: %v", spent, limit, err)
	}
	t.Logf("spent $%.2f of $%.2f; a sweep starts with %q", spent, limit, budgetLine(t.Context()))
}
