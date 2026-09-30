# sdloop

## Purpose

sdloop is our second attempt at an SDLC. The first, the `sdlc` repo, gathered good stages, artifacts and techniques, but nothing kept the work oriented from session to session or agent to agent, and it grew into machinery nobody could follow. sdloop replaces it.

An SDLC is a state machine with a goal. At the start of every session, an agent should know, without dk restating it, what we are trying to accomplish, where things stand, and which step moves us toward the goal. A handoff alone is memory without a map; sdloop is the map.

## The map: six stages

```
Discover → Plan → Build → Test → Ship → Learn
```

| Stage | Done when… |
|---|---|
| Discover | we know *why*: the goal, and the North Star measure it moves |
| Plan | we know *what* and *how*: acceptance criteria, broken into beads |
| Build | it *works*: the acceptance tests pass |
| Test | someone else *agrees*: review done, findings answered |
| Ship | it's *live*: merged |
| Learn | the next session can *carry on*: alignment checked, handoff written |

The stages are fixed. Inside each, the techniques, tools and artifacts vary with the situation, and new ones can come in without changing the map.

It is a state machine, not a pipeline. Work moves back as well as forward: planning can send an epic back to discovery. Every move is recorded with a one-line reason, so the loops are visible.

## The unit: the epic, and it's fractal

Projects, epics and beads each have a goal, shaping, a breakdown, a build and a check. We build for the epic first and extend up or down only when use shows the need.

Readiness is per piece, not all or nothing. Each piece of a plan is either **settled** (an agent can build it without guessing) or **open** (it has a named question). Settled pieces move forward. Open questions go to dk, so problems are fixed as far upstream as possible.

## The engine

A small, mostly deterministic tool. It reads:

- **the goal:** the project's North Star, and the epic's goal and acceptance criteria;
- **the state:** each epic's stage, its artifacts and beads, and code health and activity (Snipe, Git, GitHub);
- **the handoff:** the last session's context and its likely next step.

It proposes one or two next steps, each with its reason and the stage it serves. The agent and dk decide.

## Alignment

At stage transitions, check upward (does the epic still serve the North Star?) and downward (do its beads add up to the epic?). A good North Star has measures that point in a direction, so alignment is partly calculated and partly judgment. Each epic says which measure it means to move. Be directional, not falsely precise.

## Principles

**Aim at the target.** We are here to get something done. Show what good looks like and how to make it (an exemplar and a recipe), and trust the agents to work toward it.

Each rule answers a decision that comes up while working.

1. **Is this done?** When the acceptance criteria are met, as shown by a test of the outcome, and it will hold without a follow-up fix. Spend effort in proportion to risk.
2. **Should I ask dk?** Decide yourself when the choice is reversible and supported by the facts, prior decisions and dk's stated values. Ask when it's hard to undo or spends money, and bring options, trade-offs and a recommendation.
3. **Script, model or dk?** Use the cheapest method that gives an equally good result: script first, then model, then dk.
4. **Something went wrong. What do I change?** Change what allowed it: the program, the data, the instruction or the exemplar. Then delete whatever the fix makes unnecessary.
5. **How do I write a spec, prompt or task?** Describe the target directly: what good looks like, with an example, and how to get there.
6. **Should I add this step, check or part?** When it clearly pays for itself and dk can still hold the whole thing in mind.
7. **Where does this go?** Somewhere the next session can read it.

## Sources

The `sdlc` repo's control model (`plugins/sdlc/control-model.yaml`), its exemplars and its playbooks are the stock we draw from, one piece at a time, when a piece earns its place.

## Settled

- **Stage moves** follow rule 2: the agent moves an epic when the facts support it and records why; dk is asked where a move commits something hard to undo.
- **Where state lives:** on the epic bead. The stage is set with `bd set-state <epic> stage=<name> --reason "…"`, which records each move as an event, and read with `bd state <epic> stage`; handoffs are comments; open questions are child beads labeled `needs-dk`.
- **The view:** a banner at session start, after `/clear` and on demand, in the house palette. The stage strip uses `▪` for done (sage) and current (gold, name in bold), and `▫` for not started.
- **The North Star** lives in the vault, our memory substrate: `<vault>/projects/<owner>/<repo>/NORTH_STAR.md`. The banner shows its ★ headline.
- **First epic:** the banner tells the truth about one epic, used on sdloop itself.

## Open

- Instrumentation for the North Star measures.
- Snipe as an input.
