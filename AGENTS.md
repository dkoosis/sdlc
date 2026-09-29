# sdloop

The spec is `assignment.md`. It is frozen; only dk edits it. Go, Kong and the standard library.

> The experiment is allowed to be too simple. It is not allowed to become complicated without evidence. (§20)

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
- Ask dk before adding a dependency, tool, directory or new kind of file.
- If the work stops fitting in dk's head, stop and simplify before going on.
- End each piece of work with a short report: what changed, what is green, what is next.

## Build and test

```bash
make check        # vet + lint + test + build + pack-drift
make check-local  # the same without network (QA sandboxes)
```

`make test` includes the budget and case tests. Lint findings stay at zero.

## Layout

- `cmd/sdlc/`, `internal/sdlc/`: the controller. Production code (controller + Stop hook) stays within 200 lines; `internal/sdlc/budget_test.go` enforces it.
- `harness/`: the evaluation harness, outside the budget.
- `cases/`: the routing specification. See `cases/README.md`.
- `docs/decisions.md`: dk's decisions, recorded before they take effect.
- Controller evidence lives in `.git/sdlc/`, never in the working tree.

## Conventions

- Lint follows the fleet lintbrush pack (`~/projects/dk/cc-plugins/plugins/lintbrush/gorules/`). golangci-lint is pinned once, in `.sandbox/project.conf`.
- `.sandbox/` follows the fleet go-sandbox layout (`~/projects/dk/loto/.sandbox`).
- No old-SDLC tooling: no `conform-to-sdlc`, `selfcheck`, `.sdlc/` or `snipe`.
- Commit straight to `main` in small commits, each naming its bead. This overrides the conservative git profile below.

<!-- BEGIN BEADS INTEGRATION v:1 profile:minimal hash:46cd31e7 -->
## Beads Issue Tracker

This project uses **bd (beads)** for issue tracking. Run `bd prime` to see full workflow context and commands.

### Quick Reference

```bash
bd ready              # Find available work
bd show <id>          # View issue details
bd update <id> --claim  # Claim work
bd close <id>         # Complete work
```

### Rules

- Use `bd` for ALL task tracking — do NOT use TodoWrite, TaskCreate, or markdown TODO lists
- Run `bd prime` for detailed command reference and session close protocol
- Use `bd remember` for persistent knowledge — do NOT use MEMORY.md files

**Architecture in one line:** issues live in a local Dolt DB; sync uses `refs/dolt/data` on your git remote; `.beads/issues.jsonl` is a passive export. See https://github.com/gastownhall/beads/blob/main/docs/core-concepts/sync-concepts.md for details and anti-patterns.

## Agent Context Profiles

The managed Beads block is task-tracking guidance, not permission to override repository, user, or orchestrator instructions.

- **Conservative (default)**: Use `bd` for task tracking. Do not run git commits, git pushes, or Dolt remote sync unless explicitly asked. At handoff, report changed files, validation, and suggested next commands.
- **Minimal**: Keep tool instruction files as pointers to `bd prime`; use the same conservative git policy unless active instructions say otherwise.
- **Team-maintainer**: Only when the repository explicitly opts in, agents may close beads, run quality gates, commit, and push as part of session close. A current "do not commit" or "do not push" instruction still wins.

## Session Completion

This protocol applies when ending a Beads implementation workflow. It is subordinate to explicit user, repository, and orchestrator instructions.

1. **File issues for remaining work** - Create beads for anything that needs follow-up
2. **Run quality gates** (if code changed) - Tests, linters, builds
3. **Update issue status** - Close finished work, update in-progress items
4. **Handle git/sync by active profile**:
   ```bash
   # Conservative/minimal/default: report status and proposed commands; wait for approval.
   git status

   # Team-maintainer opt-in only, unless current instructions forbid it:
   git pull --rebase
   bd dolt push
   git push
   git status
   ```
5. **Hand off** - Summarize changes, validation, issue status, and any blocked sync/commit/push step

**Critical rules:**
- Explicit user or orchestrator instructions override this Beads block.
- Do not commit or push without clear authority from the active profile or the current user request.
- If a required sync or push is blocked, stop and report the exact command and error.
<!-- END BEADS INTEGRATION -->
