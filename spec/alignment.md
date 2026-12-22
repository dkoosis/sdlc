# Alignment

**R9.** Alignment MUST be checked upward (does the epic still serve the North Star?) and downward (do its beads add up to the epic?) each night but Monday's, not only when dk wraps a session: the nightly `sdlc health` run (R56), which skips the night after Sunday's weekly run, asks a model whether each open epic's beads add up to its goal and whether it moves a measure of the project's North Star, given the North Star nug's text, for each epic or bead written since the last night's check, and names each bead under an open epic deferred with neither a date nor an owner (either one says when it comes back); Tuesday's run reads all that changed since Sunday's; each lands as a bead under the health epic (sdlc-tj6p). `/sdlc:wrap` keeps only what needs the session: what `sdlc wrap` lists the session changed and measures of how it went from its transcript, the five lenses, a fix for the costliest cause, and the recap.

So that: "dk's attention": the next session's work still serves the North Star, and the beads still add up to the epic, on nights dk does not wrap too.

Check: `sdlc health --tournaments <repo>` prints an `epic check:` line; `TestScenarioHealthNightlyChecks` has the nightly run name a deferred bead with no date or owner and an epic whose beads do not add up, and file each; `TestScenarioWrap` has wrap list a Claude session's changes and run none of the nightly checks, `TestScenarioWrapCodex` a Codex session's.

**R10.** Each epic MUST say which North Star measure it means to move. Alignment is partly calculated and partly judgment, and SHOULD be directional, not falsely precise.

So that: "dk's attention": a session can tell whether an epic still moves the goal, without false precision.

Check: `skills/epic/assets/template.md` has the `North Star measure:` line; `TestNext` names writing it as discover's step.

**R33.** The nightly `sdlc health` run (R56) MUST list each escape new since its last read, with the bot or model that missed it, in its health line, and file each as a bead under the health epic naming, as a step, the answer to each: when a line in `skills/review/references/findings.md` already names its bug class, a hard stop that catches it (a test, a lint rule, a ship refusal) or nothing, and never a wider line or a new example on that line; only a class no line names adds a line, with the file kept within 1,000 words. A lint rule, a ship refusal or a new line comes only while `--outcomes` shows rework at 4 of the last 50 PRs or less (AGENTS.md); above that, a hard stop is a test that fails on that escape, and a new class gets one. A fix in sdlc that finds an escape gives that answer in the same PR, and the nightly bead catches what a fix missed. A fix PR that adds or changes a test file has its answer in that test: the run names the escape in its line and files no bead. `sdlc wrap` lists no escapes (sdlc-tj6p).

So that: "lands as meant": an escape of a known class is refused by a check, not left to a reviewer reading a longer line, and a new class is one the reviewer looks for next time; "cost": findings.md does not grow a line per escape, so each review reads no more.
