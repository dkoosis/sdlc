# Decisions

This file records the decisions dk owns (assignment.md §13, §15–17), each one
before it takes effect. The file is append-only: a reversal is a new entry. Open
decisions are beads labeled `needs-dk` (`bd list -l needs-dk`).

## D1 · 2026-09-29 · No old-SDLC tooling

sdloop adopts the fleet lint pack and `.sandbox/` layout, but not
`conform-to-sdlc`, `selfcheck`, `.sdlc/` or `snipe`. §14 requires the benchmark
agent's loaded context to hold no old-SDLC vocabulary or files.
