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
   - **filed**: true, too large for this PR, and someone waits for it. Write
     the bead (`/sdlc:task`, or a bug through `sdlc:help`) and name its id.
   - **declined**: wrong, with the lines or the output that show it, or an
     improvement no one asked for. Say which.
4. Reply in the finding's thread, so the answer sits under the finding:

       gh api repos/{owner}/{repo}/pulls/<n>/comments/<comment-id>/replies -f body="…"

   A finding of severity `dk` (`· dk ·`, or `- dk` in the body's review
   section) is not yours to answer: ask dk in one line, with every reason
   `sdlc merge <n>` names, and go on. Once he says go, run the `sdlc merge <n> --dk '<his
   words>' --on <key>` it prints. Never resolve its thread.
5. Push the fixes, then run `sdlc`. The PR merges only when no finding is
   left unanswered.

dk's correction from an epic's words review ("review the words <epic>
shows the client's user") is a finding too: fix the line, and add the
corrected line to docs/voice.md in the same PR, so no correction is made
twice.

On a merged PR, which the banner names until its findings are answered,
answer each the same three ways and reply in its thread. The PR cannot
change, so a fix is **filed**: write the bead, and name its id in the reply.
