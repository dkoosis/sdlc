# Exemplar: a task bead (sdloop-vsq.2)

**Why this one:** it has the 2026-09-30 shape and nothing else: a title naming
the done state, a Story with `Not:`, Givens holding only what the repo did not
say, and Acceptance Criteria where each clause names something a test can see.
`bd lint` passes on it. It shipped as sdloop PR 25 without a question back to
dk.

*Source: the shape comes from sdlc's
`exemplars/plan/reference-exemplar-task-body.md`, trimmed to the 09-30 shape:
its Rules heading is gone, and what a Rule said now lives in an AC clause. That
bead's own subject was the Rules and Givens headings, so its body no longer
shows the shape; this one, from sdloop's bd, does. Quoted unchanged.*

## How to iterate toward this

1. **Title the done state.** "skills/ holds twelve folders … and a test fails
   when …", not "Add skills folders".
2. **Move every guess into Givens.** Read the body as a stranger: each place
   you would assume something the repo does not say is a Givens line. None,
   no heading.
3. **Every AC clause names what is seen and fails when the feature is off.**
   A folder, a test that fails, a command's output; never "X works".

Then hand the bead alone to a fresh session. It should write the tests
without asking what the plan was.

---

**skills/ holds twelve folders, one per artifact sdloop writes, and a test fails when one lacks its SKILL.md or its name differs from its folder**

## Story
As dk, I open skills/ and see the twelve things sdloop knows how to write, so I know what the plugin does without reading a skill (epic story 1).
Not: the recipes' content or the exemplars; later beads fill them.

## Givens
- The tree is docs/layout.md's: flat, skills/<name>/SKILL.md, because Claude Code loads plugin skills one level deep (tested 2026-09-30). skills/epic/ is /dk:epic.
- The twelve: north-star, pin, inquiry, decision, spec, epic, task, bug, commit, pr, findings, wrap. ship and land are verbs of the engine and get no folder.
- The gate stays network-free, so the Go test checks the naming rules itself.

## Acceptance Criteria
skills/ has exactly the twelve folders named in docs/layout.md, one level deep. Each has a SKILL.md whose frontmatter name equals the folder (lowercase, hyphens) and whose description says what the artifact is and when to produce it. A Go test walks skills/ and fails on a missing SKILL.md, a name that differs from its folder, a SKILL.md nested deeper than one level, or a folder not among the twelve. make check runs it.
