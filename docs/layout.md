# sdlc plugin layout (2026-09-30, corrected the same day)

Rule: the tree is the index. `skills/` holds one folder per artifact sdlc
writes. Each folder holds how to produce it (`SKILL.md`), what good looks like
(`references/exemplar.md`), and any forked template or checklist in `assets/`,
each citing its source. The folder name is the skill name, so
`skills/epic/SKILL.md` is `/sdlc:epic`: the name a session types is the
place a reader looks.

Sources (fetched 09-30): code.claude.com plugin manifest reference, "Standard
layout": skills live at `skills/<name>/SKILL.md`, one level deep; `bin/` is on
the Bash tool's PATH while the plugin is enabled; `hooks/hooks.json` is
loaded without being declared. agentskills.io/specification: `name` must equal
the skill's parent directory name, lowercase and hyphens only; inside a skill
the conventions are `scripts/`, `references/` (docs loaded on demand) and
`assets/` (templates, data); keep SKILL.md under 500 lines and file references
one level deep.

Tested 09-30 with `claude --plugin-dir`: a skill at `skills/plan/epic/SKILL.md`
does not load; one at `skills/epic/SKILL.md` does. An earlier draft of this
file nested skills under stage folders and said the stage became part of the
skill name. Neither is true, so the tree is flat.

```
sdlc/
├── .claude-plugin/
│   ├── plugin.json        name: sdlc (the prefix typed: /sdlc:epic),
│   │                      version; nothing declared, all discovered
│   └── marketplace.json   sdlc (./) and loto (github)
├── README.md              what it is, the loop, the six stages and what each produces
├── SPEC.md                the project spec: numbered requirements + checks
├── AGENTS.md              how agents work here, and what a reviewer checks
├── REVIEWERS.md           the review bots: cost, how each is asked, its switch, the routing
├── bin/sdlc             the engine, on PATH while the plugin is enabled;
│                          builds .bin/sdlc from cmd/ when the source is newer
├── cmd/sdlc/            engine source: banner, next step, ship, land, wrap's gate
├── hooks/hooks.json       SessionStart → bin/sdlc --hook (the banner). Only that.
├── skills/                twelve; each has SKILL.md · references/exemplar.md
│   ├── north-star/        exemplar: nug c7cb226a4fce
│   ├── pin/
│   ├── inquiry/           assets/template.md (Brief, cites source)
│   ├── decision/
│   ├── spec/              assets/checklist-requirements.md · assets/checklist-nfr.md (CxOne, cite)
│   ├── epic/              assets/template.md (mattpocock to-spec, cites)
│   ├── task/
│   ├── bug/
│   ├── commit/
│   ├── pr/                assets/template.md; opened by bin/sdlc ship
│   ├── findings/          every review finding answered
│   └── wrap/              exemplar: a handoff
└── docs/                  sdlc-old-inventory.md, layout.md, loop.d2, loop.svg
```

Which stage each artifact belongs to is in the README's map and in the banner,
not in a folder name:

| Stage | Skills |
|---|---|
| Discover | north-star, pin, inquiry, decision |
| Plan | spec, epic, task, bug |
| Build | commit |
| Test | pr, findings |
| Ship | none: `bin/sdlc land` merges |
| Learn | wrap |

Not in the tree, on purpose: stage folders (Claude Code loads skills one level
deep), a skill for ship or land (they are verbs of the engine; a session runs
them, it does not write them), rules files (enforcement moves to wrap's gate
and to scripts; the few rules kept in every session's context are
`cmd/sdlc/rules.md`, which the SessionStart hook carries), an installer (hooks.json and bin/ are picked up by the
loader), a top-level references/ (each reference lives in the folder of the
skill it serves), a plan document (the epic and its beads are the plan), ADRs
(decisions are nugs), the backlog sweep (one verb over `next`), and `cc` (a
development wrapper, removed once sessions started with plain `claude`).

## One shape

Every unit of work opens with the same three headings, in this order: an
epic, a task and a PR are that shape at three sizes. It starts from what we
reach for, not from what is wrong: the Goal is written working backwards, a
picture of the finished state in the present tense, as the person who
benefits sees it, and ends with the line `North Star measure: …` quoting the
measure of the project's North Star it serves. Anything else is detail: in an epic it
follows the three (Today, the problem as it stands, is one such section), in a
task it is Givens, in a PR it is folded under Detail.

| Question | Heading | Epic | Task | PR |
|---|---|---|---|---|
| what it looks like when it is done | `## Goal` | the finished state, then `North Star measure: …` | one or two sentences citing the epic story it serves, then `North Star measure: …` | from the task's Goal, with its measure |
| what will be true | `## What` | the done state as that person sees it | one or two sentences | the behavior after the change |
| how we know it is done | `## Acceptance Criteria` | checked when every child is closed | one clause a line, in bd's acceptance field | the task's clauses word for word, one box each, ticked with the test that proves it |

What ends with one line, `Not: …`, naming what a reader might expect that it
does not cover; a PR adds where the change cannot hold.

`bd lint` requires `## Acceptance Criteria` of a task and accepts it for an
epic. `bin/sdlc ship` refuses a PR body that lacks one of its bead's clauses.
Checked by: `TestOneShape` (the templates and exemplars carry the three, in
order; `.github/pull_request_template.md` is `skills/pr/assets/template.md`)
and `TestPRBody`.

The engine is `sdlc`; `sdlc-old` is the system it replaces.

Checked by: a Go test that walks `skills/` (twelve folders, name equals
folder, SKILL.md and exemplar present) and `claude plugin validate`.

## Decisions

1. Decided (dk, 09-30), replacing "stage then artifact" from earlier the same
   day: flat, one folder per artifact, named for the thing it writes. The
   stage an artifact is usually born in is a column in the README, since a
   decision or a bug can arrive at any stage.
2. Decided (dk, 09-30): `wrap` is the one skill named for a moment, not an
   artifact; its exemplar is a handoff. Its bookend at session start is the
   banner hook; `boot` is the name if a typed start command is ever needed.
3. Decided (dk, 09-30): `assignment.md` becomes `SPEC.md`, rewritten in the
   numbered form, the first spec produced by the spec skill. "Assignment" was
   the name while it was homework.
4. Decided (dk, 10-01): the engine, the plugin and the marketplace are named
   `sdlc`, and skills are typed `/sdlc:epic`, `/sdlc:task`, `/sdlc:wrap`. The
   repo this replaces is `sdlc-old`, archived.
5. Decided (dk, 09-30): ship and land are engine verbs with no skill folder,
   so every one of the twelve folders has an exemplar, with no exceptions.
