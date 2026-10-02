# Exemplar: a PR in the one shape (sdlc PR 46)

**Why this one:** it is the first PR in the shape of `docs/layout.md`, One
shape, and the PR on which dk judged that shape. The callout names the one
thing dk decides. Why, What and Not read in seconds. The checklist is the
bead's acceptance clauses word for word, each ticked with its proof, and the
one that waits for dk is left open. The gate, the red-then-green tests and how
it was built are folded under Detail.

*Source: sdlc PR 46, `feat: epic, task and PR share one shape`, the body as `bin/sdlc ship` opened it, `Closes:` line dropped. It replaces mnemd PR 143, which predates the shape.*

---

**feat: epic, task and PR share one shape**

> [!IMPORTANT]
> dk decides: whether this shape is the one. Read this PR as the first one in it: if you can judge it from the top four sections, approve; if not, say what you looked for.

## Why

An epic, a task and a PR each had their own shape, and one idea had three names (Problem, Story, nothing; Out of Scope, `Not:`, nothing; Success Criteria, Acceptance Criteria, "how it was checked"). dk had to hold three models and could not judge a PR in seconds.

## What

All three now answer four questions under the same four headings, in order: Why, What, Not, Acceptance Criteria. A PR opens with them, its checklist is the task's acceptance clauses word for word, and everything else folds under Detail. `bin/sdlc ship` refuses a body that drops a clause.

## Not

Not a new review process: who reviews and when a PR merges are unchanged. Bugs keep their own shape (what happened, Steps to Reproduce). Open beads written before today keep Story until someone works them. `SPEC.md` R15 still says ship copies the bead's Story into the PR; only dk edits the spec.

## Acceptance Criteria

- [x] One table, in docs/layout.md or the spec, names the four fields and the heading each has in an epic, a task and a PR; the epic template, the task recipe and the PR template use those headings and no others for those ideas. `docs/layout.md` One shape; `TestOneShape`
- [x] skills/pr/assets/template.md exists and the recipe fills it. `TestOneShape`; `skills/pr/SKILL.md` step 3
- [x] A PR opened by the recipe shows a summary readable in five seconds, a checklist holding the task's acceptance clauses word for word, and detail folded below. this PR; `TestPRBody`
- [x] The exemplars match. `TestOneShape` reads the epic, task and PR exemplars
- [ ] dk approves the design on a real PR.

<details>
<summary>Detail</summary>

`make check` passes.

Red before, green now:
- `TestOneShape`: the epic template and exemplar, the task exemplar, the PR template and exemplar each carry the four headings in order, and `.github/pull_request_template.md` is the PR template.
- `TestPRBody`: ship refuses a body missing one of the bead's clauses and names the bead and the clause; it no longer appends the bead's Story and criteria, it appends `Closes:` only.

How: the epic template's Problem, Solution, Out of Scope and Success Criteria become Why, What, Not and Acceptance Criteria and move to the top (`bd lint` accepts Acceptance Criteria for an epic). The task recipe trades Story and `Not:` for Why, What and Not, and asks for one clause a line. The epic bead sdlc-vsq and this bead were rewritten into the shape and pass `bd lint`.

GitHub features used: a callout for the decision dk owns, task-list boxes, a fold. Not used, each overlapping the engine and left to dk: draft PRs, auto-merge, required checks, CODEOWNERS, labels for risk.

</details>
