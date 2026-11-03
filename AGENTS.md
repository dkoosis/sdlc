# sdlc

The spec is `SPEC.md`. Its decision rules apply to all work here. Go, Kong and the standard library.

Sessions start with plain `claude` and the sdlc plugin enabled (README, Using it).

## Working

- Least code that does the job. Plain functions and structs; nothing for later. One way to do each thing.
- Add no reviewer, review mode or check until `bin/sdlc --outcomes` shows both falling: the non-test lines of Go, to under 11,500, and the PRs reworked within 14 days, to 4 of the last 50 or fewer (dk, 2026-11-02).
- Title each bead by `skills/task/references/title.md`: what will be true when it's done, and short. Its PR and its commit use the same title.
- Don't `git log` after a commit, or `diff --stat` before `diff`.
- Only merged work is installed. Agents merge what needs no review, unasked; dk merges on GitHub and runs nothing locally; the next session's report installs it.
- At the end of a session, look at the whole repo and delete what doesn't earn its place: code, tests, docs or process. Then tell dk in a few lines what changed and what's next; the next banner repeats it, and `/sdlc:wrap` reviews the session when dk asks.

## Review

The reviewer reads this section. Check the diff against the bead's acceptance criteria. Then, by what changed:

- `AGENTS.md`, `CLAUDE.md`, `.claude/`, `.claude-plugin/`, `hooks/`, `bin/sdlc`: an agent reading it cold must not guess, and it must not contradict `SPEC.md`.
- `Makefile`, `.golangci*`, `.github/`: the floor is vet, gofmt, golangci's standard linters, the tests and the build, with no network. A check above the floor stays only while it pays for itself (spec rule 6).
- `cmd/sdlc/`: the report and the next step stay true to bd and git; nothing added for later.

The metric: `bin/sdlc --outcomes` gives each reviewer's addressed rate and cost per addressed finding on its last 20 PRs; on the last 50, its escape ratio and the rework rate by rating; and whether each handoff's step was taken.

## Parts

`cmd/sdlc/` is the engine; `bin/sdlc --help` lists its commands, and `bin/sdlc` rebuilds it when the source is newer. `make check` runs vet, lint, test, build and budget, with no network.
