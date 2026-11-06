---
name: spec
disable-model-invocation: true
description: Writes a spec of numbered requirements, each with its check. Each check shows its requirement is met. Use when a project or epic needs its target stated before planning.
---

Stored as `SPEC.md` at the root of the repo it specifies. The exemplar is
sdlc's own, named in `references/exemplar.md`. An epic's target is its
bead body, not a file: `/sdlc:epic`.

1. Read the exemplar, whole.
2. Synthesize; do not interview. Work from the conversation, the repo and
   the project's North Star. If `SPEC.md` exists, read it first and change
   it in place; a requirement keeps its number.
3. Write the sections in this order, every one:
   - **Purpose**: what the thing is for and what was wrong without it.
   - **Non-goals**: what it will not do, each one a thing a reader might
     otherwise expect.
   - **Prior decisions**: what is already decided and not up for
     discussion here.
   - **Requirements**: numbered `R1`, `R2`, …, grouped under plain headings.
   - **Open questions**: numbered `Q1`, `Q2`, …, each a question someone
     can answer.
4. Write each requirement as one obligation:
   - one of MUST, SHOULD or MAY (RFC 2119): MUST is a gate, SHOULD a
     default whose exception is stated, MAY a permission;
   - one trigger, when it has one: *when* an event, *while* a state, *if*
     an unwanted thing *then*;
   - the outcome that must be true, not who does the work;
   - a `So that:` line naming the North Star measure it moves, and how.
     One that moves none is a candidate to cut;
   - a `Check:` line naming the test, command or observation that shows
     it is met. A requirement you cannot write a check for is an open
     question.
5. Run `assets/checklist-requirements.md` over the requirements and
   `assets/checklist-nfr.md` once over the whole; fix what they turn up.
6. A piece you cannot settle goes under Open questions, not into a
   requirement as a guess. When the answer is hard to undo or spends
   money, also file it for dk (`/mnemd:decision`, step 3).
7. Ship it as a PR whose body lists, for a rewrite, where each part of the
   old spec went. The spec's owner approves the PR; in sdlc that is dk.
