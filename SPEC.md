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

### The map

**R1.** An epic MUST be in one of six stages, in this order:

```
Discover → Plan → Build → Test → Ship → Learn
```

So that: "dk's attention": one fixed map tells a session where each epic stands and which step moves it on.

**R2.** An epic MUST sit at the last stage in this table whose last column holds; the engine reads those facts and no others:

| Stage | Done when… | The epic is in it while |
|---|---|---|
| Discover | we know *why* | the epic has no goal |
| Plan | we know *what* and *how* | the goal is written; the epic has no beads |
| Build | it *works* | the epic has an open bead that is not deferred, with no open PR, or GitHub can't say where its open beads stand |
| Test | someone else *agrees* | the epic has open beads, each in an open PR, and one of those PRs is not ready to merge |
| Ship | it's *live* | the epic has open beads, each in an open PR ready to merge: not a draft, no conflict with main, CI green, no changes requested, no review due, not left for dk and not behind main |
| Learn | the next session can *carry on* | the epic has beads, and every one is closed or every open one is deferred |

So that: "dk's attention": the stage is read from facts the engine can see, so no one has to say it.

**R3.** An epic MAY move back a stage as well as forward: planning can send it back to discovery. The stage is read from the artifacts (R2) each time the report runs, and the engine MUST NOT store it anywhere: a stored copy and the facts disagree, and the map lies.

So that: "dk's attention": a stage read fresh each time cannot disagree with the facts and send a session to the wrong work.

Check: `TestNext` moves an epic back to build when its bead's PR is gone; `bd set-state` appears nowhere in `cmd/sdlc/`.

**R4.** The banner shows the stage the facts support and names work as the next step, never a stage to set. Where a step commits something hard to undo, dk MUST be asked first (decision rule 2).

So that: "dk's attention": the banner names work to do, and only a step hard to undo waits on dk.

### The plan

**R5.** Each piece of a plan MUST be either settled (an agent can build it without guessing) or open (it has a named question). Readiness is per piece, not all or nothing: settled pieces MUST move forward while open ones wait.

So that: "deployment frequency": settled pieces get built while an open one waits, so one question stalls nothing else.

Check: `TestScenarioSweepStatus` builds the settled bead while a `needs-dk` one waits; `bd ready` lists it.

**R6.** An agent MUST first settle an open question itself, from the North Star, the epic's goal and dk's recorded decisions, and record the answer and its reason on the bead. Only a question those cannot settle goes to dk, as a child bead labeled `needs-dk` that says why they could not, so it is fixed as far upstream as possible.

So that: "dk's attention": the agent settles what the North Star and dk's decisions already answer, and only the rest reaches him, as one bead.

Check: `bd list --label needs-dk`; `TestNext` has the engine name the question as the next step; `TestScenarioAnsweredQuestionIsNoWork` reads the question from the `needs-dk` bead.

**R19.** An epic's body MUST hold its goal, its North Star measure and the SPEC.md requirements it adds or changes, numbered and worded as SPEC.md will read. When the epic closes, those requirements MUST be opened as a PR to SPEC.md.

So that: "size": SPEC.md stays true to what shipped, one PR an epic.

Check: `TestNext` has the engine name the PR as part of closing an epic; `TestSkillsWriteTerseBeads` finds the `## Requirements` section in the epic template.

**R21.** A bead's title MUST say what will be true when it is done, in words dk already uses, within the length `skills/task/references/title.md` sets. An epic's title MUST say what dk will be able to do or see.

So that: "dk's attention": dk sees from a title what the work delivers and so which work needs him.

Check: `skills/task/references/title.md` states the rule. `TestScenarioTitle` gives a title the cold read.

**R22.** `sdlc title` MUST give a title one cold read against its `--goal`, by the most capable model configured, not the session's own, for the task, epic and bug recipes to run before `bd create`. A first reader, who sees the North Star, the epic's title and `skills/task/references/title.md` but never the goal, says what the work delivers, any word it could not place and any style rule the title breaks. A second reader, who sees that reading and the goal but not the title, flags only a reading that would mislead dk about the work or leave him unable to tell.

- The read is advice: a flag, a style note or a read that cannot run each print and exit 0. Nothing else reads titles with a model.
- A script MUST check a title's length (80 characters) and a PR title's type, with no model; ship refuses a PR title that fails it.

So that: "rework": a model that did not write the title catches one that names a part for the whole before it misleads a builder.

**R37.** A project's words MUST be its term nugs, `projects/dk/<repo>/terms/<word>.md` in the vault, one per word: the word, one line of meaning, and an `Avoid:` line of phrases wrong in every context. No file in the repo copies them.

- The pre-push review and the sweep's builder MUST get the project's terms, one line each.
- `sdlc ship` MUST refuse a push whose added Markdown lines hold an `Avoid:` phrase, naming the file, line, phrase and term, unless a `--despite` on the phrase declines it. Code is not checked: a code file, a code span or a fenced block. Nor is a phrase that is itself a term's word. The review's prompt carries the terms for code.
- A diff ship cannot read refuses nothing and says so; a project with no terms folder is not checked.
- An agent MAY make a term, tagged `proposed`, and use it at once; dk endorses it by removing the tag.

So that: "size": each word means one thing and lives in one place.

**R23.** A task bead's body MUST be written for Claude: its goal, the North Star measure it moves, what it does not cover, and the facts the repo does not state, as fields and bullets, not paragraphs. Each acceptance criterion MUST be one plain sentence naming what a builder will see when it holds; why the work matters is said once, in the Goal and its North Star measure, not in each criterion.

So that: "rework": any Claude given the bead alone builds the right thing without asking.

**R44.** A bead whose change adds or alters lines a person reads MUST quote each line exactly, as it will appear, in its body's `## Lines dk reads` section, and name the golden file that pins them in a `Golden: <path>` line there when the repo has one. Before dk is shown the lines, a fresh agent given only the lines and who reads each MUST say in its own words what each tells its reader, and a line it misreads or stumbles on MUST be rewritten. The agent writes the lines and the build does not wait on dk; he corrects the wording afterwards, in the PR or in use.

- `sdlc ship` MUST refuse a push that adds a line to the golden file that the bead's body and acceptance criteria do not quote whole, in double quotes, naming the file and the line, and MUST refuse when the golden file is missing at HEAD, unless a `--despite` on the line declines it. The pre-push review MUST be given each bead's Lines dk reads, compare the same lines and report each difference.
- A `Golden:` file MUST hold only lines dk reads (a card, a report, a page), never a rendered model prompt, whose reader-facing lines the bead quotes instead.
- A bead with no `Golden:` line starts, sweeps and ships as before. A bead filed before the Lines dk reads section, with its quotes and its `Golden:` line in its acceptance criteria, ships as before.
- In a repo with `docs/voice.md`, the sweep's epic check MUST, before its checker runs, file one needs-dk bead under the epic, "review the words <epic> shows the client's user (<n> lines)", listing each line the epic's merged PRs added or changed in the golden files its beads name, with file and line number, after one cold read of them against `docs/voice.md`; the epic stays open until dk closes it, and no other build waits on it. Once dk closes it, a check whose epic's merged PRs wrote lines in those files that no review listed, such as a gap bead's, MUST file another such bead listing only those lines, and an epic with no such line gets none. A failed cold read MUST still file the bead, saying "cold read failed". The engine MUST NOT write `docs/voice.md`.

So that: "dk's attention": no build waits on dk for wording, a line reaches him already plain, and a line he would change is one place, quoted, to correct.

**R45.** Each requirement MUST end with its source: `(source: dk: <decision id>)` for a settled decision, `(source: dk said: "<quote>", <date>)` for a remark, or `(source: mine)` for Claude's own observation. A task bead MUST name its source once, in a `Source:` line under its Goal, in the same three forms. Only a `dk:` source makes a MUST; a remark or an observation is proposed until dk rules. A bead that changes a contract (schema, relations, SPEC, rules) MUST cite `Follows: <id>` or `Reopens: <id>` after searching the decisions on its topic, and a Reopens MUST wait for dk's ruling on the substance (decision 0ae5f010711e).

So that: "rework": a passing remark does not harden into a rule that dk then reverses.

### The engine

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

### Alignment

**R9.** When dk asks, at the end of a session, alignment MUST be checked upward (does the epic still serve the North Star?) and downward (do its beads add up to the epic?). `/sdlc:wrap` asks both, over what `sdlc wrap` lists the session changed.

So that: "dk's attention": the next session's work still serves the North Star, and the beads still add up to the epic.

Check: `skills/wrap/SKILL.md` asks both; `TestScenarioWrap` has wrap list a Claude session's changes, `TestScenarioWrapCodex` a Codex session's.

**R10.** Each epic MUST say which North Star measure it means to move. Alignment is partly calculated and partly judgment, and SHOULD be directional, not falsely precise.

So that: "dk's attention": a session can tell whether an epic still moves the goal, without false precision.

Check: `skills/epic/assets/template.md` has the `North Star measure:` line; `TestNext` names writing it as discover's step.

**R33.** `sdlc wrap` MUST list each escape new since the last wrap, with the bot or model that missed it, and name, as a step, the answer to each: when a line in `skills/review/references/findings.md` already names its bug class, a hard stop that catches it (a test, a lint rule, a ship refusal) or a sharper example on that line, and never a wider line; only a class no line names adds a line, with the file kept within 1,000 words. A lint rule, a ship refusal or a new line comes only while `--outcomes` shows rework at 4 of the last 50 PRs or less (AGENTS.md); above that, a hard stop is a test that fails on that escape, and a new class gets one. A fix in sdlc that finds an escape gives that answer in the same PR, and wrap's step catches what a fix missed.

