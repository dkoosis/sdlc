# Sweep

**R18.** `sdlc sweep`, when called, works through the open PRs, then the beads:

- It MUST give each open PR the step `sdlc merge` and the report give it: merge it, ask the reviewer R35 names, have a builder rebase it onto main when it conflicts, fix its CI when it fails, or answer its findings (twice at most), bring a PR behind main up to date (`gh pr update-branch`) and, once its CI has run, give it its step again, skip a draft, or leave it for dk.
- A PR that needs a builder's fix MUST get it only once every other PR has had its step, so a green PR merges first; a conflict found while bringing it up to main gets its rebase at once, as putting it off would bring it up again. In a timed sweep, the opening pass MUST give such a PR one round of fixes and not wait for its CI; the sweep comes back to it as it does to a PR it shipped. A PR whose CI keeps failing so holds up neither a merge nor a build (sdlc-vejz; `TestScenarioSweepFailingCIHoldsUpNothing`).
- In a timed sweep, the opening pass MUST NOT wait for the CI of a PR it brought up to main, or of a batch it pushed: it builds, and comes back to them as to a PR it shipped, and a batch lands on that same CI run (sdlc-neyr; `TestScenarioSweepBuildsWhileBringUpCIRuns`, `TestScenarioSweepBuildsWhileBatchCIRuns`).
- It MUST then build the beads the report would name next, several at once as R76 says, each through to a PR, within its limits on beads, minutes and dollars.
- It MUST NOT merge a PR whose local branch holds commits its head lacks, or a local branch it cannot compare with its head, and MUST say so in the PR's line.
- When no bead is left to build, it MUST wait for the CI of each open PR in another of dk's repos that closes one of its beads, then run `sdlc merge` on it from that repo's checkout beside this one, which closes the bead here, and go on to the beads it held; a PR with no such checkout, or that merge refuses, it MUST name and leave (sdlc-paeb).
- It MUST NOT build a bead that waits on a question.
- Each builder MUST get `--minutes`, 90 by default, or what `-t` has left if shorter, but never less than 30 minutes, a typical build's time, unless `--minutes` sets less. `-t`'s end MUST be read again just before each start, and no builder starts once it has passed. A stop at a limit the sweep's end cut below `--minutes` MUST NOT count toward stopped twice, but one given 30 minutes MUST; a bead's estimate MUST NOT set its limit or skip it.
- Each builder MUST build on the model its bead's `model:` label names (`model:haiku`, `model:sonnet`, `model:opus` or `model:fable`), else on `--builder`, opus by default, so one sweep mixes models; a `model:` label that names none of these is ignored. Its line MUST name the model it ran on.
- Each builder MUST get `--dollars`, $5 by default. Given `--total-dollars` (or `SDLC_SWEEP_TOTAL_DOLLARS`), it MUST start no builder once less than one builder's cap is left under it, and MUST say so.
- A builder given more than 30 minutes that prints nothing for 30 minutes MUST be stopped with what it started, and the sweep MUST say it went silent and go on; a builder given 30 minutes or less meets its time limit first. This stop MUST keep its work and count as a stop at the time limit does.
- A builder stopped at the time limit MUST leave its changes as a wip commit on the bead's branch and a note on the bead of what it had done; the next builder of that bead MUST start from that branch and be told the note. It MUST NOT build a bead stopped there twice, and MUST name it for a session. A builder fixing a PR stopped there MUST leave its changes as a wip commit on the PR's branch, and the next builder of that PR MUST be told of it; after two such commits it MUST NOT run a builder on that PR, and MUST name it for a session.
- It MUST print one line for each PR and bead: what it did, or why it did not.
- Given an epic's or a bead's id, it works only on that epic or bead (R50), and R48 changes what it does with a bead stopped twice or a PR after two rounds of fixes.

So that: "deployment frequency": PRs and beads move while dk is away, within limits on beads, minutes and dollars.

**R76.** `sdlc sweep` MUST run up to `--builders` builders at once in one repo, 3 by default, each on a bead of a different epic; a bead with no epic counts as its own. It MUST keep one bead of an epic in flight at a time (`busyEpics`, `cmd/sdlc/pick.go`), and MUST start no builder while five run across every repo on the machine (`machineBuilders`, `cmd/sdlc/slots.go`). It MUST print a builder's line, its stop when it left changes, and `sdlc status` MUST stop naming its bead as building, when that builder ends, even while the sweep is on another builder's PR (sdlc-ixe3). A sweep of one id runs one builder (source: Claude recommended: "About five builders in all, because review is the limit"; dk approved filing it ("yes file them", 2026-11-28); epic sdlc-6z12).

