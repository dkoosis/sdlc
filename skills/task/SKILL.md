---
name: task
description: Writes a task bead with its goal and acceptance criteria. Its title names the done state, and it says what will be true. Use when breaking an epic into work an agent can build without guessing.
---

Stored in bd as a child bead of its epic. The body
is written for Claude and the title for dk (README, Two readers): fields and
bullets, no paragraph longer than two sentences. The body holds `## Goal`
and `## Givens`; the acceptance criteria go in their own field. The exemplar
is `references/exemplar.md`.

A bead is open with an owner, closed, or not a bead (decision
5351a9fab8af): a measurement is a dated comment on the epic, a deferred
design an inquiry nug. A deferred bead has a date (`bd defer <id> --until
<date>`) and a one-line comment saying why.

1. Read the exemplar and the epic's body (`bd show <epic>`).
2. Title it by `references/title.md`. Run `sdlc title --parent <epic> --goal "…" "…"`
   with the goal step 3 writes, and fix once what it flags.
3. Write `## Goal`: one or two sentences in the present tense, what is
   true when this is done, naming the epic.
   Then, after a blank line, two fields, one a line:
   `North Star measure: …`, the measure the epic names, copied;
   `Not: …`, what a reader might expect it to cover that it does not,
   and where that work lives.
4. Read the draft as a stranger. Each fact you would need that the repo
   does not state is a bullet under `## Givens`: where the code to change
   is, what dk decided and when, what a sibling bead leaves to this one.
   None, no heading. No other heading: the acceptance criteria say what.
5. Write the acceptance criteria, one clause a line: each line becomes one
   box in the PR's checklist, word for word. Every clause names
   something seen (a file, a command's output, a test that fails) and is
   false while the feature is off; never "X works". It ends in a short
   `so that …` naming the North Star measure it moves, before any test it
   names last. A clause names behaviour
   at the highest boundary that proves it (the binary's `run()`, else the
   exported API). It names an internal function only for a parser, an
   injected fault or a race. If the work writes a file, one clause starts `Fails safe:` and says what a failed run leaves
   (a run never replaces the last good file with one holding less), tested
   over one table of failure inputs. A clause read from a measurement
   longer than a few minutes, as a replay, ends the criteria with
   the line `Replay: <command>`, a command that exits 0 when its reading meets
   the clause: the builder does not run it, and the sweep runs it on the
   PR, under a limit of its own, before it merges. Does the change add or
   alter lines a person reads, such as a message, a label or a prompt? Then
   quote each line exactly in the acceptance criteria and add the line
   `Golden: <path>` naming the repo's golden file that pins them (a file of lines dk reads, such as a card, a report or a page, never a rendered model prompt: quote its reader-facing lines in the acceptance instead), and
   write the lines yourself (SPEC.md R44). In a repo with `docs/voice.md`,
   write a line a client's user reads from docs/voice.md, the lines dk
   picked as that user's voice. The build does not wait on dk;
   he corrects the wording afterwards, once an epic, in the words review
   the sweep files before the epic closes. Check them against `assets/checklist-requirements.md`.
   End each clause with its source, after the `so that`: `(source: dk:
   <decision id>)`, `(source: dk said: "<quote>", <date>)` or `(source:
   mine)`. Only a `dk:` source makes a MUST; a remark or your own
   inference is proposed (decision 0ae5f010711e; SPEC.md R45).
   Does the bead change a contract (schema, relations, SPEC, rules)? Search
   the decisions on its topic (`mnemd recall --kind reference/decision`)
   and cite `Follows: <id>` or `Reopens: <id>` in Givens. A Reopens waits
   for dk's ruling on the substance, not only the words.
6. Create it and lint it:

       bd create --parent <epic> --title "…" \
         --acceptance "…" --body-file -
       bd lint <id>

7. If it must wait for another bead: `bd dep add <this> <the one it waits for>`.
   A piece with an unanswered question is not a task yet: file the question
   (`/mnemd:decision`, step 3).

## Tests, then code

The acceptance criteria name the tests before any code exists. The builder
writes the failing tests first, then code until they pass. Show the tests
bite: break the feature on purpose and watch them turn red. Add a case to a
boundary test before adding a test. Each fake of an external system has a
contract test against the real thing, or a stated reason it cannot. An agent
that did not build it then verifies the change from the acceptance criteria, not the
builder's tests (SPEC.md R26).

*Source: sdlc-old `exemplars/build/reference-exemplar-tests-then-code.md` (sdlc-old
PR #698: a 1,438-line suite moved beside the Go port with 40 lines changed,
266/266 green, a planted mutant turns 6 red).*
