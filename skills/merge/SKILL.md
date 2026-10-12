---
name: merge
description: Merges one PR if it is green and its review findings are answered. Use when dk names a PR to merge.
---

Run `sdlc merge <pr>`. If it refuses, tell dk why in one line and the
skill that clears it: `/sdlc:findings` for unanswered findings; a PR that
waits for dk, he merges himself.
