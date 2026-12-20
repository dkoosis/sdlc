# sdlc

The spec is `SPEC.md`. Its decision rules apply here. Go, Kong and the standard library.

## Working

- Straightforward, well-organized code: reuse before adding. Plain functions and structs; nothing for later. One way to do each thing.
- Add no reviewer, review mode, check, or line in `skills/review/references/findings.md` or the Review section, until `--outcomes` shows rework at 4 of the last 50 PRs or less.
- The North Star's five measures steer all work: lands as meant, lands without rescue, dk's attention, bloat and documents hold. Two limits bound it: lead time for changes and cost. A new rule or check names one. Want more? Reread them.
- Title each bead by `skills/task/references/title.md`. Its PR and its commit use the same title.
- Don't `git log` after a commit, or `diff --stat` before `diff`.
- Only merged work is installed. Agents merge every PR that is green, reviewed and has every finding answered, unasked; dk merges nothing and runs nothing locally; the next session's report installs it.
- At a session's end, look at the whole repo and delete what doesn't earn its place: code, tests, docs or process. Then tell dk what changed and what's next; the next banner repeats it, and `/sdlc:wrap` reviews the session when dk asks.
- Files here are public: give reasons in words, not dk's quote or date. No client names.

## Review

The reviewer reads this section. Check the diff against the bead's acceptance criteria. Then, by what changed:

- `AGENTS.md`, `CLAUDE.md`, `.claude/`, `.claude-plugin/`, `hooks/`, `bin/sdlc`: an agent reading it cold must not guess, and it must not contradict `SPEC.md`.
- `Makefile`, `.golangci*`, `.github/`: the gate is ferret's lint set and bugclasses rules. Extras must pay (spec rule 6).
- A raised ceiling in the `Makefile` that its bead does not justify: flag it.
- `cmd/sdlc/`: the report and the next step stay true to bd and git; nothing added for later.

## Parts

`cmd/sdlc/` is the engine, which `bin/sdlc` rebuilds when the source is newer; `--help` lists its commands. `make check` is the gate (`make help`). The mod `hooks/register.tsx` paints `sdlc status --sweep` above the prompt; `claude plugin test .` tests it.
