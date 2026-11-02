# Writing a title

One title serves a bead, its PR and its commit. The task recipe, the epic recipe and the bug recipe write it. The commit recipe and the PR recipe use it again.

## Who reads a title

dk reads titles in a list: `bd list`, the GitHub PR page, `git log --oneline`. He does not know the work. He uses the titles to decide which work needs his attention. A title has 80 characters or fewer: a list shows about that many. A good title states what will be true when the work is done, in words dk already uses. A term made during the session is not a word dk knows. An epic's title states what dk will be able to do or see when it closes.

## Good titles

dk picked these.

- sdlc plugin supplies the rules kept in context (no rule files)
- review bots only post to PR when asked
- SPEC.md (numbered requirements) replaces assignment.md
- bead, PR, and commit have the same short title
- sdlc plugin stops agents from printing secrets
- beads are clear to dk by title and buildable by any Claude (an epic)

Each title starts with the subject of the change. One verb then gives the new state of the subject.

## How to write one

1. Write one sentence, of any length, that states what will be true when the work is done. For an epic, what dk will be able to do or see.
2. Find the subject of the change in that sentence: the file, command or part that dk knows by name. Start the title with this subject.
3. Give the new state of the subject with one verb.
4. Put the reason and the method in the body.
5. If the title is longer than 80 characters, look for two outcomes in it. Keep the main outcome in the title. Put the second outcome in the body, or make a second task for it.
6. Read the title in the list with the other titles. If dk can confuse it with another title, add the word that shows the difference.

## Orwell's rules

A title follows Orwell's six rules, as they apply to a title:

1. No figure of speech: say the thing itself.
2. No long word where a short one will do.
3. Cut every word you can.
4. Active voice: the subject does the verb.
5. No jargon and no word made up for the work, when an everyday word will do.
6. Break any of these rules sooner than write a title that reads badly.

✗ a change is done only once a non-builder verifies it: "non-builder" is made up, "done only once" hides the verb, and it does not start with what changes.
✓ SPEC.md requires a second agent to verify each change

## No click-speak

Click-speak makes the reader wait for the fact, or tells them how to react to it, and dk distrusts a title that does it (nug 8452821b92b3). A title delivers a fact, not a promise of one, and shows what changes, not that it matters. The shapes a title takes:

| Shape | ✗ | ✓ |
|---|---|---|
| Teaser: a weight or count, the noun held back | the title check that matters | sdlc ship reads each PR title cold |
| Slogan: an aphorism where a fact belongs | titles say what, not how | title.md requires the subject first |
| Made-up contrast: a "not Y" nobody claimed | sdlc ship reads the title, not the code | sdlc ship reads each PR title cold |
| Unpoisoned food: what it will not do, as the selling point | sdlc ship never ships a bad title | sdlc ship refuses a title the cold read flags |
| Amplifier: a word that rates the change | merge is much faster now | sdlc merge waits 10s for CI, down from 60s |

## On a PR and its commit

Put a Conventional Commits type before the title, with no scope in brackets: `fix: banner shows the handoff after an epic closes`. The types are feat, fix, docs, refactor, test, chore, perf, build, ci, style and revert.

`sdlc` names a PR whose title has no type, or has a scope, as the next step.

`sdlc` also refuses a title over 80 characters, with no model.

A cold read checks that a title tells dk what the work delivers. One model that did not write the title says what it thinks the work delivers, and notes any rule above the title breaks; another compares that reading with the bead's goal, and flags the title only if the reading would mislead dk or leave him unable to tell. A style note is advice and refuses nothing.

The task, epic and bug recipes run `sdlc title --goal "…" "…"` before `bd create`: fix what it flags once, then the title stands. `sdlc ship` reads a PR title only when it differs from its bead's, and refuses a flagged one once: send it again, or use `--despite 'title: <why it stands>'`, and it goes on. `sdlc wrap` reads each bead title the session wrote against its description and prints what it flags and notes.
