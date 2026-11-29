# Dependency bumps

**R57.** `sdlc health` MUST also keep every Go repo under `~/Projects/*/*` current, active or not, each week, and MUST bump nothing across a major version (source: dk: "if we can bump to current without issues, as a rule, we should"):

- A repo is behind when the newest stable Go (go.dev/dl, `--go-releases`) is newer than go.mod's `toolchain` line (its `go` line when it has none), or a direct dependency has a minor or patch release (`go list -m -u`); a prerelease, an `+incompatible` version and a new major version do not count. A repo that is not Go, has no main or has no origin is left alone.
- In a scratch worktree of main it MUST set the toolchain, run `go get <module>@<version>` for each dependency and `go mod tidy`, then `make check` and, when the Makefile has one, `make vuln`.
- When both pass it MUST push the branch `sdlc-health-stay-current`, open a PR titled `chore: bump …` (a chore, so the next week's activity count skips it), wait for its checks and merge it with `sdlc merge`, which holds it for any review or finding due; a PR it cannot merge stays open and the line says why. A repo with a bump PR open is not bumped again.
- When a step fails it MUST NOT push or open a PR; it MUST file one bead in that repo, titled "Go toolchain and dependency bump fails make check or vuln", unless an open bead has that title, with the last 40 lines of output.
- It costs no dollars, so `--dollars` does not limit it and a run the cap stopped still does it. `--dry-run` says what would be bumped and pushes, opens and files nothing. Each repo's line, "stay current: …", goes to the health log.

So that: "dk's attention": a repo never falls behind on Go or its dependencies for want of a person to bump it, and one it cannot bump leaves a bead instead of a silent gap.
