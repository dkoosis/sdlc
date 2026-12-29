# Shipping and merging

**R14.** `sdlc merge <pr>`, when called, MUST merge the PR only when it is ready, and then finish what the merge closes:

- It MUST merge only if CI is green, the PR has every commit on main, the review its rating calls for is done (R16), and every review finding has a reply or a resolution.
- A PR behind main and otherwise ready it MUST bring up to main (`gh pr update-branch`), wait for its head to move and for the CI on the new head (a new head that shows no CI once that wait ends, though the old head had some, it MUST close and reopen once, since GitHub at times fires no event for the update and only a reopen starts the required checks), and judge it again, up to three times; an update that fails, or CI that fails on the new head, MUST stop it with a non-zero exit that names the cause.
- A sweep MAY meet the bring-up-to-main clause for several PRs on one CI run, a batch: it takes only PRs this rule would merge but for being behind main, with no replay due and no local commits their heads lack, so a PR left for dk, with a finding unanswered or with a conflict stays out; merges their heads onto main in PR order, leaving out one that conflicts there, pushes that as one draft PR, `sdlc-batch`, and waits for its CI. Once that CI is green on the batch's own head and main has not moved, each PR's code has run on main as it will be when it merges, so it MUST land each in that order as this rule does, under its own title, closing its beads, and read each again first, stopping at one that changed. When the batch's CI fails or does not finish, it MUST merge none of them as a batch and give each the one-at-a-time path above, which finds the failing one. It closes the batch's PR either way (sdlc-yyya).
- It MUST NOT merge a PR a review left for dk (R35) until he says go: `sdlc merge <pr> --dk '<his words>'` posts his words on the PR as `dk said go on <reason>: …` for the one reason its refusal names, so a second reason refuses the merge in turn; a later read takes only such a comment by the PR's author or the repo's owner as his go, not a resolved thread, on that reason alone, and a pre-push finding for dk stays in the PR body through every later read, one that failed included.
- It MUST NOT merge a PR whose builder marked a decision as dk's until he says go in the same way: while the body has a `dk decides: …` line, or an acceptance clause that opens with `dk decides`, unticked, that line is the reason. A line that says he decides nothing holds nothing. A PR labelled `dk-reads` whose body no longer has such a line waits too, until a go of his on any reason is on it (`TestScenarioGate`).
- A PR whose CI still runs it MUST wait for, up to `--wait` (30 minutes unless set; 0 waits not at all), and then judge it again, so no caller polls it; a head that shows no check within two minutes it MUST refuse then, as no CI started; CI still running when that wait ends MUST stop it with a non-zero exit that names the wait and the command that waits longer.
- A PR whose required check's Actions run has sat queued or pending over an hour it MUST cancel and rerun once (`gh run cancel`, `gh run rerun`), say so, and refuse until that run ends; a run that stalls again after its rerun it MUST name as blocking the PR, with no second rerun. The sweep does the same.
- It MUST refuse a PR closed unmerged.
- When it refuses, it MUST say why and change nothing but the update and the rerun above.
- It MUST NOT merge again a PR already merged outside sdlc.
- After the merge, or on a PR found already merged, it MUST close each bead the PR closes whose clauses are all ticked, fast-forward main, and in sdlc's own repo refresh the installed plugin.
- When the PR's body leaves one of the bead's acceptance clauses unticked, as one only a deploy can make true, the merge MUST keep that bead open instead, print the clause, comment it once on the bead and end the claim on it, as a newer PR that leaves the same clause unticked does with no second comment. A PR that closes several beads holds open only those whose own box it leaves unticked; a clause two of them share word for word, ticked once and unticked once, holds both, as the body does not say whose box is whose. A later sweep MUST NOT close that bead for its merged PR or start a builder on it, however long ago the PR merged, and MUST say what it waits for; the bead closes when a person closes it, or when a newer PR that ticks every clause merges, and one closed and then reopened MAY be built again. The clauses are those the bead holds now: one the body lacks, as one reworded or added since the PR was written, counts as unticked, and once a merged PR's wait is on the bead, no rewording lets that PR close it (sdlc-r0by; `TestScenarioSweepKeepsRewordedBead`). A Replay line does not count, as the sweep runs it before the merge (sdlc-6fht; `TestScenarioMergeKeepsBeadOverUntickedClause`, `TestScenarioMergeClosesBeadBesideUntickedOne`).
- A merge, a sweep or the session-start report MUST NOT close a bead labelled `hold` for its merged PR. It MUST keep the bead open as over an unticked clause, naming the label as what it waits for, and no later sweep builds it. Once the label is off, the report or a sweep closes the bead while the PR is among those they read; after that a person closes it (sdlc-r0by; `TestScenarioMergedHeldBeadStaysOpen`).
- When bd keeps a bead the PR closes open over an open blocker or child, `sdlc merge` MUST leave it open, print one line that names that work and exit 0, never closing it with `--force`; a sweep MUST report the PR as merged, with that line. Once that work closes, the session-start report or a sweep closes the bead, while the PR is among those merged in the last 14 days, which they read. Any other step that fails after the merge still exits 1 from `sdlc merge`, and follows `merged; ` in the sweep's line (sdlc-ke3m; `TestScenarioMergeKeepsBlockedBead`, `TestScenarioSweepMergesPRWithBlockedBead`).
- One of those steps failing MUST NOT stop the others.

