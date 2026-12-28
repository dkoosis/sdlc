# The plan

**R5.** Each piece of a plan MUST be either settled (an agent can build it without guessing) or open (it has a named question). Readiness is per piece, not all or nothing: settled pieces MUST move forward while open ones wait. A bead labelled `hold`, or any bead under an epic labelled `hold`, waits whole: the sweep MUST build none of it and `sdlc status` MUST list none of it to build, until the label is removed, so one question that holds many beads is asked once and not under each (sdlc-89da).

So that: "lands without rescue": settled pieces get built while an open one waits, so one question stalls nothing else.

Check: `TestScenarioSweepStatus` builds the settled bead while a `needs-dk` one waits, and leaves a bead labelled `hold` and a bead under an epic so labelled; `bd ready` lists it.

**R6.** An agent MUST settle an open question itself, from the North Star, the epic's goal and dk's recorded decisions, and by its own judgment where those are silent, and record the answer and its reason on the bead. A question is dk's only when it turns on his priorities, money, a message to a person, or lasting work he did not ask for (a new model, dependency, port, service or cost), or when its answer would reverse a decision of his or could not be undone. A question that is dk's goes to him as a child bead labeled `needs-dk` that says which of these it turns on, so it is fixed as far upstream as possible.

So that: "dk's attention": the agent settles every question that is not dk's, and only his reach him, each as one bead.

Check: `bd list --label needs-dk`; `TestNext` has the engine name the question as the next step; `TestScenarioAnsweredQuestionIsNoWork` reads the question from the `needs-dk` bead; `TestSkillsSayWhichQuestionIsDKs` finds the same rule in each skill that files or settles one.

**R19.** An epic's body MUST hold its goal, its North Star measure and the SPEC.md requirements it adds or changes, numbered and worded as SPEC.md will read. When the epic closes, those requirements MUST be opened as a PR to SPEC.md.

So that: "dk's attention": SPEC.md stays true to what shipped, one PR an epic, so dk reads what is.

Check: `TestNext` has the engine name the PR as part of closing an epic; `TestSkillsWriteTerseBeads` finds the `## Requirements` section in the epic template.

**R21.** A bead's title MUST say what will be true when it is done, in words dk already uses, within the length `skills/task/references/title.md` sets. An epic's title MUST say what dk will be able to do or see.

So that: "dk's attention": dk sees from a title what the work delivers and so which work needs him.

Check: `skills/task/references/title.md` states the rule. `TestScenarioTitle` gives a title the cold read.

**R22.** `sdlc title` MUST give a title one cold read against its `--goal`, by the most capable model configured, not the session's own, for the task, epic and bug recipes to run before `bd create`. A first reader, who sees the North Star, the epic's title and `skills/task/references/title.md` but never the goal, says what the work delivers, any word it could not place and any style rule the title breaks. A second reader, who sees that reading and the goal but not the title, flags only a reading that would mislead dk about the work or leave him unable to tell. It MUST also flag each `~/` or absolute path in the title or goal that lies in no git repo, since no builder can open a PR for a bead that targets it (sdlc-fa9n).

- The read is advice: a flag, a style note or a read that cannot run each print and exit 0. Nothing else reads titles with a model.
- A script MUST check a title's length (80 characters) and a PR title's type, with no model; ship refuses a PR title that fails it.

So that: "lands as meant": a model that did not write the title catches one that names a part for the whole before it misleads a builder.

**R37.** A project's words MUST be its term nugs, `projects/dk/<repo>/terms/<word>.md` in the vault, one per word: the word, one line of meaning, and an `Avoid:` line of phrases wrong in every context. No file in the repo copies them.

- The pre-push review and the sweep's builder MUST get the project's terms, one line each.
- `sdlc ship` MUST drop a simplify cut that adds an `Avoid:` phrase, and MUST refuse, before simplify and `make check` run, a push whose added Markdown lines hold an `Avoid:` phrase, naming the file, line, phrase and term, unless a `--despite` on the phrase declines it. Code is not checked: a code file, a code span or a fenced block. Nor is a phrase that is itself a term's word. The review's prompt carries the terms for code.
- A diff ship cannot read refuses nothing and says so; a project with no terms folder is not checked.
- An agent MAY make a term, tagged `proposed`, and use it at once; dk endorses it by removing the tag.

