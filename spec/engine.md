# The engine

**R7.** The engine MUST be a small, mostly deterministic tool that reads:

- the goal: the project's North Star, and the epic's goal and acceptance criteria;
- the state: each epic's stage, its artifacts and beads, and code health and activity (Snipe, Git, GitHub);
- where the last session left off: its last recap, dated.

It does not read code health yet (Q2).

So that: "dk's attention": each session starts from the goal, the state and the last recap.

**R8.** The report MUST propose one next step, with the facts the rule matched and the stage it serves, on one line (R52). It MUST NOT take the step: the agent and dk decide. It MAY close the beads of merged PRs and refresh plugins, and at session start (`--hook`) only, start the weekly digest of rule changes for dk's review queue (R12). Only `sdlc sweep` takes steps without them, and only the ones the report names (R18), and `sdlc health` one: it starts a tournament on one of a repo's North Star measures, each in its turn (R63; epic sdlc-h97f). With no epic open, the step names that measure and its two readings from the last health run in the readings ledger (R62), and says to write the epic against it; with no readings for the repo, to give it `make northstar-readings`.

So that: "dk's attention": the report proposes and the agent and dk decide, and each rule change reaches dk once.

**R24.** The engine MUST NOT steer by words in a bead's body or comments, except the handoff, which sdlc wrap writes.

So that: "rework": a word in a comment cannot steer the next step.

**R34.** A unit test MUST fail when a Test… name in a SPEC.md Check: line has no matching function in `cmd/sdlc/` or the repo root's tests.

So that: "rework": no Check line names a test that does not exist, so no requirement looks proven when it is not.
