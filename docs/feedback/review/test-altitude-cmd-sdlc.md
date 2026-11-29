# test-altitude: ./cmd/sdlc

Run 475424729880, 2026-11-15. Report mode; nothing in the tree changed.

## Measurement: read the marginal column as noise

The TSV's boundary is not this package's real boundary, in two ways:

1. **The real boundary runs out of process.** The ~120 `TestScenario*` tests drive the built binary: `setup` builds it (`scenario_world_test.go:177`, `run(".", "go", "build", "-o", sdlcBin, ".")`) and `w.run` execs it (`scenario_world_test.go:409`, `cmd := exec.Command(name, args...)`). `-coverprofile` sees none of that, so "boundary covers 457 of 5784" means only the in-process tests. A marginal >3 does not mean a scenario misses the code.
2. **The script picked the wrong tests as boundary.** Only `banner_test.go:165` calls `run(` in process. The script's helper expansion caught `setup`'s local `run(...)` and the like, so white-box tests such as `TestTidy`, `TestTidySavesWorkOfDoneWorktrees`, `TestSimplifyRunsFrom25Lines`, `TestSweepEnds` and `TestWorktreeIgnoresFetchHead` count as boundary. `TestBuildPrompt` landed there because its fixture string holds "the binary's run()". `TestRed` and `TestLong` are not tests at all: they sit inside a fixture string at `scenario_ship_test.go:866`.