So that: "rework": an escape of a known class is refused by a check, not left to a reviewer reading a longer line, and a new class is one the reviewer looks for next time; "size": findings.md does not grow a line per escape.

### Where things live

**R12.** The report MUST show as a banner, in the house palette:

- It MUST show at session start, after `/clear` and on demand.
- The whole report, on demand and in the session's context, counts the epic's beads as merged, in review and to build; the banner dk sees at session start does not (R51).
- At session start, the session's context MUST get the report and nothing else, except as R55 and the next four rules say.
- At the vault root, the ★ is `dk: daily brief`, linked to today's journal page, no ▶ step shows, and the context MUST also get the daily brief instruction.
- At the vault root and in the home dir, the context MUST also get each subject's Next line, one line apiece: the folder under `projects/` or `areas/`, the page's nug id, the Next's date and its first sentence, newest first, at most 14 under one heading that says how many of how many show. A face page, a page under `archive/` or `inquiries/`, a page with no Next and one `mnemd page-lines` cannot read in time is left out. The home dir's banner shows nothing, and with no Next listed the hook prints nothing there.
- The page's notes the context gets (R55) are its Read first links, each as a path or URL Claude can open, and its Owed by dk line, from `mnemd page-lines`; a page with neither adds nothing. dk's banner does not get them: the page holds them for him.
- In a folder bd does not track (R54), the banner MUST hold only its page's ★, its recap or Standing line (R51), its Next line (R52) and the Todo line, from `mnemd page-lines`, and the context those and the page's notes; nothing when it has no page.
- In a repo and in a folder bd does not track alike, under the ▶ lines, the banner MUST show `Todo: N`, linked to the RTM address on the page's Tasks line: N is the `owedCount` from `mnemd page-lines`, tasks tagged waiting left out. With no open task, or a count over 36 h old or missing, the line is left out, and when the page has a Tasks line the context says why.
- On the same line, after ` · `, the banner MUST show today's meeting for the subject's client, `14:00 Check-in with Acme`: the first line of the Schedule on today's journal page that holds, whole and in order, a name the page gives its client: its folder under `projects/`, the page's RTM tag, or a person its People line links to, by the name the link shows or the name of the person's nug. Part of a name, another subject's person, a person's name in lower case ("Jane" in "a plain jane salad"), or a person's name beside a word with a capital ("Jane" in "Jane Smith" or "Mary Jane"; the title's first word aside) is not a match. A Prep line, an italic line or a done one (✓) is not a meeting. With no such line or no journal page, the meeting is left out, and the line too when there is no Todo count.
- The banner dk sees MUST NOT name a bot's bench, or the leftover branches and worktrees besides main and the session's own: the session's context MUST get each, on every session start while it holds, and the agent handles it.
- The banner and the session's context MUST NOT list a rule line, and a PR MUST NOT become an item of its own in dk's review queue. Once a week at most, a session start MUST start, in the background, one digest of the PRs merged to main since the last digest that change a rule line in `SPEC.md` or `AGENTS.md`, in every repo a session has started in (`rules.seen` in sdlc's state directory). A model reads them, drops each change dk would not notice in his sessions, and writes for each of the rest one plain sentence of what he will see differently and why, with no rule number, bead id, file name or coined term, linked to its PR. The digest is one item in dk's review queue (`logs/review` in the vault, filed with `mnemd-refine ask`); it asks nothing of each change, which is merged, and says: "If any of these is wrong, say so in a session and an agent will undo it." With no change kept, it files nothing. A digest that fails, or takes over 15 minutes, files nothing and marks nothing seen; the next session start names the failure in the session's context and tries again. A repo whose rule PRs it cannot read, while it reads another, is skipped and left unmarked, so it does not hold back the others; the session's context names it until next week's digest reads it (`REVIEWERS.md`, Rating, says why dk reads rules after the merge).

So that: "dk's attention": every session starts with the report and nothing else, and dk learns, in a minute a week, what changed in how Claude works for him, in words he reads cold, and is never asked about a change he would not notice.

Check: `TestBanner`, `TestScenarioAnsweredQuestionIsNoWork`, `TestScenarioBannerRules`, `TestReviewQueueContract`, `TestScenarioBannerAsideForAgent`, `TestHookSplitsReport`, `TestHookWithoutBeads`, `TestScenarioBannerFromPage`, `TestPageLinesContract`, `TestScenarioVaultOpensOnDailyBrief` and `TestScenarioStartListsNext`; `hooks/hooks.json` runs it at SessionStart; `bin/sdlc` prints it on demand.

**R13.** The North Star MUST be found through mnemd by kind and project: the nug of kind `project/north-star` whose `project` is the repo's name. The banner MUST show the ★ R53 picks: the nug's headline, linked to the nug in Obsidian, or the star `mnemd page-lines` reads from the folder's page, linked to the page; without either, `north star missing!`. A repo with no nug still gets the step that drafts one, whatever its page shows.

So that: "dk's attention": every session starts aimed at the same goal, read from the vault, in every folder, and a folder with no goal shows the gap.

Check: `TestBanner`, with mnemd faked; `TestScenarioBanner` and `TestScenarioBannerFromPage`; the first line of `bin/sdlc`.

**R51.** At session start the banner dk sees MUST say, in this order: what the work is for, the ★ (R53); where the last session left it, the recap, or the subject page's Standing line when there is none, its first sentence with its date, as "Standing (MM-DD): …", in a repo and in a folder with no beads alike; and the next step on one line, as what sdlc saw and what follows from it: the stage, the facts the rule matched, an arrow and the step (R52). Then one line, holding only the parts that hold, joined by " · ": "Todo: N", read from RTM filtered to the subject in a repo and a nugbase folder alike, a link to those tasks, and the subject's meeting today from today's journal page (R12 says how each is read). It MUST NOT show the epic's counts, a list of PRs or beads, or the branch line. The vault root keeps its daily brief (R12) (source: dk: be146010a858).

So that: "dk's attention": dk reads the banner, which he did not while it listed the facts.

**R52.** The report MUST print each step on one line, `▶ <stage> · <facts>  →  <step>`: the stage it serves, the facts of the work that the rule matched, worded as what is so and not as a reason, then the step. No separate why line. In a repo the banner's ▶ lines MUST be the steps the report proposes, word for word. In a folder with no beads the facts MUST name the subject's page and the date of its Next line, and the step is that line; the engine MUST NOT read a stage from a page (R3, R24) (source: dk: be146010a858; the one-line form: dk approved it as the banner's words; the page's line and its date: mine).

So that: "dk's attention": every session opens on a step dk can check against the state he believes the work is in, and a step read from a page is not taken for one read from facts.

**R53.** The ★ MUST be the headline of the subject's North Star nug when it has one (R13), else the line that starts with `★ ` directly under the title of the subject's page, else the page's Goal bullet. In a folder bd does not track the banner reads its page alone, and at the vault root the ★ is the daily brief (R12) (source: dk: be146010a858).

So that: "dk's attention": every session starts aimed at one goal, written once.

**R54.** The banner MUST show in every subject's folder: in a nugbase folder its page is the nearest `_index.md` at or above the session's folder, and in a repo it is the twin folder's. A repo bd does not track still gets the banner when it has a page (source: dk: be146010a858).

So that: "dk's attention": work with no code opens the same way.

**R55.** At session start the session's context MUST get the report (R12), and the subject page's read-first links and who owes what (source: mine).

So that: "dk's attention": Claude names what dk does not see and reads first what the page says to.

### Shipping and merging

**R14.** `sdlc merge <pr>`, when called, MUST merge the PR only when it is ready, and then finish what the merge closes:

- It MUST merge only if CI is green, the PR has every commit on main, the review its rating calls for is done (R16), and every review finding has a reply or a resolution.
- A PR behind main and otherwise ready it MUST bring up to main (`gh pr update-branch`), wait for its head to move and for the CI on the new head (a new head that shows no CI once that wait ends, though the old head had some, it MUST close and reopen once, since GitHub at times fires no event for the update and only a reopen starts the required checks), and judge it again, up to three times; an update that fails, or CI that fails on the new head, MUST stop it with a non-zero exit that names the cause.
- It MUST NOT merge a PR a review left for dk (R35) until he says go: `sdlc merge <pr> --dk '<his words>'` posts his words on the PR as `dk said go on <reason>: …` for the one reason its refusal names, so a second reason refuses the merge in turn; a later read takes only such a comment by the PR's author or the repo's owner as his go, not a resolved thread, on that reason alone, and a pre-push finding for dk stays in the PR body through every later read, one that failed included.
- It MUST refuse a PR closed unmerged.
- When it refuses, it MUST say why and change nothing but the update above.
- It MUST NOT merge again a PR already merged outside sdlc.
- After the merge, or on a PR found already merged, it MUST close the beads the PR closes, fast-forward main, and in sdlc's own repo refresh the installed plugin.
- One of those steps failing MUST NOT stop the others.

So that: "dk's attention": a green, answered PR merges without dk, even when other merges put it behind main, and only a PR he reviews reaches him, after its bot.

**R15.** `sdlc ship`, when called, MUST push the branch and open its PR in one call:

- Given `--commit <file>`, it MUST first commit what is staged with that file's message.
- Given `--commit` with nothing staged, it MUST refuse and commit nothing.
- It MUST refuse while a tracked file has a change the push would not carry: unstaged, or staged without `--commit`.
- It MUST refuse without `--closes <bead>` or `--closes none`.
- It MUST refuse a title that is not in the house style.
- A PR body MUST be written once, for dk, in plain English, from the bead and the diff: what changed, the requirements it meets, and each acceptance clause ticked with its proof.
- Before it pushes, it MUST refuse a body that lacks one of the bead's acceptance clauses.
- When it has pushed, it MUST print the commit's line, the files left uncommitted and the PR's next step.
- It MUST NOT wait for CI or a review.
- Run again on a branch whose PR is open, it MUST push to that PR.
- Run again on such a branch with a body, it MUST check the body the same way and replace the PR's body.

So that: "deployment frequency": one call ships without walking git by hand, and every PR body reads the same way for dk.

**R27.** `sdlc start <bead>`, when called, MUST print the bead, claim it, and make its branch from origin/main named `<bead id>-<a few words of its title>`, in one call. It MUST check the branch out in the worktree `.claude/worktrees/<branch>`, never in the main checkout, and print the worktree's path. When that branch already exists, it MUST take it up there and keep its commits. It MUST refuse, and change nothing, when the checkout or the branch's worktree has uncommitted changes, the bead is closed, or another has claimed it.

So that: "deployment frequency": one call replaces the five steps sessions did by hand, and a session never puts its branch in the shared checkout.

**R29.** Before it pushes, `sdlc ship` MUST test the clauses the PR body ticks:

- It MUST run, without -short, each test the ticked clauses name, and refuse on red.
- It MUST then run each such test added or changed on the branch against origin/main with the branch's test files, and refuse one that passes there, naming it as under-specified, unless `--despite 'tests: <why>'` declines it. A later ship MUST skip one an earlier ship of the branch judged, red or declined, whose lines have not changed since (R40).
- A run that cannot start refuses nothing and says so.

So that: "rework": a PR's clause tests ran on its branch and fail without the change.

### Review

Goal: maximize value per review dollar. Each PR is rated by how hard it is (R16) and goes to one reviewer who is free (R20) and fits its rating (R35).

**R16.** How hard: Each PR MUST be rated medium, low or none, by the table in `REVIEWERS.md` (Rating), and its rating and reason MUST be on the PR as the `sdlc/review` status on its head commit, so a push is rated again. The rating comes from:

- no path: a PR that touches the gate, hooks, settings or the module map is rated like any other, since almost every fix touches one, and a review left to dk only delayed work and cost his attention; a rule change (a numbered rule or question in this file or a bullet in it, or a bullet in `AGENTS.md`) is rated like the rest of the PR, and the reason names the rule, since dk reads it after the merge (R12);
- otherwise the lines of code it changes: none under 25, low from 25 to 100, medium over 100 (`REVIEWERS.md`, Rating, says why);
- a PR that deletes lines from a test is medium or above.

So that: "cost": review goes where the lines changed predict findings and rework, and a rule change reaches dk.

Check: `TestScenarioShipRefusesUnreviewed`, `TestScenarioBannerRules` and `TestScenarioRating`; `gh pr checks <n>` shows the rating.

**R20.** Who is free: sdlc MUST know each reviewer's state before it asks one:

- A bot is benched by its limit notice on a PR, until the day the notice names or a default. Only sdlc writes the bench.
- Claude, as the pre-push review (R26) or a Claude review, is always free.

The session's context MUST say when a bot is benched, with the cause and what to do, on every banner while it holds (R12).

So that: "cost": no ask goes to a benched bot.

**R35.** Who reviews: Each PR MUST get at most one reviewer: the best one free for its rating.

- none: no one; green CI is enough.
- low: the pre-push review.
- medium: a bot not benched, else the pre-push review; cubic only above 300 lines of code, since its quota of reviewed lines runs out early on every medium PR and the PRs over 300 lines are where rework is.

Any review MAY leave a PR for dk with one finding of severity `dk` whose title names the reason a reader can check: it makes a decision dk has not made and the North Star cannot settle, reverses one he recorded, changes what he pays or a security posture, or cannot be undone. No path or file list leaves a PR for dk; a PR that touches the Makefile, CI or lint config is reviewed and merged like any other. The finding is not a defect and stops no push; the sweep leaves the PR and moves on, and the banner's step is to brief dk.

Bots take turns by PR number among those that qualify, and a bot asked keeps the PR until it is benched; a bot silent 20 minutes after an ask is passed over on that PR. A PR opened without `sdlc ship` has no pre-push review and gets a Claude review in its place.

So that: "cost": each PR gets one reviewer, the best free for its rating.

**R36.** `sdlc --outcomes` MUST show the rework rate by rating and, for each reviewer, one line over one window, the last 20 merged PRs it reviewed: its addressed rate, cost per addressed finding and escape ratio, all over the same reviewed PRs. The reviewer block MUST state that window once, in a header line, and each line MUST print its own count of PRs. A line on fewer than 10 PRs MUST say "too few to judge" in place of its figures. Each line MUST name the path the reviews came by (github-app, cli or harness, read from the pre-push line and the Claude review's first line; unrecorded on an older line), and a reviewer whose window holds more than one path MUST get a line for each. A PR merged without the reviewer its rating called for, because none was free, MUST get a one-line note saying so.

So that: "dk's attention": dk sees what each reviewer's review is worth and routes review where it buys the most.

**R26.** A change MUST count as done only when the reviewer, an agent that did not build it, has checked it against the bead's acceptance criteria:

- The builder MAY write the tests: the acceptance criteria, then tests, then code, until green.
- The reviewer MUST start from the acceptance criteria, not the builder's tests.
- The reviewer MUST judge both the code and whether the tests under- or over-specify each clause.
- The reviewer's `tests` field MUST say `low:` for a test below the boundary (R38), naming the case to add there, and `under:` naming the boundary case missing.
- The reviewer MUST read the tests as run, since `make check` runs them just before the pre-push review.
- The reviewer MAY add independent tests.
- A pre-push review of a medium diff in a Go repo MUST read a scratch copy of the branch, and MUST write a test there for a suspected P1 or P2 where one can reach it: a passing test drops the finding, and a failing one goes in it. It MUST leave the PR's branch and worktree unchanged; a scratch copy that cannot be made, or a diff that changes over 500 test lines, which that read cannot finish in its limit, MUST give the read-only read, and the section MUST say why. `sdlc --outcomes` MUST report these reads under their own name and count findings with a failing test (`REVIEWERS.md`, The pre-push review's proof tests).
- A pre-push review after a branch's first MUST read only what changed since the last read reached, and MUST check each earlier finding again; it MUST read a scratch copy only when what changed rates medium, or an open earlier finding has a failing test to run again, and the section MUST say why it had none (R40); an open finding in a file no commit has touched since MUST still stop the push; a rebased branch gets a whole read. A PR review always reads the whole diff.
- A branch MUST get at most two pre-push reviews, a rebase or not. A third `sdlc ship` MUST push and open or update the PR without a read and without refusing on a finding or a clause, and its section MUST list each P1 and P2 still open, not declined, as `path:line severity: title`; a PR with one open MUST be routed as one with no pre-push review, so a reviewer reads them (sdlc-kmjg.9: builders looped in review to their time limit).
- The builder MUST NOT change the reviewer's tests or evidence to make the change pass.
- Tests written first by a separate author are an escalation for high-risk work, not the default.

So that: "rework": the builder cannot certify its own work, and the check does not double each bead's sessions.

Check: `TestScenarioShipKnowsAFinding`, `TestFindings`: the pre-push review judges each acceptance clause, and a clause not met or not judged stops the push unless declined. A verdict that drops the clause's trailing test name is that clause's verdict; one on any other text leaves it not judged (`TestScenarioShipJudgesClauseWithoutTestName`, `TestShipMatchesVerdictWithoutTestName`). A pre-push review that cannot run refuses nothing, as R22's cold read, and the section lists each clause not judged (`TestScenarioShipRefusesUnreviewed`). sdlc ship alone writes the PR body's `Pre-push review` section. `TestScenarioShipReadsOnlyTheChange` shows a later read told the commit and each earlier finding, and a rebase told neither, and a finding left out in an untouched file refusing the push. `TestFindings` accepts a verdict whose `tests` starts `low:`, and `TestSkillsCarryTheBoundaryRule` finds that field in `skills/review`. `TestScenarioShipProvesInAScratchCopy` shows a run leave the branch and worktree unchanged, `TestScenarioShipReadsWithoutAScratchCopy` the read-only read over each failure and over 500 test lines, and `TestAddressed` these reads' own line. `TestScenarioShipStopsAtTwoRounds` shows a third ship push without a read, listing the open P2, and `TestScenarioShipReadsOnlyTheChange` a rebase that does not reset the count.

**R38.** A builder MUST test at the highest boundary that proves the behaviour: the binary's `run()`, else the exported API. It MUST test an internal function only for a parser, an injected fault or a race, and MUST add a case to a boundary test before adding a test.

So that: "cost": fewer tests, at the boundary, hold coverage with fewer lines and tokens.

**R39.** Each fake of an external system MUST have a contract test against the real thing, or a stated reason it cannot.

So that: "rework": a test passes on a fake only while the real system behaves the same.

Check: `TestBuildPrompt` and `TestSkillsCarryTheBoundaryRule` find the rule where builders and reviewers read it; the pre-push review reports a fake that breaks it as `under:` in its clause's verdict.

**R40.** A check MUST run as rarely as still catches its failure while it is cheap to trace, and MUST NOT run again on what has not changed since it last ran:

- A builder or fixer, while it works, MUST run only the tests it writes, touches or sees fail; `sdlc ship`'s `make check` is the one full run before each push, and a ship that another ship is ahead of on the machine's test lock, holding it or waiting, MUST skip it, say so, and leave it to CI, when the repo's CI runs `make check` (`--no-check` does the same by hand).
- Before it commits, and before `make check`, `sdlc ship` MUST run golangci-lint on only the Go packages the change touches (what is staged with `--commit`, else what the branch changes), when the repo has a golangci-lint config, and MUST stop on its findings; a missing or crashing golangci-lint MUST print one line and not stop the ship. It is not a second `make check`: a lint miss costs seconds, not a full run and a new ship (sdlc-xh8u).
- CI MUST run the scenario tests daily on main and on demand, and MUST NOT run them on each PR: they take about 4 minutes, and a batch of PRs would pay that for each.
- CI MUST cancel a run when a newer run of the same event and ref starts: only the newest head's result is read.
- A later push MUST re-prove only what it changes: its pre-push review gets a scratch copy only by R26's last-read rule, and red before green runs only the clause tests it changes or no earlier ship judged (R29).
- An agent that checks merged work MUST take its proof from what CI and the PRs recorded, and run no suite.

So that: "cost" and "deployment frequency": a PR pays each full run and each proof once, and a batch pays the scenarios once a day, with every failure still caught by CI, the daily audit or the next push.

Check: `TestBuildPrompt` and `TestFixPromptFitsTheWait` find only targeted tests in what builders are told; `TestScenariosRunDailyNotOnPRs`: `.github/workflows/check.yml` runs `make audit` on `schedule` and `workflow_dispatch` only and cancels a run a newer one of the same event and ref replaces, and a failed daily run makes "fix main" the banner's next step until the next push run finishes; `TestScenarioShipProvesInAScratchCopy` and `TestScenarioShipRedBeforeGreen` for a later push; `TestScenarioShipLintsBeforeCommit` for the lint before the commit; `TestCheckPrompt` for the epic check.

**R42.** `sdlc --outcomes` MUST print sdlc's size: the non-test and the test lines of Go code under `cmd/sdlc/`, comments and blank lines not counted, SPEC.md's numbered requirements and words, and the skills, each beside its value at the last commit on main 30 days old, read from git. The count MUST NOT stop or hold any work (epic sdlc-ygyx) (source: dk: b9c3e5511802).

So that: "size": a growing count is a rough sign that the code may have stopped being straightforward and well organized, so someone looks at the code; the count stops nothing by itself.

**R43.** `sdlc --outcomes` MUST print, for the last 30 days of the repo's Claude Code sessions dk was in, how many of dk's replies only confirmed the recommendation before them, outside a charter or triage, and the share of his replies they are. A reply is a turn he typed or an AskUserQuestion answer; a recommendation is that call, or assistant text since his last turn that ends in ? or says it recommends. A transcript it cannot read is skipped and counted, never guessed at; with no reply readable in 30 days the line says no data (epic sdlc-ygyx). Its earlier value is R71's.

So that: "dk's attention": the asks that only confirmed a recommendation are counted, so they can be cut.

**R46.** Gate: sdlc SHOULD write the commit status `sdlc/gate` on each open PR's head whenever it reads the PR (`sdlc merge`, the sweep, `sdlc review --pr`, and after a review is posted): failure while the PR's review (R35) is due, a finding on it has no reply or resolution, or a review left it for dk and he has not said go (R14), with the reason in its words, success otherwise, never pending, since nothing turns it but sdlc's next read and a pending gate holds `gh pr checks --watch` forever, with the words in `cmd/sdlc/testdata/gate.golden`. Each repo's main SHOULD require `sdlc/gate`, with `enforce_admins` on, so GitHub refuses the merge by any path, dk's own included; the rating's `sdlc/review` status (R16) is not the gate and stays as it is. A head sdlc has not read has no gate and cannot merge. A read of the threads or the rating that failed, or a write that failed, MUST NOT write success, and stops nothing else. The gate is not CI: a failing gate does not make a PR's CI failing, and sdlc's own watch on CI does not wait on it. (source: mine, from a merge on GitHub that landed a PR before its Claude review was posted).

So that: "rework": a review's findings are answered before the merge, not after it in a second PR.

### Working while dk is away

**R18.** `sdlc sweep`, when called, works through the open PRs, then the beads:

- It MUST give each open PR the step `sdlc merge` and the report give it: merge it, ask the reviewer R35 names, have a builder rebase it onto main when it conflicts, fix its CI when it fails, or answer its findings (twice at most), bring a PR behind main up to date (`gh pr update-branch`) and, once its CI has run, give it its step again, skip a draft, or leave it for dk.
- It MUST then build the beads the report would name next, one at a time, each through to a PR, within its limits on beads, minutes and dollars.
- It MUST NOT merge a PR whose local branch holds commits its head lacks, or a local branch it cannot compare with its head, and MUST say so in the PR's line.
- It MUST NOT build a bead that waits on a question.
- Each builder MUST get `--minutes`, 90 by default, or what `-t` has left if shorter; a bead's estimate MUST NOT set its limit or skip it.
- Each builder MUST get `--dollars`, $5 by default. Given `--total-dollars` (or `SDLC_SWEEP_TOTAL_DOLLARS`), it MUST start no builder once less than one builder's cap is left under it, and MUST say so.
- A builder given more than 30 minutes that prints nothing for 30 minutes MUST be stopped with what it started, and the sweep MUST say it went silent and go on; a builder given 30 minutes or less meets its time limit first. This stop MUST keep its work and count as a stop at the time limit does.
- A builder stopped at the time limit MUST leave its changes as a wip commit on the bead's branch and a note on the bead of what it had done; the next builder of that bead MUST start from that branch and be told the note. It MUST NOT build a bead stopped there twice, and MUST name it for a session. A builder fixing a PR stopped there MUST leave its changes as a wip commit on the PR's branch, and the next builder of that PR MUST be told of it; after two such commits it MUST NOT run a builder on that PR, and MUST name it for a session.
- It MUST print one line for each PR and bead: what it did, or why it did not.
- Given an epic's or a bead's id, it works only on that epic or bead (R50), and R48 changes what it does with a bead stopped twice or a PR after two rounds of fixes.

So that: "deployment frequency": PRs and beads move while dk is away, within limits on beads, minutes and dollars.

**R50.** `sdlc sweep <id>`, given an epic's id, MUST give its steps only to that epic's beads and their PRs, the epic's own check included, and stop when none is left; given a bead's id, only to that bead and its PR. Without an id it MUST work as R18 says. A sweep of one epic stopped and started again MUST NOT build a second time a bead it already shipped (source: dk: 406cd527bb93; dk: 171d5ed9fac0).

So that: "dk's attention": dk hands over an epic, not each bead.

**R48.** In a sweep of one epic, a bead stopped twice, or a PR whose findings are still open after two rounds, SHOULD be escalated to Bruce before dk: one headless Claude run triages it, as the triage skill settles a thing that waits on dk, with tools that let it read anything and change only beads (bd, and sdlc and git commands that change nothing; no Edit, no Write, no push). The triage MAY sharpen the bead, split it, queue it again, or escalate a question to dk as a needs-dk child bead with options and a recommendation. The sweep SHOULD read what it did from bead status and labels only (R24). A bead that stops again after its triage SHOULD be escalated to dk, and the sweep goes on. Each triage run SHOULD be recorded in the run records with its cost and outcome, settled or escalated, and `sdlc --outcomes` SHOULD count them. A sweep with no id is unchanged (source: mine, design 571046e7d3a8).

So that: "dk's attention": an exception an agent can settle never reaches dk.

**R47.** `sdlc status <epic>` MUST print, in plain words and with no requirement numbers, each of the epic's beads as landed, in review, building, stopped (with the reason its stop note gives), waiting on dk, ready, blocked or deferred until the date its defer date names (source: sdlc-v2y3.11); each branch or worktree of the epic whose work is not on GitHub; and the cost so far from the sweep's run records. Where the facts do not settle a state it MUST print "unknown"; a claim held by a sweep that has ended reads as free. It MUST change nothing (source: dk: 406cd527bb93). `sdlc status` with no id MUST print, changing nothing, the running sweep's bead, its step and how long it has run in one line, else that none runs; each ready bead not waiting on dk and with no open PR; and each open PR (source: sdlc-02xg); and each nug tagged to/bruce that no bead cites, as a proposal for Bruce (source: sdlc-d8t5).

So that: "dk's attention": anyone learns where an epic stands from one command.

**R49.** When dk hands Bruce an epic, or the backlog (every ready bead in the repo), Bruce MUST ask every question that is dk's at once, each as a needs-dk bead with its options and a recommendation, start `sdlc sweep <epic>`, relay each milestone and the status line the watch prints every 30 minutes to dk, one line each as it comes and not each sweep event, when he runs in a session, and end by telling dk that the epic landed, with its PR links, or a question that is his. Bruce SHOULD mail only that closing message, and no milestone, to Trixi, dk's day-runner agent, in a session or headless, with `mnemd capture` tagged `to/trixi` and `from/bruce`, when `mnemd` is on PATH and silently not otherwise, so dk hears it outside a session. Bruce MUST close the epic only when every bead is merged, the epic's acceptance holds on main, what it built has run for real at least once since its merge, shown in its own record, with the close note naming who or what reads its output, and `sdlc status` shows no work stranded; an epic whose work has not run stays open with a comment `kept open until <YYYY-MM-DD>: <what has not run, and when it will>`, and the sweep checks it again on that day (source: dk: 406cd527bb93; dk: 171d5ed9fac0; dk: 780b8879a2bd).

So that: "dk's attention": dk works on the epic, not on its beads.

**R56.** `sdlc health`, run each week by launchd (`deploy/`: one job, `com.dk.sdlc-health`, whose program `bin/sdlc-health` runs `sdlc health --due` every 15 minutes, which runs the loop check and starts the weekly run after Sunday 22:00 and the tournament step after 02:00 each night but Monday's, each once since it last started, apart from itself so the loop check keeps its 15 minutes; dk, 2026-11-28: "it seems wrong to me that we'd have a job for every single teeny little itty-bitty task"; sdlc-o0sx), MUST give lintbrush's judgment reviews to each git repo under `~/Projects/*/*` whose main changed, and to no other (source: mine, from dk's brief for a weekly repo-health job):

- A repo is active when main's commits of the last 7 days change 100 lines of non-test Go source or more (`--lines`). Tests, go.mod, YAML, Makefiles, scripts, Markdown, `docs/`, `.beads/`, `testdata/`, generated files, bots' commits and commits whose conventional-commit type is chore, ci, build, docs, style or test do not count. A `*-wt*` folder (cleared by R58), a repo with no main, one under the line count, one not Go (lintbrush reviews Go only) and one with no beads each print one line saying it was skipped and why.
- In a scratch worktree of main, it MUST run, each as one headless claude with its own budget and Edit and Write denied: test-altitude and test-effectiveness on the three most-changed packages with tests, pass 1 of the bug audit on the most-changed packages, and arete at most once per 28 days a repo, after every repo's weekly reviews. The repo reviewed longest ago goes first. A state file, written by rename, holds the dates and main's commit then.
- Health.run runs the checks in order: clutter, the weekly reviews, arete, stay current; each review check has its trigger (days since it last ran in the repo) and its dollar cap. No check but the clutter check and stay current runs in a repo whose main has not changed since it last ran there. `--dry-run` says, for each active repo, why a check is not due ("not due: ran 3 days ago, every 28"). A state file that is missing, empty or holds a line it cannot read makes each check due, and is written again by rename.
- It MUST stop before a review when less than $1 of `--dollars` ($30) is left, and say so.
- It MUST file each P1 and P2 finding as a bead under the repo's open epic "Repo health: weekly review findings land", made when missing, and MUST NOT file one whose title an open bead has; one that needs dk's choice is labelled `needs-dk`. The job edits no code.
- After a repo's reviews, it MUST start Bruce headless in the repo's directory, `claude -p "/sdlc:bruce <health epic>"` capped at `--bruce-dollars` ($10), when the epic holds an open bead not labelled `needs-dk`; not when a sweep already runs there, nor when no more than his cap is left under `--dollars`, and its line says which. The reviews MUST stop at `--dollars` less his cap and one builder's cap ($15 at the defaults), so he starts, and his sweep has a builder to start even when a review overshoots its budget, in a week the reviews would have spent it all. The sweep he runs MUST be handed what is left under `--dollars` once his cap is kept, as its `--total-dollars`, with one file every sweep he starts adds its builders' spend to, so a sweep he starts again does not get the cap anew; that spend counts in his cost. `--dry-run` says where he would start, and starts none.
- Each repo's line MUST go to the health log, and `sdlc status` with no id MUST print the repo's last one.

So that: "dk's attention": judgment reviews run where code changed without dk asking, their findings become beads the sweep builds, and dk hears only the choices that are his; a repo that did not change costs nothing.

**R57.** `sdlc health` MUST also keep every Go repo under `~/Projects/*/*` current, active or not, each week, and MUST bump nothing across a major version (source: dk: "if we can bump to current without issues, as a rule, we should"):

- A repo is behind when the newest stable Go (go.dev/dl, `--go-releases`) is newer than go.mod's `toolchain` line (its `go` line when it has none), or a direct dependency has a minor or patch release (`go list -m -u`); a prerelease, an `+incompatible` version and a new major version do not count. A repo that is not Go, has no main or has no origin is left alone.
- In a scratch worktree of main it MUST set the toolchain, run `go get <module>@<version>` for each dependency and `go mod tidy`, then `make check` and, when the Makefile has one, `make vuln`.
- When both pass it MUST push the branch `sdlc-health-stay-current`, open a PR titled `chore: bump …` (a chore, so the next week's activity count skips it), wait for its checks and merge it with `sdlc merge`, which holds it for any review or finding due; a PR it cannot merge stays open and the line says why. A repo with a bump PR open is not bumped again.
- When a step fails it MUST NOT push or open a PR; it MUST file one bead in that repo, titled "Go toolchain and dependency bump fails make check or vuln", unless an open bead has that title, with the last 40 lines of output.
- It costs no dollars, so `--dollars` does not limit it and a run the cap stopped still does it. `--dry-run` says what would be bumped and pushes, opens and files nothing. Each repo's line, "stay current: …", goes to the health log.

So that: "dk's attention": a repo never falls behind on Go or its dependencies for want of a person to bump it, and one it cannot bump leaves a bead instead of a silent gap.

**R58.** `sdlc health` MUST also clear, in every git repo under `~/Projects/*/*`, changed or not, the clutter whose work is already on GitHub, and MUST keep and ask dk about the rest (source: mine, from sdlc-6oce.1):

- It clears worktrees and local branches as `tidy` does, never switching the checked-out branch; a worktree whose branch has an open PR, or no merged or closed PR and an upstream still there, may be in use and stays. It deletes an origin branch whose PR merged or closed, with none open, that holds no commit main lacks, but not one an open PR is based on. It drops a stash whose changes are already in origin/main, the origin branch it was made on, or a merged PR of that branch. It removes a `*-wt*` clone with no uncommitted change, stash, worktree or commit off GitHub, and a folder under the root, or under one of its folders, that is no repo and holds no file (a `.DS_Store` is none).
- A worktree, stash, clone or folder that holds work not on GitHub stays, and one needs-dk bead under the repo's health epic, "<name>: keep or delete? It holds N files that are not on GitHub", asks dk about it; a folder's goes in the repo `sdlc health` runs from. An item a bead, open or closed, has already asked about is not asked again, though its count changed. An ignored file, such as a `.env`, is work not on GitHub, but an ignored folder, such as `.bin/` or `node_modules/`, is build output and is not; a closed PR ships nothing, only a merged one does.
- With no origin, a failed fetch or no PR list it touches nothing in that repo; a locked worktree and a delete the remote refuses stay, and the line says why. It spends no model tokens.
- Each repo's line, "cleared 3 worktrees, 2 branches, 1 stash and 1 folder; kept 1 with work not on GitHub", a zero count left out, goes to the health log. `--dry-run` names what would be cleared and kept and removes nothing.

So that: "dk's attention": dk clears no clutter himself, and is asked only where work could be lost.

**R59a.** `sdlc health --loops`, run every 15 minutes by sdlc's launchd job (`deploy/`, as `sdlc health --due`), MUST stop with SIGTERM each loop an agent left that waits on a process already gone, belongs to a session that has ended, or repeats a newer live loop's command, and MUST leave every other process running (source: dk, 2026-11-15: "We must do something to actually reliably spot this and prevent it"; sdlc-6oce.8):

- A loop is a shell Claude Code started (`shell-snapshots` in its command) whose command holds `sleep` inside for, while or until, a `tail -f`, or a `sleep` of more than 60 seconds. A builder, `sdlc ship`, `make check` and a shell dk started are none.
- It says one line a stop, naming what the loop waited on (a pid, a file or a PR's checks): "Stopped a loop waiting on <target>: that job finished.", "Stopped a loop waiting on <target>: its session closed.", or "Stopped a duplicate loop waiting on <target>."
- When ps fails, a row cannot be read, or a pid's start time differs from the one read, it stops nothing for that read or loop and says why.
- The banner shows "<n> waiting loops running. Health stopped <m>." from the last check when n or m is not 0.

So that: "dk's attention": dk never finds stray loops himself.

**R59b.** The same 15-minute run MUST check each launchd job labelled `com.dk.*`, `com.mnemd.*`, `com.trixi.*` or `com.pick.*` and send dk one Telegram line, once per job per day, for each that is bad, through mnemd's laptop notifier (`~/.local/libexec/mnemd/notify-via-trixi`) (source: an audit of dk's scheduled jobs, 2026-11-24; sdlc-v2y3.8):

- A job is bad when launchctl's last exit code is not 0; when it has not run (runs 0) for one period of its `StartInterval` or `StartCalendarInterval`, plus 2 hours, since its plist was written or the Mac booted, whichever is later; or when its health-log run holds "did not answer", the nightly run's of today, the weekly run's newest, whatever its date, until a later weekly run logs (both runs' lines are `com.dk.sdlc-health`'s, which starts them; a weekly run that returns an error logs "the weekly run failed: " and its error).
- The line is "<label> failing since <date>: <why>", the date that of the failed run where the health log's line or the job's stderr log's last write, less than one period less 2 hours ago (or since boot for a job on no clock), gives one, else the day the check first found it (sdlc-v2y3.9), the why a non-zero exit's last stderr line that the health run did not print itself, or the logged line. Several `Weekday` dicts are one schedule, its period the longest gap between them. The banner shows the same lines before its other health notes. A job that recovers sends nothing and leaves the banner.
- `sdlc health --tournaments` exits non-zero when a repo's run says "did not answer".

So that: "dk's attention": dk learns of a failed or silent job the day it happens, without asking.

**R59c.** The banner MUST print, in every session, each line of each file `~/.local/state/sdlc/health/notes/<repo>.txt`, "! " before it, after the failing jobs of R59b (source: a job that runs and does nothing should not wait for dk to find it; sdlc-jiyn):

- Each repo's own nightly check writes its file whole, one plain line a note; an empty file means healthy and prints nothing. sdlc judges nothing in it.
- A file not written in 36 hours prints, in place of its lines, "<repo>'s nightly check last ran on <date>, <n> days ago, so these notes may be out of date. Ask Claude to look into it."
- A notes directory or file it cannot read prints no note, and the banner's other lines still print.

So that: "dk's attention": a job that ran and did nothing reaches dk where he already looks.

**R60.** Before each tool call, `sdlc --hook delegate` (a PreToolUse hook in `hooks/hooks.json`) MUST tell a lead session on Fable that has made eight or more tool calls since dk's last prompt, none of them an Agent call, once a turn: "You run on Fable, the costliest model, and made 8 tool calls this turn without an Agent call. If more than two calls remain, hand them to a background agent: Sonnet for mechanical work, opus for prose, design and nug edits." with its count of calls in place of 8 (source: dk, 2026-11-18: "don't burn Fable tokens for routine work"; sdlc-6q05):

- The lead's model is that of its last assistant entry. A turn starts at dk's prompt; a task-notification, another session's message or a compaction's summary does not start one. A subagent's entries, and a call a subagent makes, count for nothing.
- It never blocks a call: on a missing or unreadable transcript, a bad line or any error it prints nothing and exits 0.

So that: "cost": routine chores run on Sonnet or opus, not on Fable, where the prose rule alone did not hold.

**R75.** Each time a turn ends, `sdlc --hook wip` (a Stop hook in `hooks/hooks.json`, 5-second timeout) MUST save the uncommitted files of the worktree it runs in, untracked ones too, to `refs/wip/<branch>`, when that worktree is in `.claude/worktrees/` of its main checkout and on a branch (source: Claude recommended "Work in progress cannot be lost"; dk approved filing it, 2026-11-28; sdlc-6z12.4):

- It works locally, with no network, and pushes `refs/wip` nowhere. It saves the index too, so a staged version that differs from the worktree's is kept. A save whose files and index match the last save adds none; a new one has the last as a parent, and a save made meanwhile is never overwritten.
- It leaves the worktree's files and index as it found them. A save that fails (a nested repo, an unmerged index, a ref it cannot update, a folder that is no repo) changes nothing. It prints nothing and exits 0.
- A save does not keep a worktree, or a `*-wt*` clone, from `sdlc health`'s clutter check: only files not on GitHub do.

So that: "dk's attention": a session that dies loses nothing, and no one rebuilds lost work.

**R61.** A repo that runs sdlc SHOULD answer `make northstar-readings` with one tab-separated line a reading, seven fields: the measure's short name; its value, one number, or `not read: <why>`; its direction (up, down or flat); the date read; its source; its evidence, a command or file that prints the failures behind the value; and its test bench, a command, else empty. Lines for a loop or a leading reading take the same form (R62). Run in a worktree of the repo, the test bench command prints one number on its last line, the worktree's score on the open cases, and with `HELD=1` its score on the cases held back; with `HELD_PATH=1` it prints the held-back cases' path, with `CASES_PATH=1` the open cases' path, and with `BENCH_PATHS=1` each path its command, scorer and cases live in (R64, R66). On each run that scores, health names a file in `BENCH_SPENT`; a test bench that spends model dollars adds to it the dollars the run spent, each as it is paid, so a run stopped at its limit has said what it cost (R63). sdlc's own target runs `bin/sdlc --outcomes --readings`, one line for each measure `--outcomes` reads (epic sdlc-h97f) (source: mine; the bead sdlc-h97f.2; `BENCH_SPENT`: dk's ruling that what a bench spends counts under the week's tournament dollars; the bead sdlc-26zq).

So that: "dk's attention": one command tells any reader where a repo's North Star stands and how a change to it is scored.

**R62.** Each week `sdlc health`, after its clutter check and before its reviews, MUST run `make northstar-readings` in each git repo under `~/Projects/*/*` whose Makefile has that target, keep its readings in a ledger written only by append (`$XDG_STATE_HOME/sdlc/health/readings.tsv`: the run's date, the repo, and the target's seven fields), and name the repo's worst measure (source: dk: dd5266385977; the ranking, the swing and the ledger: mine; the 7-day windows: dk, since four-week waits are too long for the pace and attention he has):

- Worst is the measure that moved furthest against its direction since its reading 7 days before (the newest ledger row 7 to 14 days old, one row back, as the ledger gets one a week), as a share of that reading, the target's order breaking a tie; none when no measure moved against its direction, and the line says so; with no ledger row that old, the line says there is nothing yet to compare with. A measure not read or read over 14 days ago is named first on the line and ranked with none, so one measure with no reader stops no work on the others. A value that starts `not read` is no figure. Flat counts a move either way as against.
- A line whose short name starts `loop: ` is a loop meant to move a measure, its value and direction that measure's; one that starts `lead: ` is a leading reading. Neither is a measure: neither is ranked, put in the day line or asked about monthly. When a loop's value has not moved its way since its reading 7 days before, health files one task bead in the repo, unless one is open, saying the loop moves its measure in a week or is cut, and its line says so. So that: a loop that stopped paying is named for cutting without dk looking for it.
- A measure's swing is its largest week-to-week move against its direction over the ledger's earlier rows, unknown with fewer than four; the worst's line gives it.
- After the worst's line, a line for each epic closed in the 7 days before the run names each reading its `North Star measure:` line names (a reading's name up to `:` or ` (` found in it, case aside), from the newest ledger reading on or before the day the epic was created to now, and whether it moved its way, held or moved against; "no reading when it started" with none, "names no measure health reads" with no reading named. Then "<n> of <m> PRs merged in the last 7 days went to epics that moved no measure.": of the PRs whose Closes line names an epic or a bead beneath one, each whose epic, open or closed, moved none of its readings its way; a name under the same measure as the one before it drops that measure's name, so work dk cannot name as progress is counted (source: dk: close reason of sdlc-v2y3.1).
- A repo without the target gets one line saying so. A target that fails, runs past 3 minutes (sdlc's own took 78 seconds on 2026-11-18) or prints a line it cannot read, or a ledger line for the repo that cannot be read, appends no row for the repo and its line says why. `--dry-run` prints the lines and appends nothing. It spends no model tokens.
- The banner's health note and `sdlc status` say a repo's last readings, under 14 days old, in plain words when one of its measures has them (`plainMeasures`): last week's share against the week before's, and in place of the comparison that the questions changed when the two readings' values carry different set words (`set <8 hex>`), then what last night's tournament tried and whether it beat the control, with no id or measure name; `sdlc status -v` adds the detailed note. A repo with none keeps the detailed note (source: dk found the detailed note opaque; mn-rgp1.3; no comparison across a changed question set: sdlc-q01z).

So that: "dk's attention": the measure that most needs work is named each week without dk reading a report.

**R63.** A worse measure with no test bench, or one marked broken, stops no tournament: health starts a test-bench epic on each such measure worse than the worst one that has a test bench (R66). When a repo has no tournament running, `sdlc health` MUST start one without asking dk, on the measure whose turn it is: of the measures read with a figure and a test bench not marked broken, none held flat, whether or not they moved against their direction, each with no unsettled bet (R65) and no open test-bench epic (R66), the one whose last tournament in the repo is oldest, one that never had one before all, and among equals the worst as R62 ranks them, then the target's order. The weekly run does so in every repo; `sdlc health --tournaments <repo>…`, started each night but the weekly run's by sdlc's launchd job (`deploy/`, `--due`), does so and nothing else in each repo named, keeps no reading in the ledger, whose rows stay a week apart, and its newest lines follow the weekly run's in the banner's health note and replace none, each judged stale alone. One health run at a time is on the tournament step: a second says so and starts none. A tournament is an epic labelled `tournament` whose `charter` metadata is the North Star nug's id, a row in `$XDG_STATE_HOME/sdlc/health/tournaments.tsv` naming the commit it starts from, and a first bead, one headless claude, that reads the measure's two readings, the last 200 lines of its evidence and the measurement comments of earlier tournaments on it, then reads outside the repo (R67), and files one bead labelled `variant` for each variant, whose description names its hypothesis on a line `Hypothesis: <the measure> <up or down>, because <why>`: what it changes, the bead's title, which way it expects the measure's held-back score to move, and the educated guess behind it. There MUST be at least four variants that differ in kind, not degree: the current setup as the control, which needs no bead, and one that deletes something among them; a first bead that fails, does not close or names fewer than three variant beads with a hypothesis closes the tournament. Health then starts one builder for each variant bead with a hypothesis at once, and none for one without, each in its own worktree on its own branch at the starting commit, none merged; the sweep builds no variant bead. Tournaments MAY spend `--tournament-dollars` ($100) a week across every repo, apart from `--dollars`: the first bead, the builders, and what a test bench says it spent on each scoring run (R61), which health keeps as what one run of that bench costs, on the open cases and on those held back apart. Health MUST start no builder that the week's amount left, less one builder's $5 cap, does not cover; no tournament on a measure when scoring the control and three variants would, by that cost, spend more than is left (R64), the next measure in turn taking its place; and no scoring run that costs more than is left; a bench's first run, whose cost is not yet known, is not held back, so one that spends nothing never waits. It holds a tournament with fewer than two built variants beside the control for the next run. When dk closes or defers its epic, the next run ends the tournament and removes its worktrees (epic sdlc-h97f) (source: dk: dd5266385977; four variants, the control and the deleting variant: dk: 3d937ee756cd; the bead sdlc-h97f.5; a start on any night and each measure in its turn: Claude's recommendation, which dk approved; the bead sdlc-xijx; what a bench spends counted, and no scoring the week cannot pay for: dk's ruling; the bead sdlc-26zq; each variant's hypothesis, and $100 in place of $75: dk on 2026-11-25: "IFF we can have good quality experiments, that test a hypothesis or educated guess and record the result in a way that can inform improvements to code, up the budget to $100"; the bead sdlc-2lrh).

So that: "rework" and "cost": several ideas of different kinds are tried on one measure for the price of finding out, and none ships untested; the week's dollars, not the calendar, set how often, and a measure that holds is tried too, so a better setup is looked for and not only a fall repaired.

**R64.** When a tournament's builders have stopped, `sdlc health` MUST score each built variant and the control, a detached worktree of the starting commit, on the measure's test bench as the readings at that commit name it, open and held-back cases, each run of the bench stopped at 30 minutes (`--bench-limit`). Each builder is told the paths the bench's `BENCH_PATHS=1` names at the starting commit, its command, scorer and cases, and to change none of them; health MUST undo on a variant's branch, in one commit, each change to those paths before it scores the variant, so it is scored, and may ship, with the starting commit's scorer, and its measurement says so; a variant that no longer builds without its change fails its bench run. A variant whose worktree has uncommitted changes, or whose bench run fails, runs past its limit or prints no number, is unscored and its line says why. A builder's run MUST be denied reads of the held-back cases (`HELD_PATH=1`). The winner is the variant with the best held-back score, and only when that beats the control's and, on every other test bench the readings name, its plain score is no further against that measure's direction than the control's, beyond that measure's weekly swing on the ledger (R62) when the ledger holds four readings of it from earlier runs or more, this run's own not counted; a dip within the swing is noise, and the measurement names it. Health MUST ship the winner as one PR through `sdlc ship`, reviewed and merged as any PR, then write one dated measurement comment on the epic: each variant, what it changed, its two scores or why it has none, whether its hypothesis held (its held-back score moved the way it expected beyond the measure's weekly swing, 0 when unknown), moved the opposite way or did not change beyond that swing, and which won or that the control did; and one line for the code: build on the variants whose hypothesis held, stop trying the ideas of those whose did not, which the next tournament's first bead reads; and only then close every other variant's bead and delete its branch and worktree. With the comment not written, nothing is deleted; with the control the winner, nothing ships, and the best held back of the variants that beat the control and were refused only for another bench's score, a near miss, keeps its branch, its row's state saying why. The next tournament on the measure MUST hold one variant bead, filed by health and labelled `follow-up`, whose builder starts from that branch and is to keep the gain without the harm; when that tournament is scored the branch is deleted, and a follow-up refused again is not kept; a control it cannot score leaves the tournament for the next run. Health MUST NOT begin to score a tournament when its scoring would spend more than the week's tournament dollars have left, by what a run of each bench last spent (R63): for the control and for each built variant, a run on the open cases and one on those held back on the measure's bench, and one on each other bench, since every variant may beat the control. It asks again after each of the control's two runs, which are the first to say what a new bench costs; a scoring run the amount left does not cover part-way leaves the tournament unscored as well. Either way no variant is lost, and the tournament waits for a run that can pay; one whose scoring would spend more than a whole week's `--tournament-dollars` is closed, since no run could pay and it would hold back the repo's other measures (epic sdlc-h97f) (source: dk: 3d937ee756cd; the bead sdlc-h97f.6; a near miss's one more round: Claude's recommendation, which dk approved; the bead sdlc-zryq; no scoring the week cannot pay for: dk's ruling; the bead sdlc-26zq; a guard's dip within its swing: mine; the bead sdlc-v2y3.6; whether each hypothesis held and the line for the code: dk on 2026-11-25: "IFF we can have good quality experiments, that test a hypothesis or educated guess and record the result in a way that can inform improvements to code, up the budget to $100"; the bead sdlc-2lrh; a scorer change undone, not dropped: mine, after 5 of 12 variants were dropped, each having changed the scorer so the bench would see its change; the bead sdlc-xcyz).

So that: "rework": only a change shown to beat the current setup on cases its builder never saw reaches main, and what lost leaves a record and no code; a variant refused for a side effect gets one try at keeping its gain without it.

**R68.** `sdlc health --day-line <date>` MUST, on a Monday, print one line for each repo the last health run read, for dk's day page, and run nothing else; it reads the readings ledger (R62) and the tournaments file and nothing more, and spends no tokens (epic sdlc-h97f) (source: dk: dd5266385977; the forms: the bead sdlc-h97f.7; the 7-day windows: dk, since four-week waits are too long for the pace and attention he has):

- Each measure is better, worse or same against its direction since its reading 7 days before, new with no reading that old, and not read when its value is not read or it was read over 14 days before the run; then the worst, as R62 names it. A repo with every measure better or same says "every reading holds."
- The line ends with what runs on its measures: its open tournament, naming its epic so dk can close or defer it; else its newest winner's bet, from the day it shipped until its live reading is checked 7 days on; else "Nothing running." A winner's row keeps the day it shipped.
- On another day it prints nothing and exits 0; with no run in the 8 days before the date it prints "North Star not read: health last ran on MM-DD." on stderr and exits 1, as mnemd's `scripts/northstar --day-line` does.

So that: "dk's attention": dk reads each repo's North Star and what is being done about its worst measure on the page he already reads, without opening a report.

**R69.** `sdlc health` MUST, on its first run of each calendar month, file one needs-dk bead under the health epic of each repo it read North Star readings from, titled "Do <repo>'s North Star readings match what you feel, and what do they miss?", and MUST NOT read dk's answer, which is the bead's close reason (epic sdlc-h97f) (source: dk: dd5266385977; the bead sdlc-h97f.8; the 7-day windows: dk, since four-week waits are too long for the pace and attention he has):

- Its body holds each reading beside the ledger's value a week before (R62), then each measure not read, then each measure a tournament's first bead closed with the label measure-in-doubt since the last question names, then "Name a measure to rewrite or cut, or say they match." and "What would be worth doing that no measure sees?"
- It files none while an earlier one in that repo is open, none in a month that already has one, open or closed, and none in a repo with no beads; `--dry-run` says it would ask and files nothing. The banner shows it as any health question (R59).

So that: "dk's attention": a measure that no longer matches what dk sees, or work no measure sees, reaches him once a month without his opening a report.

**R65.** When a tournament's winning PR merges, `sdlc health` MUST write its bet as a row in `$XDG_STATE_HOME/sdlc/health/bets.tsv` and copy it to the epic's `bet` metadata, never reading it back from the bead: the measure, its direction and source as read, the live reading then, the reading expected (a move its direction of more than its weekly swing; with the swing unknown, any move its direction) and a check date 7 days after the merge. On its first run on or after that date it MUST settle the bet: held when the measure reads as expected and no other measure moved against its direction by more than its swing since the merge, a measure with an unknown swing named as not checked; else not held, which files one bead under the health epic to revert the PR with git revert, for the sweep, and marks the measure's test bench broken in the same row, which keeps the winner's branch commit. A measure whose direction or source changed settles nothing and files one needs-dk bead, and the bet is set aside once dk closes it; one not read 14 days past the date is settled as not read, nothing reverted. It writes the measurement on the epic before the row, so a failure leaves the bet unsettled. No tournament starts on a measure with an unsettled bet, a shipped winner's unmerged PR counting as one, nor on a test bench marked broken; a bet stops none on the repo's other measures, whose winners R64 still holds to the control's score on every other bench (epic sdlc-h97f) (source: dk: 3d937ee756cd; the swing: mine; the 7-day windows: dk, since four-week waits are too long for the pace and attention he has; the bead sdlc-h97f.10; the lock on the bet's own measure and not the repo: Claude's recommendation, which dk approved; the bead sdlc-obbd).

So that: "rework": a winner the live reading contradicts is reverted, and the test bench that picked it is not trusted again until it is repaired; one win does not stop every experiment in its repo for 7 days.

**R66.** When a repo's worst measure has no test bench in its reading, or one marked broken (a bet not held on it, or a seventh field that starts with `broken`), and is not held flat (a guardrail has no better way to go, so neither a test bench nor a tournament moves it), `sdlc health` MUST start an epic labelled `test-bench` to build or repair it in place of a tournament, with a first bead that asks for a fixed set of real past cases, a part held back at a path outside the repo, a scorer of the setup in the folder `STATE` names, a way to add new real cases, and one known bad past state and one known good one, commits it names in the epic's `bad` and `good` metadata; and MUST start Bruce on the epic while it holds a bead to build, his cost, and what the test bench spends when it is judged (R61), counted under `--tournament-dollars`. No second such epic starts on a measure with one open, and no tournament starts on it. At each later run whose readings name the test bench, it MUST refuse one whose cases path (`CASES_PATH=1`) sits inside a repo `gh repo view` calls public unless the epic's `cases` metadata is `public`, and accept it only when it scores the bad state worse than the good and, for a repair, the reverted winner no better than its tournament's control, each state in a detached worktree. Accepted, the epic closes and each bet not held on the measure becomes `repaired`, clearing the broken mark; a check that fails files one bead under the epic saying which; a gh call that fails, a score it does not print or a state that cannot be checked out leaves it not accepted and the mark kept, and says why (epic sdlc-h97f) (source: dk: 3d937ee756cd; the two checks: mine; the bead sdlc-h97f.11).

So that: "rework": a tournament is scored only on a test bench shown to tell a bad setup from a good one.

**R67.** Every tournament's first bead MUST be told, before it names a variant, to read the vault's research nugs and inquiries on the subject (`mnemd recall`) and how others solve the same problem (the web), and to name in each variant bead the sources that shaped it. When the control won each of a measure's last two scored tournaments in a repo, as the tournaments file's rows record it (closed, every variant scored, at least one lost to the control and none won; one closed before any variant was compared with the control is passed over), the next tournament's first bead MUST also be told that it may doubt the measure instead of naming a variant; and the start line MUST say so: "North Star: tournament on <measure> started, <epic>: the control won the last two, so its first bead may doubt the measure." A first bead that closes labelled `measure-in-doubt`, on a plateau or not, starts no builder and closes the tournament: "North Star: tournament <epic> closed: its first bead doubts <measure> as a measure; that goes to you in the monthly question.", and the next monthly question (R69) names the measure with the bead's close reason. Only dk changes a measure (epic sdlc-h97f) (source: dk: 3d937ee756cd; two tournaments: mine; the bead sdlc-h97f.12; reading outside the repo every time and not only on a plateau: Claude's recommendation, which dk approved; the bead sdlc-p4cx).

So that: "rework" and "cost": each tournament tries ideas from beyond the repo, where an approach not yet tried here comes from, and a measure that misleads goes to dk.

**R71.** `sdlc --outcomes` MUST print beside each North Star measure it reads from Claude Code transcripts (dk's minutes per closed bead, cost, and dk's replies that only confirmed) the value `sdlc health` kept for it in its ledger (R62) about 30 days before: the newest reading of that measure and repo 28 to 35 days old, or "no earlier reading". It MUST NOT read transcripts for the 30 days before the last 30, since Claude Code deletes them after 30 days (epic sdlc-h97f) (source: mine, from --outcomes printing 338 beads closed in 0.7 session hours for that window on 2026-11-18).

So that: "cost": a month-on-month comparison reads the month that was, not the few transcripts left of it.

**R72.** The rework reading of `make northstar-readings` MUST name its test bench, `bin/sdlc rework-bench`, in its seventh field. That command MUST score the review setup in the folder `STATE` names, else the one it runs in: it replays the 30 cases whose fixes merged last (PR numbers are per repo), by applying the blamed PR's diff to its base in a scratch clone of its repo and running that setup's `bin/sdlc review --base <base>`, and counts the escape found when a finding names a line the fix changed, within 3 lines. The score, printed alone on the last line, is the mean over the cases run of 1 for an escape missed, plus 0.02 for each finding beyond three: 1 less the share found less the 0.02s, so it falls as rework does, the direction its reading gives. A case whose diff no longer applies, whose review fails (an exit other than 0 or 1) or whose file cannot be read is skipped and counted; with fewer than ten cases run it prints "not read: fewer than ten cases ran" in place of a score and exits 1. A case is an escape `--outcomes` blames (R30, R36): the PR's diff, its base and the lines of its merge state that the fix deleted or changed, by blame at the fix's parent. `--add` adds a case for each escape in each repo under `~/Projects/dk` with `.beads` that the set lacks, and rewrites none. Cases live under `$XDG_STATE_HOME/sdlc/bench/rework/`, outside every repo, since some come from client repos: those of a PR whose number is a multiple of three in `held/`, scored with `HELD=1`, the rest in `cases/`; `CASES_PATH=1` and `HELD_PATH=1` print the two, `BENCH_PATHS=1` both and the scorer's source (epic sdlc-h97f) (source: dk: 3d937ee756cd; the formula: dk's; 3 lines and the last 30: mine; the bead sdlc-h97f.13).

So that: "rework": a tournament on rework is scored on the escapes reviews actually missed, and a reviewer that flags everything does not win.

**R73.** The cost reading of `make northstar-readings` MUST name its test bench, `bin/sdlc cost-bench`, in its seventh field. That command MUST score the builder setup in the folder `STATE` names, else the one it runs in: it rebuilds the four newest cases, each in a scratch clone of its repo at its PR's parent with no remote, by a builder started as the sweep starts one, with the setup as `--plugin-dir`, its `bin` first on `PATH` and one builder's cap, told to commit there and ship nothing, and without the bench's own `HELD`, `STATE` and `BENCH_LIMIT`; it then undoes the builder's own test files, puts in the merged PR's test files and runs the tests the PR added or changed, and the case passes when they pass. The score, printed alone on the last line, is the dollars spent over the cases passed, a failed or stopped rebuild's dollars counted. A case whose parent commit is gone, whose builder stops at its cap, its time or the end of the bench's `BENCH_LIMIT`, which every rebuild ends before, or whose file cannot be read is skipped and counted; with fewer than four cases it prints "not read: <n> cases, and a score needs 4", and with passes under half "not read: passes <p> of <n>", in place of a score, and exits 1. Each scratch clone is removed, and its builder's log kept as `runs/<bead>.log` beside the cases, ending with the output of the merged PR's tests, so a case that fails says why. A case is a closed bead of sdlc's own repo whose merged PR added a test and changed under 300 lines: the bead as written, the PR's parent, its test files and the tests it touched. `--add` records the repo's main checkout as each case's repo, not the worktree it may run in, which is removed once its branch ships. It replaces the set with the newest that qualify, skipping a bead bd cannot read and a PR whose merged tests do not compile at its parent, as tests that call a function the PR added do not, since no build can pass them, and keeps it, exiting 1, when fewer than four qualify in either half, four in each half, by an FNV hash of the bead's id: those of an even hash in `held/`, scored with `HELD=1`, the rest in `cases/`, under `$XDG_STATE_HOME/sdlc/bench/cost/`, since a bead's body may quote dk; `CASES_PATH=1`, `HELD_PATH=1` and `BENCH_PATHS=1` print them (epic sdlc-h97f) (source: dk: 3d937ee756cd; the bead sdlc-h97f.14).

So that: "cost": a tournament on cost is scored on what real beads cost to build under each setup, and a setup that builds cheaply but wrongly does not win.

**R74.** `sdlc --outcomes` MUST read sdlc's North Star measures over the 30 days before it runs, DORA's definitions where DORA has one (the bead sdlc-iu1g) (source: dk approved the set; dk: close reason of sdlc-v2y3.1 for the guardrail, the p90 and list price; each cap, window and threshold: mine):

- deployment frequency: PRs merged to main a week, a guardrail held flat with no test bench, since it is an ambient signal and not a goal. A merge is our deploy, as the next session installs it. Its reading's value starts with its count of flags, so health ranks it only when one is raised or cleared: a sharp change, when the last 7 days' merges are under half or over twice the weekly mean of the 21 days before them; and a hotspot, when the file the most merged PRs changed, test files and SPEC.md aside, was changed by more than a quarter of them and at least 8.
- lead time for changes: the median hours from a PR's first commit, by its author date, to its merge.
- rework: DORA's deployment rework rate, the share of the last 50 merged PRs reworked (R30, R36).
- dk's attention: dk's minutes per closed bead, read from Claude Code transcripts of sessions he was in: for each reply of his, the time since Claude's last reply before it, or since his own reply after that, so a wait counts once, at most 10 minutes, as a reply read on return from a break still costs a read; agent time is cost, not this. The reading is the mean; `--outcomes` also prints its p90 over the beads closed, each session's minutes split evenly among the beads closed while it ran, and names the three beads of the last 7 days that took the most. And the share of his replies that only confirmed a recommendation.
- cost: list-price dollars per closed bead: tokens priced at the API's list rates, not dk's subscription bill, so it tracks effort and costly against cheap model use.
- size: engine lines, SPEC words and skills, a guardrail held flat.

DORA's failed deployment recovery time is not read: a bad merge here is fixed by the next bead, and rework counts it.

So that: "dk's attention": each measure means what its name means outside sdlc, and dk's own minutes are read, not guessed.

**R30.** `sdlc --outcomes` MUST count as a fix every merged PR whose title's type is fix, as well as one that closes a bug bead, and blame it on the merged PRs that touched its lines within 30 days before it.

So that: "rework": the rework rate counts every fix, so the measure is true.

**R31.** The banner and `sdlc sweep` MUST read the last run on main of check.yml and of each workflow that runs on a schedule, as another repo's daily `audit.yml`. When one is red, the banner's Next MUST be to fix main, with the failing job's name, and the sweep MUST build nothing and say so. A read that fails changes neither.

So that: "rework": no bead is built on a red main, and fixing main is the next step.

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
