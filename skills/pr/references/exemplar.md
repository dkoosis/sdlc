# Exemplar: a PR body written once, for dk (sdlc PR 219)

**Why this one:** it reads in seconds without its bead. The first paragraph says what changed in plain English and what it does not do; `Meets:` names the requirement; the checklist is the bead's acceptance clause word for word, ticked with its proof. The gate, the red-then-green tests and how it was built are folded under Detail.

*Source: sdlc PR 219, `fix: a PR merged into a branch still gets its no-review note, and a bead main closes is not also left open`, rewritten to the shape of R25 (the opened body had Goal and What headings), `Closes:` line dropped.*

---

**fix: a PR merged into a branch still gets its no-review note, and a bead main closes is not also left open**

The report now posts the "Merged with no bot review" note on a PR merged into a branch other than main, once, as it does for one merged into main. It says a bead was left open by a merge into a branch only when no merged PR into main closes that bead. A PR merged into a branch still closes nothing: its beads stay open until a PR into main closes them.

Meets: R15.

- [x] After the same steps, the report posts 'Merged with no bot review' on the PR merged into a branch once, and for the rebuilt bead says only 'closed <id>: #<main PR> merged'. TestScenarioReportNotesMergeWithNoBot and TestScenarioMergedLeftOpen, as extended in commit 602fecd on branch sdlc-itj-close-only-main, are red on main today and green when fixed. `TestScenarioReportNotesMergeWithNoBot`; `TestScenarioMergedLeftOpen` (both fail with pr.go at main)

<details>
<summary>Detail</summary>

`make check` passes.

Red before, green now:
- `TestScenarioMergedLeftOpen`: #165 (into sdlc-4wx-a) and #167 (into main) both close one bead; the report says only `closed <id>: #167 merged`.
- `TestScenarioReportNotesMergeWithNoBot`: #9, merged into sdlc-4wx-a, rated medium with no reviews, gets one note across two reports.

How: commit 602fecd, cherry-picked from sdlc-itj-close-only-main. In `closeMerged`, the rating and `sayUnreviewed` run before the base check; the left-open line first checks whether another merged PR into main closes the bead. Found by Codex on PR #217 after it merged.

</details>
