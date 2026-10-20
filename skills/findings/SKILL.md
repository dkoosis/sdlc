---
name: findings
description: Answers every review finding on a PR: fixed, or declined. A declined finding on the pull request carries its reason. Use when a review has come back and before the PR merges.
---

Stored on GitHub, as a reply in each finding's own thread. The exemplar is
`references/exemplar.md`.

1. Read every finding, the inline threads and the review summaries:

       gh pr view <n> --comments
       gh api repos/{owner}/{repo}/pulls/<n>/comments

2. Check each one against the code before answering. Reproduce it or read
   the lines it names; do not take the reviewer's word or your own.
3. Give each exactly one of three answers:
   - **fixed**: change the code, add a test that fails without the change,
     and name the commit and the test.
   - **filed**: true, but outside this PR. Write the bead (`/sdlc:bug` or
     `/sdlc:task`) and name its id and the reason it is out of scope.
   - **wrong**: say why, with the lines or the output that show it.
4. Reply in the finding's thread, so the answer sits under the finding:

       gh api repos/{owner}/{repo}/pulls/<n>/comments/<comment-id>/replies -f body="…"

   When the finding asks for 👍 or 👎, as Codex's do, react on it as well:
   `+1` for fixed or filed, `-1` for wrong.

       gh api repos/{owner}/{repo}/pulls/comments/<comment-id>/reactions -f content=+1

5. Push the fixes, then run `sdlc`. The PR merges only when no finding is
   left unanswered.

On a merged PR, which the banner names until its findings are answered,
answer each the same three ways and reply in its thread. The PR cannot
change, so a fix is **filed**: write the bead, and name its id in the reply.
