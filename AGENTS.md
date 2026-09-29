# sdloop

## North Star

We are building an SDLC that steers each step of the work toward "done", so our agents deliver better software for the same effort. We start small and grow it only as fast as we can keep it understood and under control, measuring as we go so each addition earns its place.

This is a second attempt; the first grew into chaos. Staying small and understood is the method, not a phase.

## Spec

The spec is `assignment.md`. It is frozen; only dk edits it. Go, Kong and the standard library.

> The experiment is allowed to be too simple. It is not allowed to become complicated without evidence. (§20)

dk dropped §13's 200-line production budget on 2026-09-29; the session review below replaces it. The rule and fact budgets still stand.

## How to code

- Write the least code that makes the current bead's acceptance true. Nothing for later.
- Plain functions and structs. No interfaces, generics, goroutines, options or config until a real case demands one.
- One way to do each thing. Before adding code, find what already does it; extend or delete it rather than adding a second.
- A file reads top to bottom. Names say what things are. Comments say why, and cite the assignment section a rule comes from.
- Tests check behavior the spec cares about. No tests of tests, of Kong, or of the standard library.
- Delete freely: dead code, unused parameters, anything speculative.

## How to stay focused

- One bead at a time: claim, finish, `make check`, commit, close. Then the next.
- Stay inside the bead. Anything else you notice becomes a one-line bead, not a detour.
- Keep commits small enough to read in one sitting. Split any change over about 150 lines.
- Ask dk before adding a dependency, a tool or a new part (see Parts).
- If the work stops fitting in dk's head, stop and simplify before going on.
- End each piece of work with a short report: what changed, what is green, what is next.

## End every session with a review

No session ends without it. Architecture first, because that is where the first attempt got fat:

- Does every file belong to a listed part? Delete it, or bring it to dk.
- Does each part still earn its place against the North Star?
- Could two parts be one?
- Can the whole architecture still be explained in a few sentences? If not, stop and simplify.

Then read the whole repo, not just today's diff, and delete:

- noise: dead code, unused parameters, stale comments and docs;
- overwrought tests: tests of tests, of Kong or the standard library, duplicates;
- overengineering: abstraction, options or generality no current case needs;
- side shows: anything not moving the controller or the harness toward the North Star.

Commit the cuts under their own bead, and report what went.

## Tasks

Tasks live in beads: `bd ready` finds work, `bd prime` prints the command reference. No TODO lists or markdown plans. dk's open decisions are beads labeled `needs-dk`.

## Build and test

```bash
make check        # vet + lint + test + build + pack-drift
make check-local  # the same without network; done in a QA sandbox
```

`make test` includes the budget and case tests. Lint findings stay at zero.

## Parts

This is the whole system. A part is anything with its own name: a package, command, evidence file, config field, directory or concept. A new part needs dk's approval before it is built.

The controller (§1–§13):

- `cmd/sdlc/`: the CLI, exactly `observe`, `next`, `check` (§9).
- `internal/sdlc/`: the snapshot, the rule table and `Route` (§6–§7), and the evidence store. `budget_test.go` enforces the rule and fact budgets (§13).
- `.git/sdlc/`: `config.json` (check command, base tree; dk writes it until the harness does) and append-only evidence (§5). Never in the working tree.
- `cases/`: the routing specification (§8). See `cases/README.md`.
- Stop hook: blocks stopping until `ready_for_evaluation` (§16). Not built yet.

The harness (§14–§17):

- `harness/`: builds tasks, runs arms, scores. Not built yet.

Support:

- `Makefile`, `.github/`: the gate, locally and in CI.
- `.golangci.yml`, `.golangci-rules/`, `tools.go`: the fleet lint pack.
- `.sandbox/`: the fleet go-sandbox layout.
- `.beads/`: tasks.
- `cc`: starts Claude Code with the clean `~/.claude-sdloop` config.
- `AGENTS.md`, `CLAUDE.md`, `README.md`, `assignment.md`: the guide, its pointer, the entry note and the spec.

## Conventions

- Lint follows the fleet lintbrush pack (`~/projects/dk/cc-plugins/plugins/lintbrush/gorules/`). golangci-lint is pinned once, in `.sandbox/project.conf`.
- `.sandbox/` follows the fleet go-sandbox layout (`~/projects/dk/loto/.sandbox`).
- No old-SDLC tooling: no `conform-to-sdlc`, `selfcheck`, `.sdlc/` or `snipe`. The benchmark's context audit (§14) depends on it.
- Commit straight to `main` in small commits, each naming its bead.
