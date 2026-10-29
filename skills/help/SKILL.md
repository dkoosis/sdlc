---
name: help
description: Says which sdlc skill fits the situation. It also says where each artifact sdlc writes lives. Use when dk or an agent does not know what is open, which skill to use, or where a thing belongs.
---

Recommend the next thing to type; don't run it. Open a skill's `SKILL.md` before saying what it does.

## Open work

- this repo: `sdlc`
- epics, all repos: `for d in ~/Projects/dk/*/; do [ -d "$d.beads" ] && (cd "$d" && bd list --type epic --status open 2>/dev/null | grep '\[epic\]' | sed "s|^|$(basename "$d") |"); done`
- inquiries: `mnemd recall --kind reference/inquiry --limit 0` (kind in frontmatter, not folder)
- open pins: `mnemd recall --kind reference/pin --limit 0 | grep -B1 -- '- \[ \]'`

## Situation → skill (first match)

| situation | skill |
|---|---|
| passing idea, not now | `/mnemd:pin` |
| doesn't work as specified | `/sdlc:bug` |
| choice settled, later work depends on it | `/mnemd:decision` |
| idea needs shaping before planning | `/mnemd:inquiry` |
| project has no goal / goal changed | `/sdlc:north-star` |
| target needs stating | `/sdlc:spec` |
| epic needs its why | `/sdlc:charter` |
| goal too big for one bead | `/sdlc:epic` |
| epic → buildable work | `/sdlc:task` |
| work ready | `/sdlc:ship` |
| a review of the branch for bugs | `/sdlc:review` (`sdlc review` runs it) |
| what the branch could cut | `/sdlc:simplify` (`sdlc ship` runs it) |
| open PRs to merge | `/sdlc:sweep` |
| one PR to merge | `/sdlc:merge` |
| a PR, bead or proposal waits on dk | `/sdlc:triage` |
| review came back | `/sdlc:findings` |
| reviewing a whole session, when dk asks | `/sdlc:wrap` |
| none | `sdlc`, take its next step |

## Artifact → home

| artifact | stored | named by |
|---|---|---|
| North Star | vault | kind `project/north-star`, `project:` repo |
| spec | repo | `SPEC.md` at root |
| charter | vault, with its project | kind `project/charter` |
| inquiry | vault, `inquiries/<slug>/` beside what it serves | kind `reference/inquiry` |
| decision | vault | kind `reference/decision` (open question = bead) |
| pin | vault | kind `reference/pin` |
| epic / task / bug | bd | bead type; task under its epic |
| commit | git | `<type>: <bead title>` |
| PR, finding replies | GitHub | bead title |

Layout: repo → README, Where things are. Vault → nug `2a060c98481e`. Outside the vault name a note by nug id, never path.
