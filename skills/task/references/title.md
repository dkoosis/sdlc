# Writing a title

One title serves a bead, its PR and its commit. The task recipe, the epic recipe and the bug recipe write it. The commit recipe and the PR recipe use it again.

## Who reads a title

dk reads titles in a list: `bd list`, the GitHub PR page, `git log --oneline`. He does not know the work. He uses the titles to decide which work needs his attention. A title has 60 characters or fewer: a list shows that many. A good title states what will be true when the work is done, in words dk already uses. A term made during the session is not a word dk knows. An epic's title states what dk will be able to do or see when it closes.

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
5. If the title is longer than 60 characters, look for two outcomes in it. Keep the main outcome in the title. Put the second outcome in the body, or make a second task for it.
6. Read the title in the list with the other titles. If dk can confuse it with another title, add the word that shows the difference.

## On a PR and its commit

Put a Conventional Commits type before the title, with no scope in brackets: `fix: banner shows the handoff after an epic closes`. The types are feat, fix, docs, refactor, test, chore, perf, build, ci, style and revert.

`sdlc` names a PR whose title has no type, or has a scope, as the next step. Nothing blocks a long title; `sdlc wrap` gives each title the session wrote a cold read and prints the ones it flags.
