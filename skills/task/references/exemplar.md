# Exemplar: a task bead (sdlc-vsq.2)

**Why this one:** it has the shape and nothing else: a title naming the done
state, Goal and What (headings an epic and a PR also have; the Goal is the
finished state written working backwards, with its North Star measure, and
the What ends with `Not:`), Givens
holding only what the repo did not say, and Acceptance Criteria one clause a
line, each naming something a test can see. `bd lint` passes on it. It shipped
as sdlc PR 25 without a question back to dk.

*Source: sdlc bead sdlc-vsq.2. Its Story is recast here as Goal and What
(sdlc-vsq.25, 2026-10-02), and its acceptance criteria are
split one clause a line; the Givens are quoted unchanged. The shape before
that came from sdlc-old's `exemplars/plan/reference-exemplar-task-body.md`.*

## How to iterate toward this

1. **Title the done state.** "skills/ holds twelve folders … and a test fails
   when …", not "Add skills folders".
2. **Move every guess into Givens.** Read the body as a stranger: each place
   you would assume something the repo does not say is a Givens line. None,
   no heading.
3. **Every AC clause names what is seen and fails when the feature is off.**
   A folder, a test that fails, a command's output; never "X works". One
   clause a line: each becomes one box in the PR.

Then hand the bead alone to a fresh session. It should write the tests
without asking what the plan was.

---

**skills/ holds twelve folders, one per artifact sdlc writes, and a test fails when one lacks its SKILL.md or its name differs from its folder**

## Goal
dk opens skills/ and sees the twelve things sdlc can write, one folder each; he knows what the plugin does without reading a skill (epic story 1).
North Star measure: dk can hold the whole system in mind.

## What
skills/ holds the twelve things sdlc writes, one folder each, and a test keeps it that way.
Not: the recipes' content or the exemplars; later beads fill them.

## Givens
- The tree is docs/layout.md's: flat, skills/<name>/SKILL.md, because Claude Code loads plugin skills one level deep (tested 2026-09-30). skills/epic/ is /sdlc:epic.
- The twelve: north-star, pin, inquiry, decision, spec, epic, task, bug, commit, pr, findings, wrap. ship and land are verbs of the engine and get no folder.
- The gate stays network-free, so the Go test checks the naming rules itself.

## Acceptance Criteria
skills/ has exactly the twelve folders named in docs/layout.md, one level deep.
Each has a SKILL.md whose frontmatter name equals the folder (lowercase, hyphens) and whose description says what the artifact is and when to produce it.
A Go test walks skills/ and fails on a missing SKILL.md, a name that differs from its folder, a SKILL.md nested deeper than one level, or a folder not among the twelve.
make check runs it.
