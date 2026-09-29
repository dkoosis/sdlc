# sdloop

We are building an SDLC that steers each step of the work toward "done", so our agents deliver better software for the same effort. We start small and grow it only as fast as we can keep it understood, measuring as we go so each addition earns its place. The first attempt drowned in its own machinery; this one stays small and legible.

The spec is `assignment.md`, frozen; only dk edits it. dk dropped its 200-line budget (§13); the rule and fact budgets stand. Go, Kong and the standard library.

> The experiment is allowed to be too simple. It is not allowed to become complicated without evidence. (§20)

## Working

- Least code that does the job. Plain functions and structs; nothing for later. One way to do each thing.
- Tests check behavior the spec cares about, nothing else.
- Process earns its keep too. No new step, check, test layer or doc unless it clearly pays for itself.
- One task at a time from beads (`bd ready`). Small commits straight to `main`, naming the bead. `make check` green before each.
- Ask dk before adding a dependency, tool or new part of the system.
- If it stops fitting in dk's head, stop and simplify.
- At the end of a session, look at the whole repo and delete what doesn't earn its place: code, tests, docs or process. Then tell dk in a few lines what changed and what's next.

## Parts

- `cmd/sdlc/`: the CLI, exactly `observe`, `next`, `check` (§9).
- `internal/sdlc/`: snapshot, rule table, `Route`, evidence store.
- `.git/sdlc/`: `config.json` (check command, base tree; dk writes it for now) and append-only evidence. Never in the working tree (§5).
- `cases/`: the routing specification (§8).
- Not built yet: the Stop hook (§16) and `harness/` (§14).

Everything else is support: the gate (`Makefile`, CI), the fleet lint pack, `.sandbox/`, `.beads/`, and `cc`, which starts Claude Code with the clean `~/.claude-sdloop` config. No old-SDLC tooling (`conform-to-sdlc`, `selfcheck`, `.sdlc/`, `snipe`); the §14 context audit depends on it.

`make check` runs vet, lint, test, build and pack-drift; `make check-local` skips the network.
