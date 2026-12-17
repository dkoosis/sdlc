# sdlc

sdlc keeps every Claude Code session pointed at the goal. When a session starts, it prints what we're trying to accomplish, where the work stands and the one next step toward done. Nobody has to restate it.

![How the loop works](docs/loop.svg)

<sub>Source: [`docs/loop.d2`](docs/loop.d2). Re-render with `d2 docs/loop.d2 docs/loop.svg`.</sub>

## The loop

1. **Read.** The engine, `sdlc`, reads four sources: the project's North Star (in the vault, a nug of kind `project/north-star` found through mnemd), the current epic in `bd` (its stage, beads and comments), the checkout in `git` (the branch and any work not committed or pushed), and GitHub (open PRs, their CI and review state).
2. **Report.** It prints a banner at session start, after `/clear` and on demand (`! sdlc`). The banner shows the North Star, the epic and how many of its beads are merged, in review and to build, where the last session left off, and any open PRs. It ends with **one next step**, the stage that step serves and why; the step is always work, never a stage to set.
3. **Act.** The agent and dk take the step: build a bead, open a PR, fix CI or merge.
4. **Record.** What they did lands back in `bd` (closed beads) and on GitHub, so the next session reads it at step 1, and the banner shows the last session's recap. When dk asks, `/sdlc:wrap` reviews what the session changed and how it went, and fixes its costliest cause.

The engine is plain rules, with no model: the same facts always give the same step.

## The map

Each epic sits at one of six fixed stages: discover, plan, build, test, ship and learn. SPEC.md R2 gives each stage and the facts the engine reads to place an epic in it. The order is the usual direction of travel, not a one-way pipeline: expect to loop, especially between discovery and planning.

Moves go back as well as forward. The stage is stored nowhere (R3): the banner reads it from the facts each time, so the agent or dk moves an epic back by changing the facts, such as reopening a bead or clearing the epic's goal.

Before a step goes through, the engine checks the checkout and the PRs. Commits not yet pushed go up first. After that, an open PR comes before new beads: fix its CI, answer its review, or merge it. Each PR is rated and routed to one reviewer (SPEC.md R16, R20, R35); `sdlc merge <pr>` merges it when it is ready (R14), and `sdlc sweep` does this for every open PR while dk is away (R18).

Pins, inquiries and decisions are not stages of an epic, and not sdlc's. Each is a loop of its own, kept in the vault and used for any of dk's work, software or not, so its skill lives with the vault (`/mnemd:pin`, `/mnemd:inquiry`, `/mnemd:decision`): a pin is captured and triaged later, an inquiry frames a question, researches it and concludes, and a decision records a choice. They meet an epic at the edges: a pin becomes a bug, an inquiry starts an epic, a decision informs a plan.

## The banner

```
▌ ★ sdlc keeps every session and agent pointed at dk's goal: …
  Last time (11-12): the banner's North Star comes from the folder's page …
▶ plan · sdlc-1sk.6 needs dk, no other bead can start  →  ask dk sdlc-1sk.6:
  dk decides whether sdlc's core is finished
```

