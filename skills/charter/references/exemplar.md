# Exemplar: a charter

**Why this one:** the first charter, written by hand on 2026-10-09 for epic
sdlc-6x6, before this skill existed. It shows the size to match (about a
minute's read) and each section doing one job: the Problem names what dk
loses, the Outcome is the finished state with its measure, and the open
questions became the epic's needs-dk children (.3, .9, .10).

*Source: nug 019be152a280, captured 2026-10-09; frontmatter dropped, body unchanged. Not yet picked by dk.*

*Background: Anthropic's AI-Native SDLC Playbook, nug 7744a197cc7b; its Applicability section compares its intent.md, the source of this template, with the charter.*

---

# Charter: sdlc artifacts each have a kind, a home and a skill

## Problem

dk loses his bearings. sdlc has no open epic, so beads drift with nothing to aim them, and nothing shows which epics are live on a project. The map of stages, artifacts and skills has gone fuzzy: pins, inquiries and decisions were listed as Discover artifacts, though each is a loop of its own. One epic bead holds both the why that dk reads and the plan that agents build from, so it serves neither well. Discover has no step of its own: the epic skill writes the why without asking dk. Vault notes are named by path from outside the vault, which breaks when a note moves.

## Outcome

dk can see the open epics on a project and what each is for. Every artifact sdlc uses has one kind, one home and one skill that makes it, and the set reads as one pattern: at each level, a why in the vault written for dk and a what in the repo written for agents (North Star and SPEC.md; charter and epic bead; bead and PR). An epic starts from a charter that a grilling with dk produced. Pins, inquiries and decisions run as their own loops and meet the software loop at the edges.

North Star measure: dk can hold the whole system in mind.

## Affected users and systems

- dk, reading charters, North Stars and inquiries in Obsidian.
- Agents, reading epic beads and the banner.
- sdlc: the engine (banner, North Star lookup), the skills (epic, inquiry, a new charter skill), SPEC.md, README, docs/layout.md.
- mnemd: a project/charter kind, and its inquiry, inquiry-protocol and distill skills.
- The nugbase: the decision notes, reference/nugbase-structure.

## Constraints

- The six stages stay as they are. This is not a redesign.
- Nothing outside the nugbase names a note by path; it uses a nug id or asks mnemd by kind.
- Moves in the vault happen in Obsidian, or keep links intact.
- Pins, inquiries and decisions serve all of dk's work, not only software.
- Least that does the job (spec rule 6).

## Open questions

- How does Learn feed new work into Discover?
- How much of the software loop carries over to a project with no code?
- Which grilling variants earn a place: charter, North Star, inquiry question, bug reproduction?
