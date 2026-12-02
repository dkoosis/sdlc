# Alignment

**R9.** When dk asks, at the end of a session, alignment MUST be checked upward (does the epic still serve the North Star?) and downward (do its beads add up to the epic?). `/sdlc:wrap` asks both, over what `sdlc wrap` lists the session changed.

So that: "dk's attention": the next session's work still serves the North Star, and the beads still add up to the epic.

Check: `skills/wrap/SKILL.md` asks both; `TestScenarioWrap` has wrap list a Claude session's changes, `TestScenarioWrapCodex` a Codex session's.

**R10.** Each epic MUST say which North Star measure it means to move. Alignment is partly calculated and partly judgment, and SHOULD be directional, not falsely precise.

So that: "dk's attention": a session can tell whether an epic still moves the goal, without false precision.

Check: `skills/epic/assets/template.md` has the `North Star measure:` line; `TestNext` names writing it as discover's step.

**R33.** `sdlc wrap` MUST list each escape new since the last wrap, with the bot or model that missed it, and name, as a step, the answer to each: a hard stop that catches it, a test that fails on that escape. A lint rule or a ship refusal comes only while `--outcomes` shows rework at 4 of the last 50 PRs or less (AGENTS.md). The pre-push reviewer reads no list of past bug kinds. A fix in sdlc that finds an escape gives that answer in the same PR, and wrap's step catches what a fix missed.

So that: "rework": an escape is refused by a check, not left to a reviewer, and the reviewer judges what each diff does rather than matching it against past kinds; "cost": no list grows a line per escape, so each review reads no more.
