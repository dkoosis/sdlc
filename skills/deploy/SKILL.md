---
name: deploy
description: Makes this checkout's plugins live on this machine, so the next session runs them as they stand. Use when dk says deploy, or wants to try plugin changes before they merge.
---

Run `sdlc deploy` from the repo root and relay what it copied. The
change takes effect in the next session, not this one. `sdlc ship`
already deploys a branch that changes a plugin, so this is for work not
yet shipped.
