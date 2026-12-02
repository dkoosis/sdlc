# Alignment

**R9.** When dk asks, at the end of a session, alignment MUST be checked upward (does the epic still serve the North Star?) and downward (do its beads add up to the epic?). `/sdlc:wrap` asks both, over what `sdlc wrap` lists the session changed.

So that: "dk's attention": the next session's work still serves the North Star, and the beads still add up to the epic.

Check: `skills/wrap/SKILL.md` asks both; `TestScenarioWrap` has wrap list a Claude session's changes, `TestScenarioWrapCodex` a Codex session's.

**R10.** Each epic MUST say which North Star measure it means to move. Alignment is partly calculated and partly judgment, and SHOULD be directional, not falsely precise.

So that: "dk's attention": a session can tell whether an epic still moves the goal, without false precision.

Check: `skills/epic/assets/template.md` has the `North Star measure:` line; `TestNext` names writing it as discover's step.

**R33.** `sdlc wrap` MUST list each escape new since the last wrap, with the bot or model that missed it, and name, as a step, the answer to each: when a line in `skills/review/references/findings.md` already names its bug class, a hard stop that catches it (a test, a lint rule, a ship refusal) or a sharper example on that line, and never a wider line; only a class no line names adds a line, with the file kept within 1,000 words. A lint rule, a ship refusal or a new line comes only while `--outcomes` shows rework at 4 of the last 50 PRs or less (AGENTS.md); above that, a hard stop is a test that fails on that escape, and a new class gets one. A fix in sdlc that finds an escape gives that answer in the same PR, and wrap's step catches what a fix missed.

So that: "rework": an escape of a known class is refused by a check, not left to a reviewer reading a longer line, and a new class is one the reviewer looks for next time; "cost": findings.md does not grow a line per escape, so each review reads no more.
