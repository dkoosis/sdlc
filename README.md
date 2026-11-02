# sdlc

sdlc keeps every Claude Code session pointed at the goal. When a session starts, it prints what we're trying to accomplish, where the work stands and the one next step toward done. Nobody has to restate it.

![How the loop works](docs/loop.svg)

<sub>Source: [`docs/loop.d2`](docs/loop.d2). Re-render with `d2 docs/loop.d2 docs/loop.svg`.</sub>

## The loop

1. **Read.** The engine, `sdlc`, reads four sources: the project's North Star (in the vault, a nug of kind `project/north-star` found through mnemd), the current epic in `bd` (its stage, beads and comments), the checkout in `git` (the branch and any work not committed or pushed), and GitHub (open PRs, their CI and review state).
2. **Report.** It prints a banner at session start, after `/clear` and on demand (`! sdlc`). The banner shows the North Star, the epic and how many of its beads are merged, in review and to build, where the last session left off, and any open PRs. It ends with **one next step**, the stage that step serves and why; the step is always work, never a stage to set.
3. **Act.** The agent and dk take the step: build a bead, open a PR, fix CI or merge.
4. **Record.** What they did lands back in `bd` (closed beads) and on GitHub, so the next session reads it at step 1, and the banner shows the last session's recap. When dk asks, `/sdlc:wrap` reviews what the session changed and asks the alignment question.

The engine is plain rules, with no model: the same facts always give the same step.

## The map

Each epic sits at one of six fixed stages: discover, plan, build, test, ship and learn. SPEC.md R2 gives each stage and the facts the engine reads to place an epic in it. The order is the usual direction of travel, not a one-way pipeline: expect to loop, especially between discovery and planning.

Moves go back as well as forward. Planning often sends an epic back to discovery when the goal turns out unclear, and building can turn up a gap that sends it back to plan. The stage follows the facts, so a move back holds only while the facts support it: the agent or dk moves an epic back by changing the facts. Reopening a bead after learn returns it to build, a merge with beads still open does the same, and clearing the epic's goal returns it to discover. The stage is stored nowhere; the banner reads it from the artifacts each time, so it cannot go stale.

Before a step goes through, the engine checks the checkout and the PRs. Commits not yet pushed go up first. After that, an open PR comes before new beads: fix its CI, answer its review, or merge it. Each PR is rated by how hard it is and goes to the reviewer, if any, who is free and fits the rating (SPEC.md R16, R20, R35); a PR rated high then waits for dk. `sdlc merge <pr>` merges the rest once CI is green, the review its rating calls for is in, and every finding has a reply or a resolution. `sdlc sweep` does this for every open PR while dk is away, one line each.

Pins, inquiries and decisions are not stages of an epic, and not sdlc's. Each is a loop of its own, kept in the vault and used for any of dk's work, software or not, so its skill lives with the vault (`/mnemd:pin`, `/mnemd:inquiry`, `/mnemd:decision`): a pin is captured and triaged later, an inquiry frames a question, researches it and concludes, and a decision records a choice. They meet an epic at the edges: a pin becomes a bug, an inquiry starts an epic, a decision informs a plan.

## The banner

```
▌ ★ sdlc keeps every session and agent pointed at dk's goal: …

◼ The banner tells the truth between epics and across PRs (9/11) sdlc-1sk
  dk can see where each epic stands without asking.
  ▪ discover  ▪ plan  ▪ build  ▫ test  ▫ ship  ▫ learn
  last session (10-06): the finish-line beads are merged, all green …

Other open work
○ session banner shows only what starts the session sdlc-b6j · #155 CI green

⎇ readme-loop · changed files: 1

▶ Next (plan): ask dk sdlc-1sk.6: dk decides whether sdlc's core is finished
  why: it is an open question, and no settled bead can start
```

## Two readers

A bead is written for Claude and a PR for dk; the title serves both, within the length `skills/task/references/title.md` sets (decision cd3e1d8d4f05). A bead's body is fields and bullets, no paragraph longer than two sentences, and each recipe sets its metadata `shape` to 2, which `sdlc --outcomes` reads.

