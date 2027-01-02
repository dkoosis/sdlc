# Review

Goal: maximize value per review dollar. Each PR is rated by how hard it is (R16) and goes to one reviewer who is free (R20) and fits its rating (R35).

**R16.** How hard: Each PR MUST be rated medium, low or none, by the table in `REVIEWERS.md` (Rating), and its rating and reason MUST be on the PR as the `sdlc/review` status on its head commit, so a push is rated again. The rating comes from:

- no path: a PR that touches the gate, hooks, settings or the module map is rated like any other, since almost every fix touches one, and a review left to dk only delayed work and cost his attention; a rule change (a numbered rule or question in this file or a bullet in it, or a bullet in `AGENTS.md`) is rated like the rest of the PR, and the reason names the rule, since dk reads it after the merge (R12);
- otherwise the lines of code it changes: none under 25, low from 25 to 100, medium over 100 (`REVIEWERS.md`, Rating, says why);
- a PR that deletes lines from a test is medium or above.

So that: "cost": review goes where the lines changed predict findings and rework, and a rule change reaches dk.

Check: `TestScenarioShipRefusesUnreviewed`, `TestScenarioBannerRules` and `TestScenarioRating`; `gh pr checks <n>` shows the rating.

**R20.** Who is free: sdlc MUST know each reviewer's state before it asks one:

- A bot is benched by its limit notice on a PR, until the day the notice names or a default. Only sdlc writes the bench.
- Claude, as the pre-push review (R26) or a Claude review, is always free.

The session's context MUST say when a bot is benched, with the cause and what to do, on every banner while it holds (R12).

So that: "cost": no ask goes to a benched bot.

**R35.** Who reviews: Each PR MUST get at most one reviewer: the best one free for its rating.

- none: no one; green CI is enough.
- low: the pre-push review.
- medium: a bot not benched, else the pre-push review; cubic only above 1,147 lines of code, the lowest cut-off at which its quota of reviewed lines lasts the month with a fifth to spare, by the last 60 days of its reviews (REVIEWERS.md).

Any review MAY leave a PR for dk with one finding of severity `dk` whose title names the reason a reader can check and whose `kind` names which of dk's four kinds of decision it turns on: his priorities, money, a message sent to a person, or lasting work he did not ask for (a new model, dependency, port, service or cost). Every other design choice is the builder's to settle: sdlc MUST read a `dk` finding that names none of the four as a P2, which the builder fixes or declines with a reason (`TestScenarioShipLeavesDKOnlyHisKinds`). No path or file list leaves a PR for dk; a PR that touches the Makefile, CI or lint config is reviewed and merged like any other. The finding is not a defect and stops no push; the sweep leaves the PR and moves on, and the merge refusal, the gate and the banner say to ask dk in one line.

Bots take turns by PR number among those that qualify, and a bot asked keeps the PR until it is benched; a bot silent 20 minutes after an ask is passed over on that PR. A bot MUST be asked only in the repos of the GitHub owners its rotation line names, or of any owner when it names none (REVIEWERS.md). A PR opened without `sdlc ship` has no pre-push review and gets a Claude review in its place.

So that: "cost": each PR gets one reviewer, the best free for its rating.

**R36.** `sdlc --outcomes` MUST show the rework rate by rating and, for each reviewer, one line over one window, the last 20 merged PRs it reviewed: its addressed rate, cost per addressed finding and escape ratio, all over the same reviewed PRs. A minor (P3) finding of the pre-push review, the second read or a specialist MUST count as addressed when a commit of the PR authored after the read that reported it changed its file within 3 lines of it, as a bot's finding does; `sdlc ship` counts it so in the Pre-push review section each time a review reads the branch or its two are used up, and a P3 no such commit changed refuses nothing. The reviewer block MUST state that window once, in a header line, and each line MUST print its own count of PRs. A line on fewer than 10 PRs MUST say "too few to judge" in place of its figures. Each line MUST name the path the reviews came by (github-app, cli or harness, read from the pre-push line and the Claude review's first line; unrecorded on an older line), and a reviewer whose window holds more than one path MUST get a line for each. A PR merged without the reviewer its rating called for, because none was free, MUST get a one-line note saying so.

