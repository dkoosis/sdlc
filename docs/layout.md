# sdloop plugin layout (draft 2026-09-30)

Rule: the tree is the index. Stage, then artifact. One folder per artifact
holding what good looks like (`exemplar.md`), how to produce it (`SKILL.md`),
and any forked template or checklist, each citing its source. The skill name
is derived from the path (`skills/plan/epic/SKILL.md` → `plan:epic`), so the
name a session types is the place a reader looks.
Sources: code.claude.com/docs/en/plugins/components.md, manifest-reference.md;
agentskills.io/specification (checked 09-30): `name` must equal the skill's
parent directory name, lowercase and hyphens only; inside a skill the
conventions are `scripts/`, `references/` (docs loaded on demand), `assets/`
(templates, data); keep SKILL.md under 500 lines and file references one
level deep. So each artifact folder is: SKILL.md, references/exemplar.md,
assets/template.md, assets/checklist.md.

```
sdloop/
├── .claude-plugin/
│   ├── plugin.json            name, version; nothing declared, all discovered
│   └── marketplace.json       sdloop (./) and loto (github)
├── README.md                  what it is, the loop, the map
├── SPEC.md                    the project spec: numbered requirements + checks
│                              (assignment.md becomes it)
├── bin/sdlc                   the engine, on PATH while the plugin is enabled
├── cmd/sdlc/                  engine source: banner, next, ship, land, route
├── hooks/hooks.json           SessionStart → bin/sdlc --hook (the banner). Only that.
├── skills/
│   ├── discover/
│   │   ├── north-star/        SKILL.md · references/exemplar.md (nug c7cb226a4fce)
│   │   ├── pin/               SKILL.md
│   │   ├── inquiry/           SKILL.md · references/exemplar.md · assets/template.md (Brief, cites source)
│   │   └── decision/          SKILL.md · references/exemplar.md
│   ├── plan/
│   │   ├── spec/              SKILL.md · references/exemplar.md · assets/checklist-requirements.md · assets/checklist-nfr.md (CxOne, cite)
│   │   ├── epic/              SKILL.md · references/exemplar.md · assets/template.md (mattpocock to-spec, cites)
│   │   ├── task/              SKILL.md · references/exemplar.md
│   │   └── bug/               SKILL.md · references/exemplar.md
│   ├── build/
│   │   └── commit/            SKILL.md · references/exemplar.md
│   ├── test/
│   │   ├── pr/                SKILL.md · references/exemplar.md          (runs bin/sdlc ship)
│   │   └── findings/          SKILL.md · references/exemplar.md          (answer every finding)
│   ├── ship/
│   │   └── land/              SKILL.md                        (runs bin/sdlc land)
│   └── learn/
│       └── wrap/              SKILL.md · references/exemplar.md (a handoff)
└── docs/                      sdlc-inventory.md, layout.md, loop.d2, loop.svg
```

Not in the tree, on purpose: rules files (enforcement moves to the handoff
gate and to scripts), an installer (hooks.json and bin/ are picked up by the
loader), references/ (each reference lives in the folder of the artifact it
serves), a plan document (the epic and its beads are the plan), ADRs
(decisions are nugs), the backlog sweep (one verb over `next`).

## Decisions (all three taken 2026-09-30)

1. Decided (dk, 09-30): stage then artifact. The stage folder is where the
   artifact is usually born, not a rule that it can be made nowhere else; a
   decision or a bug can arrive at any stage.
2. Decided (dk, 09-30): `learn/wrap`, the one folder named for a moment,
   not an artifact; its `references/exemplar.md` is a handoff. Its bookend
   is `boot` at session start; the banner hook covers that today, and
   `discover/boot` is the home if a typed start command is ever needed.
3. Decided (dk, 09-30): `assignment.md` becomes `SPEC.md`, rewritten in the
   numbered form, the first spec produced by `plan:spec`. "Assignment" was
   the name while it was homework.