- A task opens with `## Goal` (one or two sentences, then `North Star measure: …`, `Meets: …` naming the epic's requirements by number, and `Not: …`) and `## Givens` (each fact the repo does not state). Its acceptance criteria are one clause a line, each following from a requirement in `Meets:`.
- An epic's Goal is followed by `## Requirements`, what SPEC.md gains or changes when it ships, numbered and worded as SPEC.md will read; then `## Not`, `## Acceptance Criteria`, `## Givens` and `## Implementation Decisions`. Its charter and decision are bd metadata, not lines in the body.
- A bug opens with `Happened:`, `Expected:` and `Meets:`, then `## Steps to Reproduce`.
- A PR is written once, in plain English: what changed, `Meets:`, and the bead's acceptance clauses word for word, each ticked with its proof.

`bd lint` requires a task's Acceptance Criteria, and `sdlc ship` refuses a PR body that lacks one of its bead's clauses.

## Using it

- Install: `claude plugin marketplace add dkoosis/sdlc`, then `claude plugin install sdlc@sdlc`. That is the whole install. Every session then shows the banner, `sdlc` is on the Bash tool's PATH, and the skills are typed `/sdlc:<name>`; `/sdlc:help` says which one fits and where each artifact lives. The marketplace also lists loto.
- The plugin runs from a copy in Claude Code's plugin cache, and it stays current without dk. Only merged work is installed: `sdlc ship` bumps the version of each plugin its branch changes, and after a merge, by an agent or by dk on GitHub, the report at the start of the next session refreshes every marketplace and updates and enables each plugin whose version moved; `/reload-plugins` loads it at once. The sdlc manifest names no version, so its commit is the version. The plugin's copy is the only sdlc: there is no `make install`, and the banner names any other `sdlc` on PATH, and stops nothing, which would shadow the plugin's and go stale.
- `/sdlc:sweep` runs the sweep in the background, relays each line it prints to dk as it comes, and ends the turn; the session is woken with the sweep's closing lines when it ends, and with a PR's new step when one changes.
- `bin/sdlc` builds the engine into `.bin/` when the source is newer (it needs Go), then runs it.
- `make check` runs vet, lint (with `dupl` for Go clones), the unit tests, the build and two ceilings (`budget`: the always-on bytes and the Go dependencies), with no network. `make audit` runs every test, the end-to-end scenarios too; CI runs it daily on main, and `workflow_dispatch` runs it on demand.
- `sdlc mutate` reports the tests no mutant needs: it negates each `if`, one at a time, in a copy of HEAD, and a test that was never the only one to fail is a finding for a reader; it deletes nothing. After the clean runs, the `-short` runs get half of what is left; the tests `-short` skips run after them, on the mutants one test alone killed. A daily draw does not reach every `if`, so there a test is named only after three kills, and one that time left unsettled is counted and not judged. `.github/workflows/mutate.yml` runs it for 30 minutes on the daily audit's schedule and on a push that adds 100 or more test lines, and prints its findings in the run's summary. It needs no flags in any Go repo, and it is not part of `make check`. A package that imports another package of this repo holding `if`s is left out and says so: mutants run only on their own directory's tests, so it cannot tell which of its tests guard that other code.
- `sdlc --outcomes` measures whether changes hold, review is worth its cost, and sessions start the right work. It prints, in order:
  - the last 50 merged PRs and whether each was reworked within 14 days, reverted or blamed by a bug fix, with the rework rate for each rating level;
  - for each reviewer (each bot, the Claude review, pi, the pre-push review), over the last 20 merged PRs it reviewed, its findings, how many a later commit addressed and what share (its addressed rate), how many a reply declined, and its dollars per addressed finding; 20 PRs, so a bot that spends its quota in a day is still measured on 20;
  - `pre-push+test` beside `pre-push`: the pre-push review of a medium or high Go diff reads a scratch copy of the branch and proves a suspected P1 or P2 by running a test there, a trial with its own line, findings with a failing test counted, kept if its cost per addressed finding is at or under the read-only figure from the trial's start after 10 PRs (`REVIEWERS.md`);
  - codex's trial back in the rotation: the same count on only the PRs since it returned, against the 5 it is judged on (`REVIEWERS.md`);
  - each bug fix and the PR it blames: a fix is a merged PR titled `fix: …` or one that closed a bug bead; the PR, merged within 14 days before, wrote a code line the fix deleted or changed; tests, docs, comments and whitespace blame no one;
  - each reviewer's escape ratio: its addressed findings over those plus the escapes on PRs it reviewed;
  - agy's paired read, over the last 20 of the last 50 merged PRs that had one: its findings, how many Claude's read did not make, and each one a later commit addressed;
  - for each simplify read, haiku's and agy's, its suggestions and cost over the last 20 merged PRs whose body has its line (a trial: `sdlc ship` has haiku, then agy, list what a diff of 25 or more code lines could cut, and changes nothing);
  - every handoff sessions once wrote and whether the next session took the step its `next:` named;
  - each checked bot's pace: its share of quota used against the share of its month gone;
  - last, a line for each North Star measure, over the last 30 days and the 30 before.

## Where things are

- `SPEC.md`: the spec.
- `AGENTS.md`: how agents work here, and what a reviewer checks.
- `REVIEWERS.md`: the review bots: what each costs, how each is asked, where each is switched off, and the rating table.
- `cmd/sdlc/`: the engine; `bin/sdlc` runs it.
- `skills/`: one folder for each thing sdlc writes or does that needs judgment, and one for each `sdlc` command dk invokes, so he types `/sdlc:<name>` for everything. The folder name is the skill name (`skills/epic/` is `/sdlc:epic`), one level deep, because Claude Code loads plugin skills only there. Each holds its recipe (`SKILL.md`), what good looks like (`references/exemplar.md`) and any forked template in `assets/`, citing its source. Steps where the same facts always give the same action stay in the engine.
- `.claude-plugin/`, `hooks/hooks.json`: the plugin and its two hooks: the banner at session start, and the guard before Read, Grep and Bash. `hooks/tidy.ts` is its mod: in an interactive session it runs `sdlc wrap --tidy-only --unattended` once no turn has run for `quietMinutes` (default 10), and again, with no fetch, at the session's end; `claude plugin test .` runs its tests.
- `~/.config/git/hooks`: the global git hooks, which every repo on dk's machine runs through the global `core.hooksPath`. sdlc owns them: a change to them is a bead here. They were installed from `sdlc-old`, now retired, and the installed copy is the only current one: this repo holds no source or installer for them, so a change is made in place and its PR body shows the diff. `globalhooks_test.go` runs a commit through them.
- `.beads/`: the epics and beads.
