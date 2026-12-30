---
name: task
description: Writes a task bead with its goal and acceptance criteria. Its title names the done state, and it says what will be true. Use when breaking an epic into work an agent can build without guessing.
---

Stored in bd as a child bead of its epic. The body
is written for Claude and the title for dk (README, Two readers): fields and
bullets, no paragraph longer than two sentences. The body holds `## Goal`,
`## Givens` and, when the change adds or alters lines a person reads,
`## Lines dk reads`; the acceptance criteria go in their own field. The
exemplar is `references/exemplar.md`.

A bead is open with an owner, closed, or not a bead (decision
5351a9fab8af): a measurement is a dated comment on the epic, a deferred
design an inquiry nug. File one only for work someone waits for: a small
fault is fixed in the PR at hand, and an improvement no one asked for is
dropped. A deferred bead has a date (`bd defer <id> --until
<date>`) and a one-line comment saying why.

## A bet bead

A change on trial (a hook on half of sessions, a setting, a merged PR
whose gain shows only weeks on) gets a bet bead: a deferred bead that a
session knowing nothing of the trial can settle on the day it is due.
`sdlc status --due` lists it from that day (R99, R100).

- Label `bet`.
- Deferred until the day the reading is due: `bd defer <id> --until <date>`.
- Three metadata keys, set with `bd update <id> --set-metadata k=v`:
  `replay`, a literal command that prints the reading, with no
  placeholder, as the Replay: line asks; `baseline`, the value before the
  change and the day it was read, or `not read`; `expected`, the reading
  that holds the bet.
- A `## Bet` section in the body, after the Givens (after the Goal when there are none), with four lines:

      ## Bet

      Change: <the PR, hook or setting on trial>; undo: <how to remove it>.
      On held: <the step that keeps it>.
      On not held: <the step that removes it>.
      On not read: defer once more with the reason in a dated comment; if it is still not read then, remove the change.

The exemplar quotes one whole (`references/exemplar.md`).

## Good acceptance criteria

Each criterion is a plain sentence a builder can check and dk understands
on first read. It says what anyone will see when the work is done: a file,
a command's output, a test that fails today. "The banner works" cannot be
checked; "the banner names /sdlc:task for an epic with a charter" can.
Each line becomes one box in the PR, copied word for word, so one line
says one thing. Why the work matters is said once, in the Goal and its
North Star line; a criterion says what to check and stops.

A criterion names what this bead alone makes true. `sdlc ship` and CI each
run `make check`, which proves the build and the short tests for every
bead; the daily `make audit` runs every scenario. So a criterion asks for
one test or scenario: the one this work adds, or the one that already
covers the behaviour it changes, as "TestLastRecap passes unchanged". The
builder runs it by name, in seconds. A run of every test takes ten minutes
and holds up each bead behind it.

A condition that can only come true after the merge, such as a deploy or a
sign-in, goes on the epic, not in a task's acceptance: `sdlc ship` judges
each criterion before the merge, and refuses one that cannot be met yet.

A few lines keep a fixed form, because a tool reads them or because
leaving them out has gone wrong before:

- `Fails safe: …`, when the work writes a file or a store: what a failed
  run leaves, shown by one table of failure inputs. Without it, a failed
  run has replaced the last good file with one holding less.
- ``Replay: `<command>` ``, on a line of its own, when a criterion is read
  from a measurement longer than a few minutes: a command that exits 0 when
  the reading meets the criteria. The builder does not run it; the sweep runs
  it on the PR before it merges. Without it, a PR merged before its
  measurement showed the change made things worse. Write the literal command
  in backticks, ready to paste into a shell, with no placeholder: the sweep
  runs the first backticked span and holds the PR when there is none, as
  "the comment's command exits 0" once held two green PRs. A criterion that
  can only be read after the merge, as a reading seven days on, goes on the
  epic's check, not on the bead's Replay: before the merge it can never pass.

## Lines dk reads

When the change adds or alters lines a person reads (a refusal, a banner,
a report line, a label), write them in the body's `## Lines dk reads`, not
inside a criterion. Quote each line exactly, as it will appear, with a real
example in each variable part, so the golden file can hold the same line.
Write it to the person who reads it, as you would say it to them: what
happened and what to do next. End the section with `Golden: <path>`, on a
line of its own, when the repo has a golden file that pins them: a file of
lines dk reads, such as a card, a report or a page, never a rendered model
prompt. `sdlc ship` refuses a golden line the bead does not quote, and the
pre-push review compares the two (SPEC.md R44). A criterion points at the
lines ("health prints the matching stop line from Lines dk reads") and
does not repeat them. In a repo with `docs/voice.md`, write a line a
client's user reads from docs/voice.md, the lines dk picked as that
user's voice.

