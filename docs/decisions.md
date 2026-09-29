# Decisions

Dated record of decisions that shape the experiment. Decisions reserved to dk
(assignment.md §13, §15, §17: budgets, caps, tasks, sources, check config,
scoring, suite freeze, decision rule) are recorded here before they take
effect. Each entry names its bead when there is one. Entries are append-only:
a reversal is a new entry that cites the old one.

## Open (blocking)

| Decision | Needed before | Bead |
|---|---|---|
| Spend cap $X per attempt (§15) | first benchmark run | sdloop-909.1 |
| Development-case sources → `cases/sources.json` `development` | first case | sdloop-zou.4 |
| Benchmark source repos → `cases/sources.json` `benchmark_reserved` | task construction | sdloop-909.1 |
| Credentials for isolated runs (API key vs. copied login) (§14) | first benchmark run | sdloop-4ke.1 |
| Pinned agent model and configuration held constant across arms (§16) | pilot | sdloop-4ke.1 |
| Old-SDLC vocabulary list for the context audit (§14) | first benchmark run | sdloop-4ke.4 |

## Log

### D1 · 2026-09-29 · Task tracking: beads 1.3.0
bd upgraded from 1.2.2 to 1.3.0 machine-wide (`/usr/local/bin/bd`, old binary kept as `bd-1.2.2`).
Embedded Dolt backend, prefix `sdloop`.

### D2 · 2026-09-29 · Fleet conventions, minus old-SDLC tooling
Lint follows the lintbrush pack (baseline + snippet, `adopt-pack.sh`), golangci-lint v2.12.2 pinned in
`.sandbox/project.conf`. `.sandbox/` follows the fleet go-sandbox layout (modeled on loto).
Excluded: `conform-to-sdlc`, `selfcheck`, `.sdlc/`, `snipe`. Reason: §14 requires the benchmark
agent's loaded context to hold no old-SDLC vocabulary or files.
The pack adds `github.com/quasilyte/go-ruleguard/dsl` to `go.mod` through the build-tagged `tools.go`
only; it never links into `sdlc`, so production code stays Kong + stdlib (§ Assignment).
Prebuilt sandbox tools are linux/amd64 only; the linux setup path is untested until a real QA
sandbox runs it (no container runtime on dk's machine).

### D3 · 2026-09-29 · Working agreements
- `assignment.md` is frozen in git; only dk edits it.
- Budgets (§13) are test-enforced from the first commit (`internal/sdlc/budget_test.go`).
- Production code lives only in `cmd/sdlc/`, `internal/sdlc/` and `hook/`; harness code lives under
  `harness/`. A test fails on Go code anywhere else.
- `cases/sources.json` is the held-out wall; a test fails if any case cites a non-development source.
- Small commits directly to `main`, each naming its bead. Lint findings stay at zero.
