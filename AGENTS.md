# sdloop

We are building an SDLC that steers each step of the work toward "done", so our agents deliver better software for the same effort. The spec is `assignment.md`; only dk edits it. Its decision rules apply to all work here. Go, Kong and the standard library.

## Working

- Least code that does the job. Plain functions and structs; nothing for later. One way to do each thing.
- Tests check behavior the spec cares about, nothing else.
- One task at a time from beads (`bd ready`). Small commits straight to `main`, naming the bead. `make check` green before each.
- At the end of a session, look at the whole repo and delete what doesn't earn its place: code, tests, docs or process. Then tell dk in a few lines what changed and what's next, and leave a handoff on the epic for the next session, for example: `bd comments add sdloop-8s8 "handoff: built the engine core; decided the North Star lives in the vault; next: the banner (8s8.2) once dk approves the North Star draft"`.

## Parts

- `cmd/sdlc/`: the engine. `sdlc` prints where the current epic stands for the agent; `sdlc --banner` renders it for dk (on demand: `! bin/sdlc --banner`); `sdlc --hook` feeds the SessionStart hook in `.claude/settings.json`, which shows the banner at session start and after `/clear`. `make build` keeps `bin/sdlc` current.
- Epic state lives in beads: the stage is set with `bd set-state <epic> stage=<name> --reason "…"` (which records the move) and read with `bd state <epic> stage`, handoffs are comments on the epic, and open questions are child beads labeled `needs-dk`.

Everything else is support: the gate (`Makefile`, CI), the fleet lint pack, `.sandbox/`, `.beads/`, and `cc`, which starts Claude Code with the clean `~/.claude-sdloop` config.

`make check` runs vet, lint, test, build and pack-drift; `make check-local` skips the network.