So that: "dk's attention": dk sees what each reviewer's review is worth and routes review where it buys the most.

**R87.** (adds) Each specialist is a trial. Once it has reviewed 10 PRs in a repo, it keeps its `paths:` only while `sdlc --outcomes`, read in that repo, shows at least half its findings addressed; otherwise its `paths:` is removed and it reviews no PR.
(source: dk: 316372acdf8b for "stays only if its findings get fixed"; the 10 PRs and the half: mine)

So that: "lands as meant" and "cost": a specialist whose findings are not fixed stops costing a read on every PR. Check: the epic's bet bead, read on its due date.

**R26.** A change MUST count as done only when the reviewer, an agent that did not build it, has checked it against the bead's acceptance criteria:

- The builder MAY write the tests: the acceptance criteria, then tests, then code, until green.
- The reviewer MUST start from the acceptance criteria, not the builder's tests.
- The reviewer MUST judge both the code and whether the tests under- or over-specify each clause.
- The reviewer's `tests` field MUST say `low:` for a test below the boundary (R38), naming the case to add there, and `under:` naming the boundary case missing.
- The reviewer MUST read the tests as run, since `make check` runs them just before the pre-push review; a sweep's builder leaves `make check` to CI (R40), and then the reviewer's prompt MUST say that CI runs it after the push.
- The reviewer MAY add independent tests.
- A pre-push review of a medium diff in a Go repo, or in a repo whose AGENTS.md states its tests, MUST read a scratch copy of the branch, and MUST write a test there for a suspected P1 or P2 where one can reach it, run with `go test` in a Go repo, else in a file a stated glob matches, run alone with that glob's command: a passing test drops the finding, and a failing one goes in it. It MUST leave the PR's branch and worktree unchanged; a scratch copy that cannot be made, or a diff that changes over 500 test lines, which that read cannot finish in its limit, MUST give the read-only read, and the section MUST say why. `sdlc --outcomes` MUST report these reads under their own name and count findings with a failing test (`REVIEWERS.md`, The pre-push review's proof tests).
- A pre-push review after a branch's first MUST read only what changed since the last read reached, and MUST check each earlier finding again; it MUST read a scratch copy only when what changed rates medium, or an open earlier finding has a failing test to run again, and the section MUST say why it had none (R40); an open finding in a file no commit has touched since MUST still stop the push; a rebased branch gets a whole read.
- Claude's review of a PR past the cap of two pre-push reviews MUST read only what changed since the last read reached, and MUST check each earlier finding again, told the builder's reason for each one declined; it MUST read the PR's whole diff when the branch was rebased since, or when this machine holds no readable record of that read. A review bot's review reads the whole diff.
- The pre-push review, the second read, each specialist and Claude's review of a PR MUST leave out the changed files git marks `linguist-generated` (set or `true`), so their cost goes to lines someone wrote: the prompt names those files and gives the `git diff` command that excludes them, a specialist's prompt holds only the rest of the diff, and a marked file starts no specialist. When every file in the diff to read is marked, they MUST read all of it, so no branch goes unread. A changed `.gitattributes` is always read. A reader MAY open a marked file when a finding or a clause turns on it.
- A branch MUST get at most two pre-push reviews, a rebase or not. A third `sdlc ship` MUST push and open or update the PR without a read and without refusing on a finding or a clause, and its section MUST list each P1 and P2 still open, not declined, as `path:line severity: title`, under a line naming the commit the last read reached and how many commits since were not read, so none is dropped by guesswork and a reader knows one may be fixed already (sdlc-r50k); a PR with one open MUST be routed as one with no pre-push review, so a reviewer reads them (sdlc-kmjg.9: builders looped in review to their time limit).
- The builder MUST NOT change the reviewer's tests or evidence to make the change pass.
- Tests written first by a separate author are an escalation for high-risk work, not the default.

So that: "lands as meant": the builder cannot certify its own work, and the check does not double each bead's sessions.

Check: `TestScenarioShipKnowsAFinding`, `TestFindings`: the pre-push review judges each acceptance clause, and a clause not met or not judged stops the push unless declined. A verdict that drops the clause's trailing test name is that clause's verdict; one on any other text leaves it not judged (`TestScenarioShipJudgesClauseWithoutTestName`, `TestShipMatchesVerdictWithoutTestName`). A clause not judged says why after its words: no verdict was printed, or how many were, counting the verdict lines that could not be read, and that none readable is on its words; the push stops exactly as before. A pre-push review that cannot run refuses nothing, as R22's cold read, and the section lists each clause not judged (`TestScenarioShipRefusesUnreviewed`). sdlc ship alone writes the PR body's `Pre-push review` section. `TestScenarioShipReadsOnlyTheChange` shows a later read told the commit and each earlier finding, and a rebase told neither, and a finding left out in an untouched file refusing the push; it also shows the base each read is given, Claude's review of a PR past the cap among them. `TestFindings` accepts a verdict whose `tests` starts `low:`. `TestFindings` also shows that a note in the answer, a JSON object with none of a finding's keys such as `{"unchecked":"…"}`, leaves the findings beside it standing, and that a note alone is a failed read. `TestScenarioShipProvesInAScratchCopy` shows a run leave the branch and worktree unchanged, `TestScenarioShipReadsWithoutAScratchCopy` the read-only read over each failure and over 500 test lines, and `TestAddressed` these reads' own line. `TestScenarioShipStopsAtTwoRounds` shows a third ship push without a read, listing the open P2 under the commit it was read at and the one commit not read since, and `TestScenarioShipReadsOnlyTheChange` a rebase that does not reset the count. `TestScenarioReviewersSkipGenerated` and `TestScenarioShipPostsClaudeReview` show what each reader is given when a changed file is marked.

**R88.** (changes R26) The scratch-copy read of a medium diff MUST run in a Go repo or in one that lists its stated tests (R81); in the second it writes its proof test in a file the list's globs match and runs that file alone with the listed command.
(source: dk: 316372acdf8b, for sdlc naming no language; the wording: mine)

So that: "lands as meant": the pre-push review proves a suspected bug with a failing test in any repo, not only in Go. Check: a review scenario with a Tests section.

**R38.** A builder MUST test at the highest boundary that proves the behaviour: the binary's `run()`, else the exported API. It MUST test an internal function only for a parser, an injected fault or a race, and MUST add a case to a boundary test before adding a test.

So that: "cost": fewer tests, at the boundary, hold coverage with fewer lines and tokens.

**R39.** Each fake of an external system MUST have a contract test against the real thing, or a stated reason it cannot.

So that: "lands as meant": a test passes on a fake only while the real system behaves the same.

Check: the pre-push review reports a fake that breaks it as `under:` in its clause's verdict.

**R40.** A check MUST run as rarely as still catches its failure while it is cheap to trace, and MUST NOT run again on what has not changed since it last ran:

- A builder or fixer, while it works, MUST run only the tests it writes, touches or sees fail; `sdlc ship`'s `make check` is the one full run before each push of a ship by hand. A ship that a sweep's builder runs (`SDLC_HEADLESS` is set) MUST skip it, say so, and leave it to CI, when one workflow of the repo runs on every pull request, with no filter that leaves out a PR to main or a push to one, and has a `run: make check` step or a job named `check` that waits on other jobs; the PR's CI is then the one full run and still gates the merge, and the builder's prompts MUST tell it not to run `make check` itself. A ship that another ship is ahead of on the machine's test lock, holding it or waiting, MUST skip it, say so, and leave it to CI, when the repo's CI runs `make check` (`--no-check` does the same by hand).
- Before it commits, and before `make check`, `sdlc ship` MUST run golangci-lint on only the Go packages the change touches (what is staged with `--commit`, else what the branch changes), when the repo has a golangci-lint config, and MUST stop on its findings; a missing or crashing golangci-lint MUST print one line and not stop the ship. It is not a second `make check`: a lint miss costs seconds, not a full run and a new ship (sdlc-xh8u).
- CI MUST run the scenario tests, without the race detector, on each PR that changes code, beside `make check` and split across parallel jobs that the required `check` job waits for (`make scenarios`), and the full audit with them daily on main and on demand, its race tests split across parallel jobs too (sdlc-m33n): a PR that changes their output fails its own CI, not main overnight, where a red main stops every sweep until a fix lands (sdlc-nvr4). A PR's CI run finishes in under 10 minutes, since each merge waits for one; the repo is public, so the minutes cost no money.
- CI MUST cancel a run when a newer run of the same event and ref starts: only the newest head's result is read.
- A later push MUST re-prove only what it changes: its pre-push review gets a scratch copy only by R26's last-read rule, and red before green runs only the clause tests it changes or no earlier ship judged (R29).
- An agent that checks merged work MUST take its proof from what CI and the PRs recorded, and run no suite.

So that: "cost": a PR pays each full run and each proof once, and a PR that changes code pays the scenarios once, with every failure still caught by CI, the daily audit or the next push.

Check: `TestBuildPrompt` and `TestFixPromptFitsTheWait` find only targeted tests in what builders are told; `TestScenariosRunOnPRsAndDaily`: `.github/workflows/check.yml` runs `make check` and every shard of `make scenarios` on each PR that changes code, with bd installed, and `make audit`'s parts, `make race` in shares, on `schedule` and `workflow_dispatch` only and cancels a run a newer one of the same event and ref replaces, and a failed daily run makes "fix main" the banner's next step until the next push run finishes; `TestShardsHoldEachTestOnce` and `TestCheckWaitsForEachShard`: no scenario is dropped by the split, and `check` fails when one fails; `TestScenarioShipProvesInAScratchCopy` and `TestScenarioShipRedBeforeGreen` for a later push; `TestScenarioShipChecksOncePerCommit` and `TestChecksEveryPR` for the check a sweep's builder leaves to CI; `TestScenarioShipLintsBeforeCommit` for the lint before the commit; `TestCheckPrompt` for the epic check.

**R43.** `sdlc --outcomes` MUST print, for the last 30 days of the repo's Claude Code sessions dk was in, how many of dk's replies only confirmed the recommendation before them, outside a charter or triage, and the share of his replies they are. A reply is a turn he typed or an AskUserQuestion answer; a recommendation is that call, or assistant text since his last turn that ends in ? or says it recommends. A transcript it cannot read is skipped and counted, never guessed at; with no reply readable in 30 days the line says no data (epic sdlc-ygyx). Its earlier value is R71's.

So that: "dk's attention": the asks that only confirmed a recommendation are counted, so they can be cut.

**R46.** Gate: sdlc SHOULD write the commit status `sdlc/gate` on each open PR's head whenever it reads the PR (`sdlc merge`, the sweep, `sdlc review --pr`, and after a review is posted): failure while the PR's review (R35) is due, a finding on it has no reply or resolution, or a review left it for dk and he has not said go (R14), with the reason in its words, success otherwise, never pending, since nothing turns it but sdlc's next read and a pending gate holds `gh pr checks --watch` forever, with the words in `cmd/sdlc/testdata/gate.golden`. Each repo's main SHOULD require `sdlc/gate`, with `enforce_admins` on, so GitHub refuses the merge by any path, dk's own included; the rating's `sdlc/review` status (R16) is not the gate and stays as it is. A head sdlc has not read has no gate and cannot merge. A read of the threads or the rating that failed, or a write that failed, MUST NOT write success, and stops nothing else. The gate is not CI: a failing gate does not make a PR's CI failing, and sdlc's own watch on CI does not wait on it. (source: mine, from a merge on GitHub that landed a PR before its Claude review was posted).

So that: "lands as meant": a review's findings are answered before the merge, not after it in a second PR.
