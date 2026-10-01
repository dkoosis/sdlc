# Writing a title

One title serves a bead, its PR and its commit. The task recipe, the epic recipe and the bug recipe write it. The commit recipe and the PR recipe use it again.

## Who reads a title

dk reads titles in a list: `bd list`, the GitHub PR page, `git log --oneline`. He does not know the work. He uses the titles to decide which work needs his attention. A list shows approximately 60 characters of each title. A good title has 60 characters or fewer. It states what will be true when the work is done. It uses words dk already knows. A term made during the session is not a word dk knows.

## Good titles

dk picked these.

- sdloop plugin loads three rules into every session
- review bots only post to PR when asked
- SPEC.md (numbered requirements) replaces assignment.md
- bead, PR, and commit have the same short title
- The engine is named sdloop, not sdlc
- sdloop plugin stops agents from printing secrets

Each title starts with the subject of the change. One verb then gives the new state of the subject.

## How to write one

1. Write one sentence, of any length, that states what will be true when the work is done.
2. Find the subject of the change in that sentence: the file, command or part that dk knows by name. Start the title with this subject.
3. Give the new state of the subject with one verb.
4. Put the reason and the method in the body.
5. If the title has more than 60 characters, look for two outcomes in it. Keep the main outcome in the title. Put the second outcome in the body, or make a second task for it.
6. Read the title in the list with the other titles. If dk can confuse it with another title, add the word that shows the difference.

## On a PR and its commit

Put a Conventional Commits type before the title, with no scope in brackets: `fix: banner shows the handoff after an epic closes`. The types are feat, fix, docs, refactor, test, chore, perf, build, ci, style and revert. The 60 characters do not include the type.

`sdloop` names a PR whose title breaks this as the next step, and `sdloop wrap` lists the open beads whose titles are longer than 60 characters.
