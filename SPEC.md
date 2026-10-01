# sdloop: spec

MUST, SHOULD and MAY are used as in RFC 2119. A requirement keeps its number for good; a retired number is not reused.

## Purpose

sdloop is our second attempt at an SDLC. The first, the `sdlc` repo, gathered good stages, artifacts and techniques, but nothing kept the work oriented from session to session or agent to agent, and it grew into machinery nobody could follow. sdloop replaces it.

An SDLC is a state machine with a goal. At the start of every session, an agent should know, without dk restating it, what we are trying to accomplish, where things stand, and which step moves us toward the goal. A handoff alone is memory without a map; sdloop is the map.

## Non-goals

- A pipeline. Work moves back as well as forward (R3).
- An engine that decides or acts. It proposes; the agent and dk decide (R8).
- Loops for the project and for the single bead. Projects, epics and beads each have a goal, shaping, a breakdown, a build and a check, but we build for the epic first and extend up or down only when use shows the need.
- Carrying sdlc over whole. A piece comes across only when it earns its place.
- False precision in alignment (R10).

## Prior decisions

- The unit is the epic.
- The stages are fixed at six. Inside each, the techniques, tools and artifacts vary with the situation, and new ones can come in without changing the map.
- The `sdlc` repo's control model (`plugins/sdlc/control-model.yaml`), its exemplars and its playbooks are the stock we draw from, one piece at a time.
- The North Star lives in the vault, our memory substrate.
- The first epic was the banner telling the truth about one epic, used on sdloop itself. It is closed.

## Requirements

### The map

**R1.** An epic MUST be in one of six stages, in this order:

```
Discover → Plan → Build → Test → Ship → Learn
```

Check: `bd state <epic> stage` prints one of the six; `stages` in `cmd/sdloop/next.go`.

**R2.** A stage MUST count as done only when its line here holds:

| Stage | Done when… |
|---|---|
| Discover | we know *why*: the goal, and the North Star measure it moves |
| Plan | we know *what* and *how*: acceptance criteria, broken into beads |
| Build | it *works*: the acceptance tests pass |
| Test | someone else *agrees*: review done, findings answered |
| Ship | it's *live*: merged |
| Learn | the next session can *carry on*: alignment checked, handoff written |

Check: `TestNext` and `TestNextPR` hold one exit rule per stage; `TestWrapHandoff` and `TestWrapRefusesBlankAnswers` hold Learn's.

**R3.** An epic MAY move back a stage as well as forward: planning can send it back to discovery. Every move, forward or back, MUST be recorded with a one-line reason, so the loops are visible.

Check: `bd set-state <epic> stage=<name> --reason "…"` is the only way a stage is set, and each call leaves an event on the epic.

**R4.** When the facts support a stage move, the move MUST be made and its reason recorded without asking dk. Where a move commits something hard to undo, dk MUST be asked first (decision rule 2).

Check: review of the recorded reasons; `TestNext` shows the engine proposing a move the facts support.

### The plan

**R5.** Each piece of a plan MUST be either settled (an agent can build it without guessing) or open (it has a named question). Readiness is per piece, not all or nothing: settled pieces MUST move forward while open ones wait.

Check: `bd ready` lists settled beads while a sibling is still open.

**R6.** An open question MUST go to dk, as a child bead labeled `needs-dk`, so problems are fixed as far upstream as possible.

Check: `bd list --label needs-dk`; `TestNext` has the engine name the question as the next step.

### The engine

**R7.** The engine MUST be a small, mostly deterministic tool that reads:

- the goal: the project's North Star, and the epic's goal and acceptance criteria;
- the state: each epic's stage, its artifacts and beads, and code health and activity (Snipe, Git, GitHub);
- the handoff: the last session's context and its likely next step.

Check: `TestBanner`, `TestBannerPRsAndNotes` and `TestLastHandoff`; the tests run with no model and no network. Snipe is not read yet (Q2).

**R8.** The engine MUST propose one or two next steps, each with its reason and the stage it serves. It MUST NOT take the step: the agent and dk decide.

Check: `TestNext`; the report's `▶ Next (<stage>): …` and `why:` lines.

### Alignment

**R9.** When an epic moves stage, alignment MUST be checked upward (does the epic still serve the North Star?) and downward (do its beads add up to the epic?).

Check: `TestNextAligns`; the report's `ask:` line at a move.

**R10.** Each epic MUST say which North Star measure it means to move. Alignment is partly calculated and partly judgment, and SHOULD be directional, not falsely precise.

Check: `TestNextAligns` has the engine stop a move when the epic's goal names no measure.

### Where things live

**R11.** An epic's state MUST live on its bead: the stage is set with `bd set-state <epic> stage=<name> --reason "…"` and read with `bd state <epic> stage`; a handoff is a comment; an open question is a child bead labeled `needs-dk`.

Check: `bd state <epic> stage` and `bd comments <epic>` show them; `TestWrapHandoff`.

**R12.** The report MUST show as a banner at session start, after `/clear` and on demand, in the house palette. The stage strip uses `▪` for done (sage) and current (gold, name in bold), and `▫` for not started.

Check: `TestBanner`; `hooks/hooks.json` runs it at SessionStart; `bin/sdloop` prints it on demand.

**R13.** The North Star MUST be read from `<vault>/projects/<owner>/<repo>/NORTH_STAR.md`, and the banner MUST show its ★ headline.

Check: `TestBanner`; the first line of `bin/sdloop`.

### Shipping and merging

**R14.** `sdloop merge <pr>`, when called, MUST merge the PR only if CI is green, every review finding has a reply or a resolution, and the PR is not one dk reviews (the spec, the gate or what steers agents). Otherwise it MUST say why and change nothing. After the merge it MUST fast-forward main.

Check: `TestMergeRefusal` has one row for each refusal and for the merge.

**R15.** `sdloop ship`, when called, MUST push the branch and open its PR in one call. It MUST refuse without `--closes <bead>` or `--closes none`, and refuse a title that is not in the house style. The PR's body MUST carry the bead's Story and Acceptance Criteria. Run again on a branch whose PR is open, it MUST push to that PR.

Check: `TestPRBody` and `TestTitleFault`.

## Decision rules

**Aim at the target.** We are here to get something done. Show what good looks like and how to make it (an exemplar and a recipe), and trust the agents to work toward it.

Each rule answers a decision that comes up while working. They are judgment, so their check is review (`AGENTS.md`, Review) and whether changes hold (`bin/sdloop --outcomes`).

1. **Is this done?** When the acceptance criteria are met, as shown by a test of the outcome, and it will hold without a follow-up fix. Spend effort in proportion to risk.
2. **Should I ask dk?** Decide yourself when the choice is reversible and supported by the facts, prior decisions and dk's stated values. Ask when it's hard to undo or spends money, and bring options, trade-offs and a recommendation.
3. **Script, model or dk?** Use the cheapest method that gives an equally good result: script first, then model, then dk.
4. **Something went wrong. What do I change?** Change what allowed it: the program, the data, the instruction or the exemplar. Then delete whatever the fix makes unnecessary.
5. **How do I write a spec, prompt or task?** Describe the target directly: what good looks like, with an example, and how to get there.
6. **Should I add this step, check or part?** When it clearly pays for itself and dk can still hold the whole thing in mind.
7. **Where does this go?** Somewhere the next session can read it.

## Open questions

**Q1.** How are the North Star measures instrumented?

**Q2.** How does Snipe become an input to the engine (R7)?
