---
name: help
description: 'Runs the seven unlisted sdlc skills, and says which sdlc skill fits and where each artifact lives. Use when dk asks to wrap a session (wrap); says sweep, clear the PRs or make progress on the beads (sweep); names one PR to merge (merge); asks what to do with a PR, bead or proposal (triage); when something does not work as specified (bug); an epic needs its why from dk (charter); or dk asks what a branch could cut (simplify). Also when dk addresses Bruce by name or hands him an epic or the backlog (bruce). Also when dk or an agent does not know what is open, which skill to use, or where a thing belongs.'
---

The skills marked unlisted below are not in the session's skill list, so their
descriptions do not use context in every session. dk can still type `/sdlc:<name>` for each, and glance's ◎ types `/sdlc:triage`.

- When dk or the work asks for what an unlisted skill does, read
  `${CLAUDE_PLUGIN_ROOT}/skills/<name>/SKILL.md` and follow it as if it had
  loaded. In the text you read, the arguments token (dollar, ARGUMENTS) means
  what dk asked for. When it names another unlisted skill, run that one the
  same way.
- A listed skill (ship, findings, task, epic, north-star, review, bruce) loads with
  the Skill tool. ✗ The Skill tool for an unlisted one: it refuses it.
- When dk asks which skill fits, recommend the next thing to type; don't run
  it. Open a skill's `SKILL.md` before saying what it does.

## Open work

- this repo: `sdlc`
- epics, all repos: `for d in ~/Projects/dk/*/; do [ -d "$d.beads" ] && (cd "$d" && bd list --type epic --status open 2>/dev/null | grep '\[epic\]' | sed "s|^|$(basename "$d") |"); done`
- inquiries: `mnemd recall --kind reference/inquiry --limit 0` (kind in frontmatter, not folder)
- open pins: `mnemd recall --kind reference/pin --limit 0 | grep -B1 -- '- \[ \]'`

## Situation → skill (first match)

| situation | skill |
|---|---|
| passing idea, not now | `/mnemd:pin` (unlisted; `mnemd:help` runs it) |
| doesn't work as specified | `/sdlc:bug` (unlisted) |
| choice settled, later work depends on it | record it on the bead that settles it (`bd comments add`) |
| a question only dk can answer | a needs-dk bead |
| idea needs shaping before planning | `/mnemd:inquiry` |
| project has no goal / goal changed | `/sdlc:north-star` |
| epic needs its why | `/sdlc:charter` (unlisted) |
| goal too big for one bead | `/sdlc:epic` |
| epic → buildable work | `/sdlc:task` |
| work ready | `/sdlc:ship` |
| a review of the branch for bugs | `/sdlc:review` (`sdlc review` runs it) |
| what the branch could cut | `/sdlc:simplify` (unlisted; dk asks for it) |
| dk addresses Bruce by name (he answers with Status), or hands him an epic or the backlog to land | `/sdlc:bruce` |
| open PRs to merge | `/sdlc:sweep` (unlisted) |
| one PR to merge | `/sdlc:merge` (unlisted) |
| a PR, bead or proposal waits on dk | `/sdlc:triage` (unlisted) |
| review came back | `/sdlc:findings` |
| reviewing a whole session, when dk asks | `/sdlc:wrap` (unlisted) |
| none | `sdlc`, take its next step |

## Artifact → home

| artifact | stored | named by |
|---|---|---|
| North Star | vault | kind `project/north-star`, `project:` repo |
| spec | repo | `SPEC.md` at root; an epic's `## Requirements` add to it (R19) |
| charter | vault, with its project | kind `project/charter` |
| inquiry | vault, `inquiries/<slug>/` beside what it serves | kind `reference/inquiry` |
| decision | bd and GitHub | a closed bead or merged PR, or an old nug of kind `reference/decision` (open question = needs-dk bead) |
| pin | vault | kind `reference/pin` |
| epic / task / bug | bd | bead type; task under its epic |
| measurement | bd | dated comment on its epic |
| deferred design | vault | kind `reference/inquiry` |
| commit | git | `<type>: <bead title>` |
| PR, finding replies | GitHub | bead title |

Layout: repo → README, Where things are. Vault → nug `2a060c98481e`. Outside the vault name a note by nug id, never path.