So that: "dk's attention": a green, answered PR merges without dk, even when other merges put it behind main, and only a PR he reviews reaches him, after its bot.

**R15.** `sdlc ship`, when called, MUST push the branch and open its PR in one call:

- Given `--commit <file>`, it MUST first commit what is staged with that file's message.
- Given `--commit` with nothing staged, it MUST refuse and commit nothing.
- It MUST refuse while a tracked file has a change the push would not carry: unstaged, or staged without `--commit`.
- It MUST refuse without `--closes <bead>` or `--closes none`.
- It MUST refuse a title that is not in the house style.
- A PR body MUST be written once, for dk, in plain English, from the bead and the diff: what changed, the requirements it meets, and each acceptance clause ticked with its proof.
- Before it pushes, it MUST refuse a body that lacks one of the bead's acceptance clauses.
- When it has pushed, it MUST print the commit's line, the files left uncommitted and the PR's next step.
- It MUST NOT wait for CI or a review.
- Run again on a branch whose PR is open, it MUST push to that PR.
- Run again on such a branch with a body, it MUST check the body the same way and replace the PR's body.
- For a PR that closes a bead, its Pre-push review section MUST hold one line on the build: each model that built the branch, the working time and the cost at list price, from the Claude Code transcripts of the work on the branch, and "not measured" for what they do not give. dk's waits and ship's own reads, whose costs have lines of their own, MUST NOT count (sdlc-6bbp; `TestScenarioShipSaysWhatBuiltIt`).
- The Pre-push review section MUST hold one line naming the sdlc release that shipped the PR, `shipped by dk-sdlc r<number>-<commit>`, and `sdlc --outcomes` MUST name it on that PR's line, so dk can tell whether a change to sdlc made later PRs better or worse. Each merge to sdlc's main is a release, numbered by its PR; a build that is none gives its commit alone (`TestScenarioShip`, `TestPRLinesNameTheRelease`).
- When a bead the PR closes has the label `dk-reads`, for a merge dk has said he wants to read first, the PR's body MUST open with a line that says not to merge, at the first ship and at each later one, so `sdlc merge` and the sweep leave the PR for dk until his go (R14). A do-not-merge line the body already opens with stands in its place.
- When the body it ships has an unticked line that marks a decision as dk's (R14), it MUST put the label `dk-reads` on the PR, making the label in a repo that lacks it, and say so. A label GitHub does not take stops nothing, as the line holds the PR by itself (`TestScenarioShipHoldsForDKDecides`).

So that: "dk's attention": one call ships without walking git by hand, and every PR body reads the same way for dk.

**R27.** `sdlc start <bead>`, when called, MUST print the bead, claim it, and make its branch from origin/main named `<bead id>-<a few words of its title>`, in one call. It MUST check the branch out in the worktree `.claude/worktrees/<branch>`, never in the main checkout, and print the worktree's path. When that branch already exists, it MUST take it up there and keep its commits. It MUST refuse, and change nothing, when the checkout or the branch's worktree has uncommitted changes, the bead is closed, or another has claimed it.

So that: "dk's attention": one call replaces the five steps sessions did by hand, and a session never puts its branch in the shared checkout.

**R29.** Before it pushes, `sdlc ship` MUST test the clauses the PR body ticks:

- It MUST run, without -short, each test the ticked clauses name, and refuse on red.
- It MUST then run each such test added or changed on the branch against origin/main with the branch's test files, and refuse one that passes there, naming it as under-specified, unless `--despite 'tests: <why>'` declines it. A later ship MUST skip one an earlier ship of the branch judged, red or declined, whose lines have not changed since (R40).
- A run that cannot start refuses nothing and says so.
- In a repo that lists its stated tests (R81), R82 tests the ticked clauses in place of the bullets above.

So that: "lands as meant": a PR's clause tests ran on its branch and fail without the change.

