---
name: pr
description: Writes a pull request body that reads without its bead: what changed, why, and how it was checked. Use when work is ready for review; bin/sdloop ship opens it.
---

Stored on GitHub. The exemplar is `references/exemplar.md`.

1. Run `make check` and keep its result; the body reports it.
2. Title the PR with the commit subject (`/dk:commit`), which is the
   bead's title after its type. It becomes the squash commit, so it
   carries no bead id.
3. Write the body so it reads with nothing else open: the behavior after
   the change, why, and what happens where the change cannot hold.
4. Say how it was checked: the tests that were red before and are green
   now, each beside the acceptance clause it proves, and the gate's result.
5. Push the branch, whose name carries the bead id, and open the PR, with
   the body on stdin:

       bin/sdloop ship --closes <bead id> --title "<subject>"

   It adds the bead's Story and Acceptance Criteria and `Closes:` under
   the body. For work with no bead, `--closes none`. Run again after more
   commits, it pushes them to the same PR.
6. Run `sdloop`: it names what the PR waits for (CI, a review, dk, or the
   merge).
