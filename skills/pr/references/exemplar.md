# Exemplar: a PR in the one shape (sdlc PR 46)

**Why this one:** it is the first PR in the shape of `docs/layout.md`, One
shape, and the PR on which dk judged that shape. The callout names the one
thing dk decides. Goal and What read in seconds; the Goal pictures the finished state and names the North Star measure it serves. The checklist is the
bead's acceptance clauses word for word, each ticked with its proof, and the
one that waits for dk is left open. The gate, the red-then-green tests and how
it was built are folded under Detail.

*Source: sdlc PR 46, `feat: epic, task and PR share one shape`, the body as `bin/sdlc ship` opened it, `Closes:` line dropped. It replaces mnemd PR 143, which predates the shape.*

---

**feat: epic, task and PR share one shape**

> [!IMPORTANT]
> dk decides: whether this shape is the one. This PR is the first written in it: if you can judge it from Goal, What and the boxes, approve; if not, say what you looked for.

## Goal

dk scans a list of epics, tasks and PRs and knows from the titles alone what each makes true. He opens any one and the same three headings say what done looks like, what changes and how we know; he judges this PR from its first screen.

North Star measure: dk can hold the whole system in mind.

## What

All three open with the same three headings: Goal (the finished state, written working backwards, with the North Star measure it serves), What (what will be true, ending with one `Not:` line) and Acceptance Criteria. A PR's checklist is its task's acceptance clauses word for word, ticked with the test that proves each, and everything else folds under Detail. `bin/sdlc ship` refuses a body that drops a clause.

Not: a new review process; who reviews and when a PR merges are unchanged. Bugs keep their own shape, and beads written before today keep theirs until someone works them. `SPEC.md` R15 still says ship copies the bead's Story into the PR; only dk edits the spec.

## Acceptance Criteria

- [x] One table, in docs/layout.md or the spec, names the shared fields and the heading each has in an epic, a task and a PR; the epic template, the task recipe and the PR template use those headings and no others for those ideas. `docs/layout.md` One shape; `TestOneShape`
- [x] skills/pr/assets/template.md exists and the recipe fills it. `TestOneShape`; `skills/pr/SKILL.md` step 3
- [x] A PR opened by the recipe shows a summary readable in five seconds, a checklist holding the task's acceptance clauses word for word, and detail folded below. this PR; `TestPRBody`
- [x] The exemplars match. `TestOneShape` reads the epic, task and PR exemplars
- [ ] dk approves the design on a real PR.

<details>
<summary>Detail</summary>

`make check` passes.

Red before, green now:
- `TestOneShape`: the epic template and exemplar, the task exemplar, the PR template and exemplar each carry Goal, What and Acceptance Criteria in order, and `.github/pull_request_template.md` is the PR template.
- `TestPRBody`: ship refuses a body missing one of the bead's clauses and names the bead and the clause; it no longer appends the bead's Story and criteria, it appends `Closes:` only.

How: the epic gains a Goal, which now carries the `North Star measure:` line. Its Solution becomes What, Out of Scope becomes What's `Not:` line, Success Criteria becomes Acceptance Criteria (`bd lint` accepts it for an epic), and Problem follows the three as Today. The task's Story becomes Goal and What, and its criteria are one clause a line. The epic bead sdlc-vsq and this bead were rewritten into the shape and pass `bd lint`.

Changed on dk's review. The first draft had Why, What, Not, Acceptance Criteria: Why drew a problem statement and Not a second negative, so nothing said what we reach for. The second had a Goal stating a benefit; dk asked for a working-backwards picture of the finished state that names the North Star measure it serves.

GitHub features used: a callout for the decision dk owns, task-list boxes, a fold. Not used, each overlapping the engine and left to dk: draft PRs, auto-merge, required checks, CODEOWNERS, labels for risk.

</details>
