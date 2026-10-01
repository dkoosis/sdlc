# Exemplar — a commit subject and body that say what changed: sdlc-old (sd-8fxi)

*Copied from sdlc-old `exemplars/ship/reference-exemplar-commit-message.md`, its "Built from" note and pointers to sdlc-old files dropped.*

**Why this one:** dk's own complaint names the failure mode exactly —
`fix(land): a Closes: none PR is not held to the Bead-ID trailer, pre- or
post-merge (sd-31p4.3)` reads like an internal note, not an outcome, because
the ship skill told the author to "match the recent log" and the style
copied itself forward. This message is the fix applied to itself: the
subject is one plain sentence a user of the tool can read cold, the bead id
lives only in the trailer, and the body opens with what was wrong, what
changed, and how it was checked — before any detail.

*Source: sdlc-old, the commit that ships this exemplar (sd-8fxi) — there is
no earlier one to harvest, so the message below is quoted as it was written,
not pulled from history after the fact. Two good subjects from the same day,
for contrast: `feat(sweep-pr): a refused PR gets fixed and retried before dk
sees it` (sdlc-old #871) and `docs(plugin-dev): describe prefix-free copies as
they work today, stubbed`. How we iterate toward one: this file —
there is no separate guide yet.*

---

**feat: commit subject says what changed, not which bead**

What was wrong: the subject copied the bead id into parens and read like an
internal note. What changed: the subject is one plain sentence; the bead id
moves to the trailer. How checked: lint-commit-subject.test.sh.

Details go here, below the plain lines — the part a reader opens the commit
for, not the part they read scrolling past it in `git log --oneline`:

- `githooks/lint-commit-subject.sh` / `.test.sh`: refuse a subject ending
  `(sd-abc1)`-shaped, accept the same subject with it dropped.
- `plugins/sdlc/skills/ship/ship/SKILL.md`,
  `plugins/sdlc/cmd/sdlc/backlog_dispatch.go`: point at this exemplar instead
  of "match the recent log" / a bead id appended to `-m`.
- `plugins/sdlc/bin/ship.test.sh`: a case shipping this exact shape — the PR
  title equals the subject, the PR body opens with the plain lines above.

Closes: sd-8fxi
