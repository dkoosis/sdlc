# sdloop

The spec is `assignment.md`; only dk edits it. Its decision rules apply to all work here. Go, Kong and the standard library.

Start sessions with `./cc` (clean `~/.claude-sdloop` config). In a session started any other way, user-level rules and the old sdlc's status don't apply here; this file and the spec do.

## Working

- Least code that does the job. Plain functions and structs; nothing for later. One way to do each thing.
- Tests check behavior the spec cares about, nothing else.
- One task at a time: run `bin/sdlc` and take the step it names. Each task ships as a PR from a branch, naming the bead; `make check` green first. `bin/sdlc --review` names the review path and its reason; `--summon <pr>` asks that path's reviewer (`reviewers.tsv`). On the dk path, dk merges. Straight to `main` only when the change is nothing but `.beads/`.
- Title each bead with what will be true when it's done, in words dk understands reading it cold.
- At the end of a session, look at the whole repo and delete what doesn't earn its place: code, tests, docs or process. Then tell dk in a few lines what changed and what's next, and leave a handoff on the epic for the next session, for example: `bd comments add sdloop-8s8 "handoff: built the engine core; decided the North Star lives in the vault; next: the banner (8s8.2) once dk approves the North Star draft"`.

## Parts

- `cmd/sdlc/`: the engine. `sdlc` prints where the current epic stands for the agent; `sdlc --banner` renders it for dk (on demand: `! bin/sdlc --banner`); `sdlc --hook` feeds the SessionStart hook in `.claude/settings.json`. `make build` keeps `bin/sdlc` current.

Everything else is support: the gate (`Makefile`, CI, the lint rules), `.sandbox/` (makes the repo self-sufficient in a QA sandbox), `.beads/`, and `cc`.

`make check` runs vet, lint, test and build, with no network.
