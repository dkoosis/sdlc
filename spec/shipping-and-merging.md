# Shipping and merging

**R14.** `sdlc merge <pr>`, when called, MUST merge the PR only when it is ready, and then finish what the merge closes:

- It MUST merge only if CI is green, the PR has every commit on main, the review its rating calls for is done (R16), and every review finding has a reply or a resolution.
- A PR behind main and otherwise ready it MUST bring up to main (`gh pr update-branch`), wait for its head to move and for the CI on the new head (a new head that shows no CI once that wait ends, though the old head had some, it MUST close and reopen once, since GitHub at times fires no event for the update and only a reopen starts the required checks), and judge it again, up to three times; an update that fails, or CI that fails on the new head, MUST stop it with a non-zero exit that names the cause.
- A sweep MAY meet the bring-up-to-main clause for several PRs on one CI run, a batch: it takes only PRs this rule would merge but for being behind main, with no replay due and no local commits their heads lack, so a PR left for dk, with a finding unanswered or with a conflict stays out; merges their heads onto main in PR order, leaving out one that conflicts there, pushes that as one draft PR, `sdlc-batch`, and waits for its CI. Once that CI is green on the batch's own head and main has not moved, each PR's code has run on main as it will be when it merges, so it MUST land each in that order as this rule does, under its own title, closing its beads, and read each again first, stopping at one that changed. When the batch's CI fails or does not finish, it MUST merge none of them as a batch and give each the one-at-a-time path above, which finds the failing one. It closes the batch's PR either way (sdlc-yyya).
- It MUST NOT merge a PR a review left for dk (R35) until he says go: `sdlc merge <pr> --dk '<his words>'` posts his words on the PR as `dk said go on <reason>: …` for the one reason its refusal names, so a second reason refuses the merge in turn; a later read takes only such a comment by the PR's author or the repo's owner as his go, not a resolved thread, on that reason alone, and a pre-push finding for dk stays in the PR body through every later read, one that failed included.
- A PR whose CI still runs it MUST wait for, up to `--wait` (30 minutes unless set; 0 waits not at all), and then judge it again, so no caller polls it; a head that shows no check within two minutes it MUST refuse then, as no CI started; CI still running when that wait ends MUST stop it with a non-zero exit that names the wait and the command that waits longer.
- A PR whose required check's Actions run has sat queued or pending over an hour it MUST cancel and rerun once (`gh run cancel`, `gh run rerun`), say so, and refuse until that run ends; a run that stalls again after its rerun it MUST name as blocking the PR, with no second rerun. The sweep does the same.
- It MUST refuse a PR closed unmerged.
- When it refuses, it MUST say why and change nothing but the update and the rerun above.
- It MUST NOT merge again a PR already merged outside sdlc.
- After the merge, or on a PR found already merged, it MUST close the beads the PR closes, fast-forward main, and in sdlc's own repo refresh the installed plugin.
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

So that: "deployment frequency": one call ships without walking git by hand, and every PR body reads the same way for dk.

**R27.** `sdlc start <bead>`, when called, MUST print the bead, claim it, and make its branch from origin/main named `<bead id>-<a few words of its title>`, in one call. It MUST check the branch out in the worktree `.claude/worktrees/<branch>`, never in the main checkout, and print the worktree's path. When that branch already exists, it MUST take it up there and keep its commits. It MUST refuse, and change nothing, when the checkout or the branch's worktree has uncommitted changes, the bead is closed, or another has claimed it.

So that: "deployment frequency": one call replaces the five steps sessions did by hand, and a session never puts its branch in the shared checkout.

**R29.** Before it pushes, `sdlc ship` MUST test the clauses the PR body ticks:

- It MUST run, without -short, each test the ticked clauses name, and refuse on red.
- It MUST then run each such test added or changed on the branch against origin/main with the branch's test files, and refuse one that passes there, naming it as under-specified, unless `--despite 'tests: <why>'` declines it. A later ship MUST skip one an earlier ship of the branch judged, red or declined, whose lines have not changed since (R40).
- A run that cannot start refuses nothing and says so.
- In a repo whose AGENTS.md lists its stated tests, a ticked clause names a test file by its path from the repo root in backticks, matching a listed glob, and ship MUST run it with that glob's command, its path appended, from the repo root: exit 0 passes, any other exit fails, and a named file the repo does not have refuses the push. Red before green runs each such file the branch adds or changes the same way on origin/main (sdlc-pyx5.2). A repo that lists none is tested as above.

So that: "rework": a PR's clause tests ran on its branch and fail without the change.