Then give them a cold read. Hand the lines to a fresh subagent with no
other context than who reads each one and when ("an agent sees this when
its Bash call is blocked"). Ask it to say in its own words what each line
tells the reader and what the reader would do next. Where its reading
differs from what you meant, or it stumbles, rewrite the line and read it
again. Only then show dk. Lines written inside a clause have come out
cramped, and dk had to point at each before it became plain.

The build does not wait on dk: he corrects the wording in the PR, or in
the words review the sweep files before an epic closes in a repo with
`docs/voice.md`.

## Steps

1. Read the exemplar and the epic's body (`bd show <epic>`).
2. Title it by `references/title.md`. Run `sdlc title --parent <epic> --goal "…" "…"`
   with the goal step 3 writes, and fix once what it flags. A file it
   names as outside any git repo cannot be built into a PR: file the bead
   in the repo that holds it, or edit it by hand.
3. Write `## Goal`: one or two sentences in the present tense, what is
   true when this is done, naming the epic.
   Then, after a blank line, three fields, one a line:
   `North Star measure: …`, the measure the epic names, copied;
   `Not: …`, what a reader might expect it to cover that it does not,
   and where that work lives;
   `Source: …`, where the work comes from: `dk: <decision id>`,
   `dk said: "<quote>", <date>` or `mine`. Only a `dk:` source makes a
   MUST; a remark or your own inference is proposed until dk rules, so it
   does not harden into a rule he then reverses (decision 0ae5f010711e;
   SPEC.md R45). A `dk said:` quote is his words, read in his own message
   or transcript, with the date he wrote them. A plan step, a summary or
   your own earlier text is not dk, even when he let it stand: such a
   source is `mine`, and the condition it sets is marked as your proposal
   in the Goal and in each Given or criterion that carries it. A plan
   step Claude wrote once became a `Source: dk` blocker dk never set.
4. Read the draft as a stranger. Each fact you would need that the repo
   does not state is a bullet under `## Givens`: where the code to change
   is, what dk decided and when, what a sibling bead leaves to this one.
   None, no heading. A bead that changes a contract (schema, relations,
   SPEC, rules) searches for earlier choices on its topic, one short word
   at a time, since each search matches a substring:
   `bd search "<word>" --status closed` (titles),
   `bd list --status closed --desc-contains "<word>"` (descriptions),
   `gh pr list --state merged --search "<word>"`, and `mnemd recall --kind
   reference/decision <word>` for the decision nugs that exist. It cites
   `Follows: <id>` or `Reopens: <id>` here, the id a nug's, a bead id or a
   PR number (`#123`), so it cannot undo a decision unseen; a Reopens is a
   needs-dk bead, and the work waits for dk's ruling on the substance, not
   only the words.
5. Write the acceptance criteria and, when there are any, the Lines dk
   reads with their cold read, as the sections above describe.
6. Read it back once as the builder and once as dk. What did the epic or
   dk ask that no line covers? What happens on bad input or a failed run?
   What must it not do? Each answer is a criterion, a Given or a `Not:`.
7. Create it and lint it:

       bd create --parent <epic> --title "…" \
         --acceptance "…" --body-file -
       bd lint <id>

   An agent that will build the bead itself claims it as soon as it is
   filed, with `bd update <id> --claim`, so a running sweep leaves it alone
   (`heldElsewhere`, `cmd/sdlc/next.go`, skips a claimed bead).
   When dk says merged work is wrong or not what he meant, the bead's goal
   quotes his words and it is created with `--labels dk-correction
   --metadata '{"corrects":"#<PR>"}'`, naming the merged PR, so `sdlc
   --outcomes` counts that PR against lands as meant (R94).

8. If it must wait for another bead: `bd dep add <this> <the one it waits for>`.
   A piece with an unanswered question is not a task yet. A question is dk's
   only when it turns on his priorities, money, a message to a person, or
   lasting work he did not ask for (a new model, dependency, port, service
   or cost), or when its answer would reverse a decision of his or could not
   be undone. Settle every other one yourself: the option you would
   recommend is a Given, marked as yours, with its reason. Ask no one, dk or
   another, what their own recorded words already answer or how they do
   their own job.
   File one that is dk's as a needs-dk bead, `bd create "<question>" --parent <epic> --labels
   needs-dk --description "<options; I recommend …>"`.
   A bead that waits on the answer of someone other than dk is labelled
   `hold`, which keeps it out of the sweep: `bd label add <this> hold`,
   then `bd comments add <this> "Held: <who must answer what>"`. Remove
   the label once they answer.

## Tests, then code

The acceptance criteria name the tests before any code exists. The builder
writes the failing tests first, then code until they pass. Show the tests
bite: break the feature on purpose and watch them turn red. Test at the
highest boundary that proves the behaviour: the binary's `run()`, else the
exported API; an internal function only for a parser, an injected fault or
a race. Add a case to a boundary test before adding a test. Each fake of
an external system has a contract test against the real thing, or a stated
reason it cannot. An agent that did not build it then verifies the change
from the acceptance criteria, not the builder's tests (SPEC.md R26).

*Source: sdlc-old `exemplars/build/reference-exemplar-tests-then-code.md` (sdlc-old
PR #698: a 1,438-line suite moved beside the Go port with 40 lines changed,
266/266 green, a planted mutant turns 6 red).*