That is what dk sees at session start: the ★, the last recap (else the page's Standing line) and the next step, read as a calculation: its stage and the state sdlc saw, an arrow and the step. `sdlc` prints the whole report, each epic and its counts, other open work, the branch and the open PRs, above the same ▶ lines.

## Two readers

A bead is written for Claude and a PR for dk; the title serves both, within the length `skills/task/references/title.md` sets (decision cd3e1d8d4f05). A bead's body is fields and bullets, no paragraph longer than two sentences. Each shape is its skill's: `skills/task`, `skills/epic` and `skills/bug` for beads, `skills/ship` for the PR, which `sdlc ship` refuses when it lacks one of its bead's acceptance clauses.

## Using it

- Install: `claude plugin marketplace add dkoosis/sdlc`, then `claude plugin install sdlc@sdlc`. That is the whole install; the first session's hook then writes the launcher `~/.local/bin/sdlc` (below). Every session then shows the banner, `sdlc` is on the Bash tool's PATH, and the skills are typed `/sdlc:<name>`; `/sdlc:help` says which one fits and where each artifact lives. The marketplace also lists loto.
- The plugin runs from a copy in Claude Code's plugin cache, and it stays current without dk. Only merged work is installed: `sdlc ship` bumps the version of each plugin its branch changes, and after a merge, by an agent or by dk on GitHub, the report at the start of the next session refreshes every marketplace and updates each plugin whose version moved, and a plugin dk disabled stays disabled; `/reload-plugins` loads it at once. The sdlc manifest names no version, so its commit is the version. The plugin's copy is the only sdlc: there is no `make install`, and the banner names any other `sdlc` on PATH, and stops nothing, which would shadow the plugin's and go stale. Claude Code deletes an old copy while sessions still have its `bin/` on PATH, so the session hook writes a launcher at `~/.local/bin/sdlc` that runs the copy installed now, or, with none, says how to install it.
- `/sdlc:sweep` runs the sweep in the background, relays each line it prints to dk as it comes, and ends the turn; the background run's exit wakes the session with the sweep's closing lines.
- `bin/sdlc` builds the engine into `.bin/` when the source is newer (it needs Go), then runs it.
- `make check` runs vet, lint (with `dupl` for Go clones), nilcheck (nilaway, so a nil finding stops the ship), deadcode (so a function only a test calls stops the ship), the short tests (`-short`), `dupe` (jscpd, for code copied within production code), the build and two ceilings (`budget`: the always-on bytes and the Go dependencies), with no network once nilaway, deadcode and jscpd are cached. `make scenarios` runs every test, the end-to-end scenarios too, without the race detector; CI runs it after `make check` on each PR that changes code. `make audit` runs them under the race detector with fuzz and vuln; CI runs it daily on main, and `workflow_dispatch` runs it on demand.
- `sdlc health` runs each week, unattended (launchd, `deploy/`; SPEC.md R56). `deploy/` holds one launchd job, `com.dk.sdlc-health`: every 15 min `bin/sdlc-health` runs `sdlc health --due`, which runs the loop check and starts whichever is due of the weekly run (after Sunday 22:00) and the nightly tournament step (after 02:00 each night but Monday's), each once, so Login Items lists one sdlc-health. It reviews each git repo under `~/Projects/*/*` whose main changed: lintbrush's test-altitude, test-effectiveness and bug-audit pass 1 on the changed packages, and arete once per 28 days. It files each P1 and P2 finding as a bead under the repo's open epic "Repo health: weekly review findings land", made when missing; a finding that needs dk's choice is labelled `needs-dk`. It edits no code. When the epic holds a bead to build, Bruce (`skills/bruce/SKILL.md`) starts afterward in that repo if his budget (`--bruce-dollars`) is left; the intended order sets his cap aside before the reviews spend from `--dollars`. It also runs `make northstar-readings` in each repo that has it, keeps the readings in `~/.local/state/sdlc/health/readings.tsv`, and names the repo's worst North Star measure (R62). When the repo has no tournament running, it starts one on the measure with a test bench whose turn it is (R63); `sdlc health --tournaments <repo>` does that step alone, each night but the weekly run's (`--due`). A tournament is an epic, a headless claude that files at least three variant beads, each naming its bet, and one builder for each in its own worktree, told to stop before `sdlc ship`, under `--tournament-dollars` ($100) a week across every repo; what a test bench says it spent on a scoring run (`BENCH_SPENT`) counts under it too, and a tournament whose scoring the week's amount left does not cover is not started, or waits unscored with no variant lost; one a whole week's amount could not score is closed. When the builders stop, it scores each variant and the control, a worktree of the starting commit, on that test bench plain and with `HELD=1` (each run up to 30 minutes), undoes on a variant's branch any change to a path `BENCH_PATHS=1` prints, which its builder was told not to change, and ships through `sdlc ship` only the best held-back score that beats the control's and lowers no other measure's bench score (R64); it writes one measurement comment on the epic, saying whether each variant's bet held and what that means for the code, then closes the other variants' beads and deletes their branches and worktrees. When the control wins, the best variant that beat it and was refused only for another bench's score keeps its branch, and the next tournament on the measure holds one variant that starts from it. Builders may not read the path `HELD_PATH=1` prints. When the winner's PR merges, it writes the winner's bet (the measure, the live reading expected and a date 7 days on) in `bets.tsv` and on the epic, and on that date settles it (R65): held, the change stays; not held, it files a revert bead under the health epic and marks the test bench broken; no tournament starts on a measure while its bet is unsettled. When the worst measure has no test bench, or one marked broken, it starts an epic to build or repair one and Bruce on it, under `--tournament-dollars`, and accepts the test bench only when it scores a named bad past state worse than a named good one and, for a repair, the reverted winner no better than the control (R66). Every tournament's first bead reads outside the repo (the vault's research nugs and the web) before it names variants; when the control won a measure's last two tournaments, it may instead close labelled `measure-in-doubt`, which closes the tournament and puts the measure to dk in health's next question on its measures (R67, R69). The sweep builds no bead labelled `variant`. `sdlc health --dry-run` says what would run and files nothing.
- `sdlc --outcomes` reports whether changes hold and review pays (SPEC.md R30, R36); `sdlc --help` names each part.
- `bin/sdlc rework-bench` is the rework measure's test bench (R72): it replays past PRs with a known escape through the review setup in `$STATE`, at most 30, and prints the share of escapes its findings miss, plus 0.02 a finding beyond three a case, so lower is better, as rework is; `HELD=1` scores the held-back third. `--add` adds the escapes found since the last run. The cases live under `~/.local/state/sdlc/bench/rework/`, never in a repo.
- `bin/sdlc cost-bench` is the cost measure's test bench (R73): it rebuilds four closed beads of sdlc's own repo, each in a scratch copy at its PR's parent, by a builder with the skills and hooks of the setup in `$STATE`, and prints the dollars spent over the beads whose merged PR's tests pass, so lower is better; `HELD=1` scores the four held back. A score costs real dollars, up to $5 a build. `--add` swaps in the newest beads that qualify. The cases live under `~/.local/state/sdlc/bench/cost/`.
- `bin/sdlc lead-bench` is the lead time measure's test bench (R80): the same rebuild on cases of its own, scored by the hours the rebuilds took over the beads whose merged PR's tests pass, so lower is better. A score costs what the cost bench's does. Its cases live under `~/.local/state/sdlc/bench/lead/`.

## Where things are

- `SPEC.md`: the spec.
- `AGENTS.md`: how agents work here, and what a reviewer checks.
- `REVIEWERS.md`: the review bots sdlc asks: how each is asked, how its answer arrives, its limit notice, and the rating table.
- `cmd/sdlc/`: the engine; `bin/sdlc` runs it.
- `skills/`: one folder for each thing sdlc writes or does that needs judgment, and one for each `sdlc` command dk invokes, so he types `/sdlc:<name>` for everything. The folder name is the skill name (`skills/epic/` is `/sdlc:epic`), one level deep, because Claude Code loads plugin skills only there. Each holds its recipe (`SKILL.md`), what good looks like (`references/exemplar.md`) and any forked template in `assets/`, citing its source. Steps where the same facts always give the same action stay in the engine.
- `.claude-plugin/`, `hooks/hooks.json`: the plugin and its two hooks: the banner at session start, and the line that tells a Fable lead to delegate, before each tool call (R60).
- `~/.config/git/hooks`: the global git hooks, which every repo on dk's machine runs through the global `core.hooksPath`. sdlc owns them: a change to them is a bead here. Their source is in the cc-plugins repo, under `user-hooks/git/`, and `bash user-hooks/install.sh` there installs them. This repo holds no source or installer for them: the change itself is a PR to cc-plugins. `globalhooks_test.go` runs a commit through them.
- `.beads/`: the epics and beads.
