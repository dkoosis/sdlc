# sdloop

The spec is `SPEC.md`; only dk edits it. Its decision rules apply to all work here. Go, Kong and the standard library.

Sessions start with plain `claude` and the dk plugin enabled (README, Using it). User-level rules and the old sdlc's status don't apply here; this file and the spec do.

## Working

- Least code that does the job. Plain functions and structs; nothing for later. One way to do each thing.
- Tests check behavior the spec cares about, nothing else.
- Title each bead by `skills/task/references/title.md`: what will be true when it's done, and short. Its PR and its commit use the same title.
- At the end of a session, look at the whole repo and delete what doesn't earn its place: code, tests, docs or process. Then tell dk in a few lines what changed and what's next, and leave the handoff for the next session with `bin/sdloop wrap` (`skills/wrap/SKILL.md`).

## Review

The reviewer reads this section. Check the diff against the bead's acceptance criteria. Then, by what changed:

- `AGENTS.md`, `CLAUDE.md`, `.claude/`, `.claude-plugin/`, `hooks/`, `bin/sdloop`: an agent reading it cold must not guess, and it must not contradict `SPEC.md`.
- `Makefile`, `.golangci*`, `.github/`: the floor is vet, gofmt, golangci's standard linters, the tests and the build, with no network. A check above the floor stays only while it pays for itself (spec rule 6).
- `cmd/sdloop/`: the report and the next step stay true to bd and git; nothing added for later.

The metric: `bin/sdloop --outcomes` lists the last 50 merged PRs and whether a `fix:` commit touched its files within 14 days. A fixed PR means a line here was missing. Add it.

## Parts

- `cmd/sdloop/`: the engine. `sdloop` prints the North Star, the current epic, the last handoff and the next step (on demand: `! bin/sdloop`); `sdloop --hook` feeds the same report to the SessionStart hook in `hooks/hooks.json`, followed by the rules kept in every session's context (`cmd/sdloop/rules.md`); in a repo bd does not track, it gives the rules alone. `sdloop wrap` is the end-of-session gate: it shows what changed since the last handoff and writes the next one. `sdloop ship` pushes the branch and opens its PR from its bead. `sdloop merge <pr>` merges a PR that is green and answered. `bin/sdloop` builds the engine into `.bin/` whenever the source is newer.

Everything else is support: the gate (`Makefile`, CI, the lint rules), `.beads/`, and the plugin manifests in `.claude-plugin/`.

`make check` runs vet, lint, test and build, with no network.
