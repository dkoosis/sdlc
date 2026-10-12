---
name: merge
description: Merges one PR if it is green and its review findings are answered. Use when dk names a PR to merge.
---

Run `sdlc merge <pr>`. If it refuses, tell dk why in one line and the
skill that clears it: `/sdlc:findings` for unanswered findings; a PR that
waits for dk, he merges himself.

If the PR touched `skills/`, `hooks/` or `.claude-plugin/`, then run
`claude plugin marketplace update sdlc && claude plugin update sdlc@sdlc`
and tell dk the change shows in his next session.