So that: "dk's attention": each word means one thing and lives in one place.

**R23.** A task bead's body MUST be written for Claude: its goal, the North Star measure it moves, what it does not cover, and the facts the repo does not state, as fields and bullets, not paragraphs. Each acceptance criterion MUST be one plain sentence naming what a builder will see when it holds; why the work matters is said once, in the Goal and its North Star measure, not in each criterion.

So that: "lands as meant": any Claude given the bead alone builds the right thing without asking.

**R44.** A bead whose change adds or alters lines a person reads MUST quote each line exactly, as it will appear, in its body's `## Lines dk reads` section, and name the golden file that pins them in a `Golden: <path>` line there when the repo has one. Before dk is shown the lines, a fresh agent given only the lines and who reads each MUST say in its own words what each tells its reader, and a line it misreads or stumbles on MUST be rewritten. The agent writes the lines and the build does not wait on dk; he corrects the wording afterwards, in the PR or in use.

- `sdlc ship` MUST refuse a push that adds a line to the golden file that the bead's body and acceptance criteria do not quote whole, in double quotes, naming the file and the line, and MUST refuse when the golden file is missing at HEAD, unless a `--despite` on the line declines it. The pre-push review MUST be given each bead's Lines dk reads, compare the same lines and report each difference.
- A `Golden:` file MUST hold only lines dk reads (a card, a report, a page), never a rendered model prompt, whose reader-facing lines the bead quotes instead.
- A bead with no `Golden:` line starts, sweeps and ships as before. A bead filed before the Lines dk reads section, with its quotes and its `Golden:` line in its acceptance criteria, ships as before.
- In a repo with `docs/voice.md`, the sweep's epic check MUST, before its checker runs, file one needs-dk bead under the epic, "review the words <epic> shows the client's user (<n> lines)", listing each line the epic's merged PRs added or changed in the golden files its beads name, with file and line number, after one cold read of them against `docs/voice.md`; the epic stays open until dk closes it, and no other build waits on it. Once dk closes it, a check whose epic's merged PRs wrote lines in those files that no review listed, such as a gap bead's, MUST file another such bead listing only those lines, and an epic with no such line gets none. A failed cold read MUST still file the bead, saying "cold read failed". The engine MUST NOT write `docs/voice.md`.

So that: "dk's attention": no build waits on dk for wording, a line reaches him already plain, and a line he would change is one place, quoted, to correct.

**R45.** Each requirement MUST end with its source: `(source: dk: <decision id>)` for a settled decision, `(source: dk said: "<quote>", <date>)` for a remark, or `(source: mine)` for Claude's own observation. A task bead MUST name its source once, in a `Source:` line under its Goal, in the same three forms. Only a `dk:` source makes a MUST; a remark or an observation is proposed until dk rules. A bead that changes a contract (schema, relations, SPEC, rules) MUST cite `Follows: <id>` or `Reopens: <id>` after searching closed beads (title and description) and merged PRs, beside the decision nugs that exist, for its topic; the id is a decision nug's, a bead id or a PR number; and a Reopens MUST wait for dk's ruling on the substance (decision 0ae5f010711e).

So that: "lands as meant": a passing remark does not harden into a rule that dk then reverses.

**R99.** (adds) A change on trial that no tournament or learn pass settles MUST carry its bet as a bead labelled bet, deferred until the day its reading is due, with bd metadata replay (a command that prints the reading), baseline (the value and the day it was read) and expected (the value the change should reach); its body MUST hold a ## Bet section naming the change and how to undo it, and the step to take on held, on not held and on not read (source: dk said: "you need a way to persist experimentation and improvement across sessions", 2026-12-08).

So that: "dk's attention": a session that knows nothing can settle the bet cold.

Check: `TestStatusDue` (a bet bead with no `replay` prints as incomplete).
