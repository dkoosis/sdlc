# sdlc: spec

MUST, SHOULD and MAY are used as in RFC 2119. A requirement keeps its number for good; a retired number is not reused.

## Purpose

sdlc is our second attempt at an SDLC. The first, the `sdlc-old` repo, gathered good stages, artifacts and techniques, but nothing kept the work oriented from session to session or agent to agent, and it grew into machinery nobody could follow. sdlc replaces it.

An SDLC is a state machine with a goal. At the start of every session, an agent should know, without dk restating it, what we are trying to accomplish, where things stand, and which step moves us toward the goal. A handoff alone is memory without a map; sdlc is the map.

## Non-goals

- A pipeline. Work moves back as well as forward (R3).
- A report that decides or acts. It proposes; the agent and dk decide (R8).
- Loops for the single bead. A bead has a goal, shaping, a breakdown, a build and a check, as an epic does, but we build for the epic first and extend down only when use shows the need.
- Carrying sdlc-old over whole. A piece comes across only when it earns its place.
- False precision in alignment (R10).

## Prior decisions

- The unit is the epic.
- The stages are fixed at six. Inside each, the techniques, tools and artifacts vary with the situation, and new ones can come in without changing the map.
- The `sdlc-old` repo's control model (`plugins/sdlc/control-model.yaml`), its exemplars and its playbooks are the stock we draw from, one piece at a time.
- The North Star lives in the vault, our memory substrate.

## Requirements

Each section is a file under `spec/`; no two hold the same number.

- [The map](spec/map.md)
- [The plan](spec/plan.md)
- [The engine](spec/engine.md)
- [Alignment](spec/alignment.md)
- [Where things live](spec/where-things-live.md)
- [Shipping and merging](spec/shipping-and-merging.md)
- [Review](spec/review.md)
- [Working while dk is away: Sweep](spec/sweep.md)
- [Working while dk is away: Status, the banner and outcomes](spec/status.md)
- [Working while dk is away: Health](spec/health.md)
- [Working while dk is away: Dependency bumps](spec/dependency-bumps.md)
- [Working while dk is away: Hooks](spec/hooks.md)
- [Working while dk is away: North Star readings and tournaments](spec/tournaments.md)

## Decision rules

**Aim at the target.** We are here to get something done. Show what good looks like and how to make it (an exemplar and a recipe), and trust the agents to work toward it.

Each rule answers a decision that comes up while working. They are judgment, so their check is review (`AGENTS.md`, Review) and whether changes hold (`bin/sdlc --outcomes`: no merged PR that closed a bug bead changed their lines within 30 days).

1. **Is this done?** When the acceptance criteria are met, as shown by a test of the outcome and verified by an agent that did not build it (R26), and it will hold without a follow-up fix. Spend effort in proportion to risk.
2. **Should I ask dk?** Decide yourself when the choice is reversible and supported by the facts, prior decisions and dk's stated values. Ask when it's hard to undo or spends money, and bring options, trade-offs and a recommendation.
3. **Script, model or dk?** Use the cheapest method that gives an equally good result: script first, then model, then dk.
4. **Something went wrong. What do I change?** Sharpen the goal; don't add a rule. Change the program or the data, or say what good looks like: a North Star line, or an exemplar of the thing done right. If one mistake keeps recurring and must be stopped, stop it with a hook or a hard stop, not with words. Then delete whatever the fix makes unnecessary.
5. **How do I write a spec, prompt or task?** Describe the target directly: what good looks like, with an example, and how to get there.
6. **Should I add this step, check or part?** When it clearly pays for itself and dk can still hold the whole thing in mind.
7. **A check keeps objecting. Does the work wait?** No. An objection of judgment gets a limit on its refusals, then the work goes on and says so. Repeated objections point to a fault in the check, which rule 4 then changes. A failing test or build still stops the work.

## Open questions

**Q1.** How are the North Star measures instrumented?

**Q2.** How does Snipe's code health become an input to the report (R7)?