So the findings below rest on reading the assertions, not on the marginal numbers. A rerun needs the binary built with `go build -cover` and `GOCOVERDIR` set in `world.env`, with the cover data merged into the boundary profile (out of this linter's scope).

## Findings

### 1. [F1] `cmd/sdlc/skills_test.go:14` — altitude-prompt-prose

**Tests** — `TestSkillsCarryTheBoundaryRule` (14), `TestCheckPrompt` (11, `builder_test.go:77`), `TestSpecRule4SharpensTheGoal` (13, `spec_test.go:57`); the phrase lists in `TestSkillsWriteTerseBeads` (lines 54–76, 23 of 71) and `TestSkillsCarryBruce` (lines 162–188, 27 of 45); also `TestBuildPrompt`'s phrase lists (`builder_test.go:52–63`), which the script misfiled as boundary.
**Verdict** — DELETE: the three whole tests, plus the phrase lists in the other three.
**Target** — no boundary test needed. Keep the assembly and structure checks: Bruce's `disable-model-invocation: true` frontmatter and its messages naming no R-number, the exemplar's two-sentence paragraphs and `Fails safe:` clause, the old-shape regex sweep, the epic template's `## Requirements` heading, and `buildPrompt`'s replay block present or absent.
**Evidence** — marginal 0 for each; own-stmts 14 is the package's init baseline, so these tests run no production code at all. They match prose a model reads, for example:
`"skills/task/SKILL.md": {"highest boundary", "only for a parser, an injected fault or a race", "Add a case to a boundary test before adding a test", "contract test"},` (skills_test.go:16)
`for _, want := range []string{"bd show e", "each acceptance criterion", "North Star measure", "proof", "run no test suite", "bd close e", "--parent e", "--labels needs-dk", "Edit no code"} {` (builder_test.go:79)
`want := "4. **Something went wrong. What do I change?** Sharpen the goal; don't add a rule. " +` (spec_test.go:59)
**Diagnosis** — These tests fail when someone rewords a skill or the spec, even when the meaning holds, and pass when the meaning changes but the pinned phrase survives.
**Why** — The protection is test stability. Each reword of a skill now costs a test edit in the same PR, which is rework the `--outcomes` metric counts.
**Fix** — Delete the phrase lists. Point the SPEC `Check:` lines that cite them (R38/R39 at SPEC.md:359 and :365, R49 at :439, plus the citations at :85, :117, :128, :134 and :353) at the remaining structural assertions, or at the reviewer's `AGENTS.md` check that a skill must not contradict `SPEC.md`. If the wording is load-bearing, it belongs in an `//go:build eval` harness.
**Tier** — borderline: seven SPEC `Check:` lines name these tests as their evidence, so the change edits SPEC.md as well as the tests.

### 2. [F2] `cmd/sdlc/ship_test.go:17` — altitude-unasserted-above

**Tests** — `TestShipDespiteKeepsCommas` (13)
**Verdict** — CONSOLIDATE
**Target** — `TestScenarioShipKnowsAFinding`, subtest "a despite declines a reworded finding": give the second ship `"X: it stands, by design"` and assert the section line holds it whole.
**Evidence** — marginal 0, overlap 100%. Every scenario `ship --despite` already goes through kong's `sep:"none"` tag (`ship.go:39`), but no scenario reason holds a comma. The assertion that would carry it, `scenario_ship_test.go`:
`if got := section(w); !strings.Contains(got, "- declined P2 a.go:10 X reworded: it stands\n") {`
**Diagnosis** — The test pins kong's argv splitting on the `CLI` struct, apart from the PR body where a split reason would show.
**Why** — The protection is refactor freedom. The scenario proves the reason reaches the PR body whole, which is what dk reads. The inner test proves only the struct field.
**Fix** — Add the comma to the scenario's `--despite` and its expected line. Check that the scenario fails with `sep:"none"` removed, then delete the inner test.
**Tier** — action

### 3. [F3] `cmd/sdlc/fresh_test.go:66` — altitude-fuzz-the-table

**Tests** — `TestSuggestions` (22)
**Verdict** — KEEP-EXCEPTION (parser of model output), plus a fuzz target
**Target** — `FuzzSuggestions`, seeded with the table's 8 answers. Invariants: no panic; `ok == false` means no suggestions; each suggestion has a path, a line and text.
**Evidence** — marginal 2 (`fresh.go:565`, `fresh.go:569`). The 8 rows are edge inputs for parsing a model's answer, for example `{"broken", cut + "\n" + `{"path":"a.go",` + "\ndone", 0, false},` (fresh_test.go:80).
**Diagnosis** — A model's free-form answer is exactly the input a fuzzer explores better than eight hand-written rows.
**Why** — The protection is edge-case reach on input the repo does not control.
**Fix** — Add the fuzz target next to the table and keep the table as its seed corpus.
**Tier** — borderline (information only)

## Self-check

- Real findings: F1 runs no production code and matches prose. F2's boundary executes the path but asserts no comma. F3 is an edge-input table of 8 rows.
- Rules: one catalog rule per finding.
- Evidence: every quoted line was read at its cited path under /Users/dkoosis/Projects/dk/sdlc. F1's DELETE needs no boundary assertion, because the prompt-prose rule deletes outright.
- Cap: 3 findings, under the 5 allowed. No P2 rows reported: with the coverage broken as described above, no high-marginal row could be judged "reachable above" from evidence.

## Plan (every white-box test)

| Test | File | Lines | Bucket | Target |
|---|---|---|---|---|
| TestSkillsCarryTheBoundaryRule | skills_test.go | 14 | DELETE | F1: prompt prose |
| TestCheckPrompt | builder_test.go | 11 | DELETE | F1: prompt prose |
| TestSpecRule4SharpensTheGoal | spec_test.go | 13 | DELETE | F1: pins SPEC prose |
| TestSkillsWriteTerseBeads | skills_test.go | 71 | DELETE (trim 23) | F1: drop lines 54–76; keep the exemplar, template and old-shape checks |
| TestSkillsCarryBruce | skills_test.go | 45 | DELETE (trim 27) | F1: drop lines 162–188; keep the frontmatter, help and no-R-number checks |
| TestShipDespiteKeepsCommas | ship_test.go | 13 | CONSOLIDATE | F2: TestScenarioShipKnowsAFinding, a comma in --despite |
| TestSuggestions | fresh_test.go | 22 | KEEP-EXCEPTION | parser; F3 fuzz |
| TestHeavyLockedRunsOneStepAtATime | heavy_test.go | 42 | KEEP-EXCEPTION | concurrency |
| TestHeavyLockedWaiterSaysWhoHoldsIt | heavy_test.go | 17 | KEEP-EXCEPTION | concurrency |
| TestNarrateWholeTime | builder_test.go | 12 | KEEP-EXCEPTION | parser (stream-json) |
| TestNarrateUnknownCost | builder_test.go | 5 | KEEP-EXCEPTION | parser (stream-json) |
| TestMergedAs | escapes_test.go | 8 | KEEP-EXCEPTION | parser (regex) |
| TestWroteBy | escapes_test.go | 7 | KEEP-EXCEPTION | parser (blame regex) |
| TestMergedReadNamesItsWait | pr_test.go | 9 | KEEP-EXCEPTION | fault: timeout |
| TestHeadlessStopsAtLimit | fresh_test.go | 11 | KEEP-EXCEPTION | fault: hung call past its limit |
| TestPageLinesContract | page_test.go | 47 | KEEP | contract test for the mnemd fake |
| TestBeadPRContract | pr_test.go | 15 | KEEP | contract test for the gh fake |
| TestStepSkillsExist | next_test.go | 34 | KEEP | repo invariant: a named skill exists |
| TestSpecChecksExist | spec_test.go | 20 | KEEP | repo invariant: SPEC cites real tests |
| TestBotsNamedOnce | review_test.go | 29 | KEEP | source invariant |
| TestReviewersNamesNotice | review_test.go | 13 | KEEP | doc and code agree |
| TestTidyKeepsWorktreeOfBranchWithNoCommit | tidy_stale_test.go | 29 | KEEP | its overlap match is a sibling white-box test, not a boundary |
| TestSimplifySection | fresh_test.go | 21 | KEEP | its overlap match is a sibling white-box test |
| TestReadRotation | review_test.go | 16 | KEEP | runs at init; no boundary asserts the parse |
| TestSweepArgs | publish_test.go | 25 | KEEP | TestScenarioSweepStopsOnceOutdated asserts only `-t 0s`; the new copy is a fake, so kong's read is out of reach |
| TestSweepStatusPerRepo | progress_test.go | 19 | KEEP | per-repo state isolation |
| TestGateRender | wrap_test.go | 8 | KEEP | too small to move |
| TestNugLink | banner_test.go | 10 | KEEP | small; env default |
| TestCILimit | sweep_test.go | 12 | KEEP | timing math |
| TestBranchName | start_test.go | 11 | KEEP | small |
| TestLimitText | builder_test.go | 7 | KEEP | small |
| TestRuleProse | rules_test.go | 7 | KEEP | small |
| TestRed | scenario_ship_test.go | 8 | n/a | not a test: a fixture string |
| TestLong | scenario_ship_test.go | 6 | n/a | not a test: a fixture string |
| TestHookSplitsReport | banner_test.go | 18 | KEEP | not examined (marginal 4; measurement unreliable, see top) |
| TestStray | publish_test.go | 16 | KEEP | not examined (marginal 4; measurement unreliable, see top) |
| TestSessionChangesOutsideGit | wrap_test.go | 12 | KEEP | not examined (marginal 4; measurement unreliable, see top) |
| TestLockLiveNeverCallsALiveLockStale | tidy_stale_test.go | 24 | KEEP | not examined (marginal 5; measurement unreliable, see top) |
| TestWorkNext | git_test.go | 21 | KEEP | not examined (marginal 5; measurement unreliable, see top) |
| TestLandRefusesMovedHead | merge_test.go | 14 | KEEP | not examined (marginal 5; measurement unreliable, see top) |
| TestCloses | merge_test.go | 11 | KEEP | not examined (marginal 5; measurement unreliable, see top) |
| TestStarStep | next_test.go | 11 | KEEP | not examined (marginal 5; measurement unreliable, see top) |
| TestInstalledPluginsScope | publish_test.go | 8 | KEEP | not examined (marginal 5; measurement unreliable, see top) |
| TestFixLeavesHeldWorktree | sweep_test.go | 9 | KEEP | not examined (marginal 6; measurement unreliable, see top) |
| TestPRsWithoutGH | pr_test.go | 9 | KEEP | not examined (marginal 6; measurement unreliable, see top) |
| TestNewProgressKeepsAHandedOnSweep | progress_test.go | 22 | KEEP | not examined (marginal 8; measurement unreliable, see top) |
| TestTitleFault | title_test.go | 15 | KEEP | not examined (marginal 8; measurement unreliable, see top) |
| TestSweepPRsListsAll | sweep_test.go | 12 | KEEP | not examined (marginal 8; measurement unreliable, see top) |
| TestRefreshTimesOut | publish_test.go | 15 | KEEP | not examined (marginal 9; measurement unreliable, see top) |
| TestLockedWorktreeNamesItsPid | tidy_stale_test.go | 14 | KEEP | not examined (marginal 9; measurement unreliable, see top) |
| TestNoRemote | banner_test.go | 10 | KEEP | not examined (marginal 9; measurement unreliable, see top) |
| TestSimplified | addressed_test.go | 21 | KEEP | not examined (marginal 10; measurement unreliable, see top) |
| TestParseStatus | git_test.go | 15 | KEEP | not examined (marginal 10; measurement unreliable, see top) |
| TestSessionStart | wrap_test.go | 15 | KEEP | not examined (marginal 10; measurement unreliable, see top) |
| TestUnmarkSweptWaitsForTheLock | worktrees_test.go | 21 | KEEP | not examined (marginal 11; measurement unreliable, see top) |
| TestFixPromptQuotesTitle | builder_test.go | 10 | KEEP | not examined (marginal 11; measurement unreliable, see top) |
| TestTidyStaleLocksAndEmptyAgentBranches | tidy_stale_test.go | 76 | KEEP | not examined (marginal 12; measurement unreliable, see top) |
| TestFirstSentence | page_test.go | 23 | KEEP | not examined (marginal 12; measurement unreliable, see top) |
| TestLeavesOnly | rules_test.go | 18 | KEEP | not examined (marginal 12; measurement unreliable, see top) |
| TestRateHeadStopsOnHungRead | ask_test.go | 9 | KEEP | not examined (marginal 12; measurement unreliable, see top) |
| TestNarrateWholeLine | builder_test.go | 8 | KEEP | not examined (marginal 12; measurement unreliable, see top) |
| TestStandingGivesUpOnHungMnemd | page_test.go | 7 | KEEP | not examined (marginal 12; measurement unreliable, see top) |
| TestReviewQueueContract | rules_test.go | 36 | KEEP | not examined (marginal 13; measurement unreliable, see top) |
| TestWatchChecksOutlastsChecksWait | sweep_test.go | 9 | KEEP | not examined (marginal 13; measurement unreliable, see top) |
| TestBugFixesOutsidePage | escapes_test.go | 18 | KEEP | not examined (marginal 14; measurement unreliable, see top) |
| TestConsultedCost | fresh_test.go | 18 | KEEP | not examined (marginal 14; measurement unreliable, see top) |
| TestBumpTwin | ship_test.go | 16 | KEEP | not examined (marginal 14; measurement unreliable, see top) |
| TestFindings | fresh_test.go | 32 | KEEP | not examined (marginal 15; measurement unreliable, see top) |
| TestCounts | next_test.go | 7 | KEEP | not examined (marginal 15; measurement unreliable, see top) |
| TestToBuild | sweep_test.go | 7 | KEEP | not examined (marginal 16; measurement unreliable, see top) |
| TestFixPromptFitsTheWait | builder_test.go | 18 | KEEP | not examined (marginal 17; measurement unreliable, see top) |
| TestNoTerms | terms_test.go | 12 | KEEP | not examined (marginal 17; measurement unreliable, see top) |
| TestDKReviewsIn | rules_test.go | 16 | KEEP | not examined (marginal 18; measurement unreliable, see top) |
| TestOneBotValue | review_test.go | 16 | KEEP | not examined (marginal 18; measurement unreliable, see top) |
| TestDoctorRemoved | wrap_test.go | 21 | KEEP | not examined (marginal 20; measurement unreliable, see top) |
| TestTouched | publish_test.go | 27 | KEEP | not examined (marginal 22; measurement unreliable, see top) |
| TestRuleEdits | rules_test.go | 21 | KEEP | not examined (marginal 22; measurement unreliable, see top) |
| TestReviewCost | runs_test.go | 13 | KEEP | not examined (marginal 22; measurement unreliable, see top) |
| TestChanged | escapes_test.go | 10 | KEEP | not examined (marginal 23; measurement unreliable, see top) |
| TestBotNotes | review_test.go | 19 | KEEP | not examined (marginal 24; measurement unreliable, see top) |
| TestOutcomesFailsOnUnreadRating | outcomes_test.go | 12 | KEEP | not examined (marginal 24; measurement unreliable, see top) |
| TestBugFixesByTitle | escapes_test.go | 25 | KEEP | not examined (marginal 25; measurement unreliable, see top) |
| TestChangedTestsReadsHunkLines | clauses_test.go | 22 | KEEP | not examined (marginal 26; measurement unreliable, see top) |
| TestRateRepoDKReviews | rules_test.go | 19 | KEEP | not examined (marginal 28; measurement unreliable, see top) |
| TestShipMatchesVerdictWithoutTestName | ship_test.go | 29 | KEEP | not examined (marginal 29; measurement unreliable, see top) |
| TestDraftStep | next_test.go | 19 | KEEP | not examined (marginal 29; measurement unreliable, see top) |
| TestSize | northstar_test.go | 28 | KEEP | not examined (marginal 30; measurement unreliable, see top) |
| TestLandLeavesCheckout | merge_test.go | 13 | KEEP | not examined (marginal 31; measurement unreliable, see top) |
| TestPostReview | ask_test.go | 50 | KEEP | not examined (marginal 32; measurement unreliable, see top) |
| TestReviewNotes | review_test.go | 25 | KEEP | not examined (marginal 39; measurement unreliable, see top) |
| TestLastRecap | banner_test.go | 32 | KEEP | not examined (marginal 40; measurement unreliable, see top) |
| TestTermsPrompt | terms_test.go | 14 | KEEP | not examined (marginal 41; measurement unreliable, see top) |
| TestReadPRWithReadsSideBySide | merge_test.go | 13 | KEEP | not examined (marginal 41; measurement unreliable, see top) |
| TestBenchNotices | bench_test.go | 39 | KEEP | not examined (marginal 44; measurement unreliable, see top) |
| TestUsageCost | runs_test.go | 17 | KEEP | not examined (marginal 47; measurement unreliable, see top) |
| TestRework | outcomes_test.go | 32 | KEEP | not examined (marginal 55; measurement unreliable, see top) |
| TestClauseTestsRunWhereTheTestLives | clauses_test.go | 34 | KEEP | not examined (marginal 56; measurement unreliable, see top) |
| TestReviewer | review_test.go | 58 | KEEP | not examined (marginal 60; measurement unreliable, see top) |
| TestLandKeepsGoing | merge_test.go | 21 | KEEP | not examined (marginal 61; measurement unreliable, see top) |
| TestPickBeadStoppedTwice | pick_test.go | 9 | KEEP | not examined (marginal 64; measurement unreliable, see top) |
| TestAwaits | review_test.go | 46 | KEEP | not examined (marginal 66; measurement unreliable, see top) |
| TestMainRed | next_test.go | 46 | KEEP | not examined (marginal 68; measurement unreliable, see top) |
| TestRunBuilderStopsChildren | builder_test.go | 32 | KEEP | not examined (marginal 68; measurement unreliable, see top) |
| TestPickBeadStandalone | pick_test.go | 16 | KEEP | not examined (marginal 71; measurement unreliable, see top) |
| TestOnePRCascade | merge_test.go | 8 | KEEP | not examined (marginal 71; measurement unreliable, see top) |
| TestShipVocabulary | terms_test.go | 20 | KEEP | not examined (marginal 75; measurement unreliable, see top) |
| TestPickBeadEpic | pick_test.go | 26 | KEEP | not examined (marginal 82; measurement unreliable, see top) |
| TestPickBeadHeld | pick_test.go | 21 | KEEP | not examined (marginal 84; measurement unreliable, see top) |
| TestBannerRecapWithoutEpic | banner_test.go | 7 | KEEP | not examined (marginal 90; measurement unreliable, see top) |
| TestShortBanner | banner_test.go | 56 | KEEP | not examined (marginal 91; measurement unreliable, see top) |
| TestOutcomesNorthStar | outcomes_test.go | 21 | KEEP | not examined (marginal 92; measurement unreliable, see top) |
| TestRisk | rating_test.go | 9 | KEEP | not examined (marginal 98; measurement unreliable, see top) |
| TestPickBeadOnePerEpic | pick_test.go | 39 | KEEP | not examined (marginal 101; measurement unreliable, see top) |
| TestValuePerHour | northstar_test.go | 51 | KEEP | not examined (marginal 113; measurement unreliable, see top) |
| TestOutdated | publish_test.go | 66 | KEEP | not examined (marginal 116; measurement unreliable, see top) |
| TestAddressed | addressed_test.go | 122 | KEEP | not examined (marginal 151; measurement unreliable, see top) |
| TestBanner | banner_test.go | 50 | KEEP | not examined (marginal 157; measurement unreliable, see top) |
| TestMergeRefusal | merge_test.go | 57 | KEEP | not examined (marginal 159; measurement unreliable, see top) |
| TestUnneededAsks | northstar_test.go | 88 | KEEP | not examined (marginal 167; measurement unreliable, see top) |
| TestEscapes | escapes_test.go | 74 | KEEP | not examined (marginal 168; measurement unreliable, see top) |
| TestPRNext | waits_test.go | 54 | KEEP | not examined (marginal 177; measurement unreliable, see top) |
| TestSweepStep | sweep_test.go | 60 | KEEP | not examined (marginal 182; measurement unreliable, see top) |
| TestWaitsReadOneTable | waits_test.go | 61 | KEEP | not examined (marginal 188; measurement unreliable, see top) |
| TestNext | next_test.go | 73 | KEEP | not examined (marginal 192; measurement unreliable, see top) |

### Totals

| Bucket | Tests | Lines |
|---|---|---|
| DELETE (whole) | 3 | 38 |
| DELETE (trim) | 2 | 50 of 116 |
| CONSOLIDATE | 1 | 13 |
| KEEP-EXCEPTION | 9 | 133 |
| KEEP (17 examined, 90 not examined) | 107 | 2717 |
| n/a (script artifacts) | 2 | 14 |
| **White-box total** | 122 real (124 rows) | 3017 (3031 rows) |

`TestBuildPrompt` (23 lines) is not in this table, because the script filed it as boundary. Under F1 its phrase lists (lines 52–63) go too.

### Scoring

| Signal | Value | |
|---|---|---|
| DELETE share of white-box test lines | 88 / 3017 = 2.9% | 🟢 |
| CONSOLIDATE share | 13 / 3017 = 0.4% | 🟢 |
| Boundary tests exist | yes: ~120 scenarios through the built binary, plus one in-process `run(` (banner_test.go:165) | 🟢 (the coverage tool cannot see them) |
