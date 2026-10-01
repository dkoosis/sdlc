---
name: decision
description: Records a decision: what was chosen, the options weighed and why. Use when dk or an agent settles a choice later work depends on.
---

An open question is a bead; a settled one is a nug. Stored as a nug in the
nugbase, kind `reference/decision`. The exemplar is `references/exemplar.md`.

1. Check it is not already decided:
   `mnemd recall --kind reference/decision <words>`. A hit that still holds
   is the answer; cite its id.
2. Decide who settles it (spec rule 2). Reversible and supported by the
   facts, prior decisions and dk's stated values: settle it yourself and go
   to step 4. Hard to undo or spends money: it is dk's, step 3.
3. File the question as a child of the epic, titled with the question:

       bd create --type decision --parent <epic> --labels needs-dk \
         --title "dk decides …" --body-file -

   The body gives the options, the trade-offs and your recommendation. The
   banner then asks dk. Carry on with whatever does not depend on the answer.
4. Once settled, write one paragraph. The first sentence states the decision
   as a fact now true. Then who decided, when and where; the options weighed
   and why this one; and what it narrows or replaces, by nug id.
5. Capture it; the command prints the new id:

       mnemd capture --kind reference/decision "<the paragraph>"

6. If it replaces an earlier decision: `mnemd link <old-id> supersededBy <new-id>`.
7. Close the question bead with the nug id as its reason, and cite the id
   wherever the decision is used (an epic's Implementation Decisions, a
   bead's Givens).