Check: `sdlc sweep` with ready beads in three epics prints three Build lines before the first builder ends; `TestScenarioSweepBuilders`, `TestPickBeadOnePerEpic`, `TestScenarioSweepNoSlot`, `TestScenarioSweepWaitsForSlot`, `TestScenarioSweepFixWaitsForSlot` and `TestScenarioSweepBuilderEndsDuringAnotherPR`.

So that: "dk's attention": more beads land per hour of dk's review, not more of his time per bead.

**R78.** A PR that conflicts with main MUST go back to its builder to rebase, retest and ship again, never to dk; R18 already sends a CONFLICTING PR to a builder, and this rule names dk's side of it (`fixPrompt`, `cmd/sdlc/builder.go`) (source: Claude recommended: "A PR that conflicts goes back to its builder, never to dk"; dk approved filing it ("yes file them", 2026-11-28); epic sdlc-6z12).

Check: `fixPrompt` (`cmd/sdlc/builder.go`) for a CONFLICTING PR names a rebase; `TestFixPromptFitsTheWait` and `TestSweepStep`.

So that: "dk's attention": dk never rebases a builder's PR.

**R50.** `sdlc sweep <id>`, given an epic's id, MUST give its steps only to that epic's beads and their PRs, the epic's own check included, and stop when none is left; given a bead's id, only to that bead and its PR. Without an id it MUST work as R18 says. A sweep of one epic stopped and started again MUST NOT build a second time a bead it already shipped (source: dk: 406cd527bb93; dk: 171d5ed9fac0).

So that: "dk's attention": dk hands over an epic, not each bead.

**R48.** In a sweep of one epic, a bead stopped twice, or a PR whose findings are still open after two rounds, SHOULD be escalated to Bruce before dk: one headless Claude run triages it, as the triage skill settles a thing that waits on dk, with tools that let it read anything and change only beads (bd, and sdlc and git commands that change nothing; no Edit, no Write, no push). The triage MAY sharpen the bead, split it, queue it again, or escalate a question to dk as a needs-dk child bead with options and a recommendation. The sweep SHOULD read what it did from bead status and labels only (R24). A bead that stops again after its triage SHOULD be escalated to dk, and the sweep goes on. Each triage run SHOULD be recorded in the run records with its cost and outcome, settled or escalated, and `sdlc --outcomes` SHOULD count them. A sweep with no id is unchanged (source: mine, design 571046e7d3a8).

So that: "dk's attention": an exception an agent can settle never reaches dk.

**R49.** When dk hands Bruce an epic, or the backlog (every ready bead in the repo), Bruce MUST ask every question that is dk's at once, each as a needs-dk bead with its options and a recommendation, start `sdlc sweep <epic>`, relay each line the watch prints to dk, one line each as it comes and not each sweep event: a PR held, a bead stopped or failed, the sweep's end and the status line every 30 minutes, but not a bead building, shipped or merged, which the board above the prompt and `sdlc status` show, when he runs in a session, and end by telling dk that the epic landed, with its PR links, or a question that is his. Bruce SHOULD mail only that closing message, and no milestone, to Trixi, dk's day-runner agent, in a session or headless, with `mnemd capture` tagged `to/trixi` and `from/bruce`, when `mnemd` is on PATH and silently not otherwise, so dk hears it outside a session. Bruce MUST close the epic only when every bead is merged, the epic's acceptance holds on main, what it built has run for real at least once since its merge, shown in its own record, with the close note naming who or what reads its output, and `sdlc status` shows no work stranded; an epic whose work has not run stays open with a comment `kept open until <YYYY-MM-DD>: <what has not run, and when it will>`, and the sweep checks it again on that day (source: dk: 406cd527bb93; dk: 171d5ed9fac0; dk: 780b8879a2bd).

So that: "dk's attention": dk works on the epic, not on its beads.

**R31.** The banner and `sdlc sweep` MUST read the last run on main of check.yml and of each workflow that runs on a schedule, as another repo's daily `audit.yml`. When one is red, the banner's Next MUST be to fix main, with the failing job's name, and the sweep MUST build nothing and say so. While a newer run of that workflow on main has not finished, as the fix's push run after a red scheduled run, the sweep MUST say so and wait for it, then read main again, rather than stop. A read that fails changes neither.

So that: "rework": no bead is built on a red main, and fixing main is the next step.
