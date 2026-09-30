# sdloop

The spec is `assignment.md`; only dk edits it. Its decision rules apply to all work here. Go, Kong and the standard library.

Start sessions with `./cc` (clean `~/.claude-sdloop` config). In a session started any other way, user-level rules and the old sdlc's status don't apply here; this file and the spec do.

## Working

- Least code that does the job. Plain functions and structs; nothing for later. One way to do each thing.
- Tests check behavior the spec cares about, nothing else.
- One task at a time: run `bin/sdlc` and take the step it names. Each task ships as a PR from a branch, naming the bead; `make check` green first. Every PR gets a model review: comment `@codex review`, answer each finding, and land when CI is green and every finding is answered. dk merges only what spends money (spec rule 2). Straight to `main` only when the change is nothing but `.beads/`.
- Title each bead with what will be true when it's done, in words dk understands reading it cold.
- At the end of a session, look at the whole repo and delete what doesn't earn its place: code, tests, docs or process. Then tell dk in a few lines what changed and what's next, and leave a handoff on the epic for the next session, for example: `bd comments add sdloop-8s8 "handoff: built the engine core; decided the North Star lives in the vault; next: the banner (8s8.2) once dk approves the North Star draft"`.

## Review

The reviewer reads this section. Check the diff against the bead's acceptance criteria. Then, by what changed:

- `AGENTS.md`, `CLAUDE.md`, `.claude/`, `cc`: an agent reading it cold must not guess, and it must not contradict `assignment.md`.
- `Makefile`, `.golangci*`, `.github/`: the floor is vet, gofmt, golangci's standard linters, the tests and the build, with no network. A check above the floor stays only while it pays for itself (spec rule 6).
- `cmd/sdlc/`: the report and the next step stay true to bd and git; nothing added for later.

The metric: `bin/sdlc --outcomes` lists the last 50 merged PRs and whether a `fix:` commit touched its files within 14 days. A fixed PR means a line here was missing. Add it.

## Parts

- `cmd/sdlc/`: the engine. `sdlc` prints the North Star, the current epic, the last handoff and the next step (on demand: `! bin/sdlc`); `sdlc --hook` feeds the same report to the SessionStart hook in `.claude/settings.json`. `make build` keeps `bin/sdlc` current.

Everything else is support: the gate (`Makefile`, CI, the lint rules), `.beads/`, and `cc`.

`make check` runs vet, lint, test and build, with no network.