**R81.** (adds) A repo MAY list its stated tests in a `## Tests` section of its AGENTS.md, one bullet for each kind of test: a glob of its test files, from the repo root, and the command that runs them, which takes the files' paths as its last arguments. sdlc MUST read that list wherever it would otherwise assume Go, MUST name no language, runner or test framework in `cmd/sdlc/`, and MUST behave as before in a repo that lists none.
(source: dk: 316372acdf8b, for each repo stating its test command and test files; the Tests section and its bullet form: mine)

So that: "lands as meant": a builder and a ship in a Python or dbt repo prove the change with that repo's own tests. Check: a scenario of `sdlc ship` in a repo with a Tests section and in one without.

**R82.** (changes R29) In a repo that lists its stated tests (R81), a ticked clause names a test file in backticks, and `sdlc ship` MUST run each named file with the command its glob lists, without -short or its like, and refuse when a run fails or a named file does not exist. A clause names a file by its path from the repo root (`tests/test_x.py`) or by its bare name (`test_x.py`), which stands for each listed file in the repo with that name; either MAY carry a test after it (`test_x.py::test_name`), and the whole file still runs. A bare name that matches the last part of a glob, unless that part is only wildcards, but no file in the repo is a file that does not exist. No other form counts: a test's name alone or part of a path runs nothing. It MUST then run each such file that the branch adds or changes on a worktree of origin/main holding the branch's copy of it, and refuse a file whose run passes there, naming it as under-specified, unless `--despite 'tests: <why>'` declines it; a later ship skips a file an earlier ship of the branch judged whose lines have not changed since (R40). A run's exit status is its verdict. A run that cannot start refuses nothing and says so. A repo that lists none is tested as R29 says today.
(source: dk: 316372acdf8b, for the test-proof check working outside Go; file-level judging: mine; the forms of name: mine, sdlc-pyx5.4)

So that: "lands as meant": a PR in any repo ships only when its clause tests fail without the change. Check: `TestScenarioShipRunsClauseTests` and a sibling scenario with a Tests section.

**R89.** (adds) Before make check, `sdlc ship` MUST run the simplify skill in its cut mode on opus, capped at $1, when the branch's diff against origin/main adds 25 code lines or more since the commit last simplified, and commit what it cuts as "refactor: simplify cuts <n> added lines". The run MUST work in a scratch worktree of HEAD, and one that fails, times out or changes nothing MUST leave the branch and its worktree as they were, files others wrote there during the run included; when make check fails after a cut, ship MUST reset the simplify commit and run make check again, and when make check does not run on a cut (`--no-check`, a check left to CI behind the test lock, no Makefile), ship MUST NOT push the cut. Dropping a cut MUST keep any uncommitted edit made since the ship began, and ship MUST then stop and say so, since make check would read what the push does not send. The Pre-push review section MUST carry a simplify line: what the branch's runs cost and how many of its added code lines they cut, or why no run cut.
(source: dk, 2026-12-20: "agents can write bloated code, which is why i'm seeking to reinforce the /simplify reviews", and "I doubt haiku is up to doing a good simplify pass"; the seam, the 25-line floor, the commit and the line's form: mine, sdlc-4uqt.1)

So that: "bloat": the code a PR adds beyond its task is cut before review and merge. Check: `TestScenarioShipSimplifies`, a ship with a fake claude that cuts a helper.

**R84.** (adds) A lintbrush review file MAY list, under `paths:` in its frontmatter, git glob pathspecs of the changed files it reviews; such a file is a specialist, and its `model:` names the model that reads it. sdlc MUST learn every specialist from the installed lintbrush's files and MUST name no language or specialty in `cmd/sdlc/`.
(source: dk: 316372acdf8b)

So that: "lands as meant": a new specialty is one lintbrush file, and sdlc's engine does not grow with it. Check: a grep of `cmd/sdlc/*.go` outside tests finds no specialist's name.

**R85.** (adds) Before the push of a branch rated medium or high, `sdlc ship` MUST run each specialist whose `paths:` match a file the branch changes against origin/main, as its own read beside the pre-push review, on its file's model. The specialist reads on one PR MUST cost at most $1 in all, so none starts when less is left than the dearest one on that PR has cost, and one not run for want of that budget MUST be named in the Pre-push review section. Each specialist MUST get its own line in that section, named `lintbrush:<name>`, in the form `--outcomes` reads, and its P1 and P2 findings MUST refuse the push as the pre-push review's do. A specialist read that fails refuses nothing and says so.
(source: dk: 316372acdf8b for selection by a diff's paths and the $1 cap; dk said: "yes waive it", 2026-12-19, for AGENTS.md's rework gate on this epic; the line's name, the blocking rule and medium or high only: mine)

So that: "lands as meant": a PR that changes Python, dbt or SQL is read by a reviewer told what goes wrong in that code before it merges. Check: a scenario of `sdlc ship` with a fixture lintbrush holding two specialists.
