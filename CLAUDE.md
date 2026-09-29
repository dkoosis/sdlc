# Project Instructions for AI Agents

This file provides instructions and context for AI coding agents working on this project.

<!-- BEGIN BEADS INTEGRATION v:1 profile:minimal hash:1105d646 -->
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
   git push
   git status
   ```
5. **Hand off** - Summarize changes, validation, issue status, and any blocked sync/commit/push step

**Critical rules:**
- Explicit user or orchestrator instructions override this Beads block.
- Do not commit or push without clear authority from the active profile or the current user request.
- If a required sync or push is blocked, stop and report the exact command and error.
<!-- END BEADS INTEGRATION -->


## Build & Test

```bash
make check        # full gate: vet + lint + test + build + pack-drift
make check-local  # network-independent gate (QA sandboxes)
make test         # includes size-budget, case and held-out-source tests
make help         # every target
```

Lint findings stay at zero. golangci-lint is pinned in `.sandbox/project.conf`; `make lint` refuses any other version.

## Architecture Overview

- `cmd/sdlc/`, `internal/sdlc/`, `hook/`: production code (controller + Stop hook). Budget: ≤ 200 nonblank, noncomment lines, enforced by `internal/sdlc/budget_test.go`.
- `harness/`: evaluation harness (does not count toward the budget). Go code anywhere else fails a test.
- `cases/`: the routing specification (see `cases/README.md`); `cases/sources.json` is the held-out wall.
- `docs/decisions.md`: dated decisions; dk-only decisions are recorded there before they take effect.
- Controller evidence lives in `.git/sdlc/`, never in the working tree.

## Conventions & Patterns

- Spec: `assignment.md`. Go + Kong + stdlib only.
- Lint follows the fleet pack in `~/projects/dk/cc-plugins/plugins/lintbrush/gorules/` (baseline + snippet, installed with `adopt-pack.sh`). golangci-lint is pinned once, in `.sandbox/project.conf`.
- `.sandbox/` follows the fleet go-sandbox layout (see `~/projects/dk/loto/.sandbox`) so QA sandboxes can run `make check-local`.
- Small commits straight to `main`, each naming its bead ID.
- No old-SDLC tooling: no `conform-to-sdlc`, `selfcheck`, `.sdlc/` or `snipe`. The benchmark's context audit (§14) depends on it.
