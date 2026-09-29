# Sandbox notes (Codex / QA)

`setup.sh` runs on first container creation; `maintenance.sh` refreshes cached
containers. Both install the prebuilt tools from `.sandbox/bin/linux-amd64/`
(built with `make cross-amd64 FO_SRC=<fo checkout>`), download modules and
check the toolchain against `project.conf`.

## Commands

| Want | Run |
|------|-----|
| Sandbox gate: vet + lint + test + build, no network | `make check-local` |
| Full gate (adds pack-drift, needs gh auth to read cc-plugins) | `make check` |
| Tests only (includes the budget, case and held-out tests) | `make test` |
| Toolchain check | `make doctor` |

`make check-local` green is the sandbox's definition of done. Say in the
handoff that pack-drift was not run.

## Notes

- `lib/` is the shared go-sandbox library, kept byte-identical to the fleet
  copy so it can be refreshed wholesale. Its activation banner mentions
  `snipe`, `make scan` and `make audit`; none of those exist in this repo.
- Only linux/amd64 tools are prebuilt. There is no Cowork (linux/arm64) setup yet.
- Evidence written by `sdlc` lives in `.git/sdlc/`, never in the working tree.
