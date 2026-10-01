# Exemplar: a decision nug (OpenSpec removed)

**Why this one:** in about 170 words it says what was chosen, with who and when (dk, 2026-08-22); the evidence that settled it (five days, zero specs written); and what it kept and what it rejected, each named. A reader who was not there can act on it without asking.

*Source: nugbase `Reference/decision/openspec-removed-take-the-parts-not-the-framework.md`. dk picked it, 2026-10-01. Frontmatter dropped; the body is unchanged.*

## How to iterate toward this

1. **Lead with the choice,** its owner and its date, in one sentence.
2. **Give the evidence, not the debate.** One number that settled it beats a page of argument.
3. **Name what was kept and what was rejected,** so the next session does not reopen either.

---

> Decision (dk, 2026-08-22, session 52): the OpenSpec scaffolding installed fleet-wide on 2026-08-17 (six `opsx:*` commands, six vendored skills, `openspec/config.yaml` in 18 repos) is removed everywhere. itzy PR #205 drops the only tracked copy.
>
> Reason: five days, zero specs and zero changes written in any repo; itzy committed it only to keep lint-tree green. The playbook's own verdict was take the parts, skip the framework — reviewing the markdown costs more than reviewing the code, and tools in this category die fast. The parts already landed: six-element plan anatomy (sd-bq3 → plans.md), and the one-durable-spec-per-effort shape (itzy `memory-design.md`, every memory plan a diff to it).
>
> Kept from OpenSpec: the accumulate-don't-scatter idea — one spec per capability that changes fold into, instead of one plan per change. Rejected: a third framework's namespace in every repo; an npm CLI on the critical path.
