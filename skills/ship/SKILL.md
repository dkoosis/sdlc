---
name: ship
description: Opens the PR for this branch, or pushes new commits to it. The pull request carries the work on this branch. Use when dk says ship, open the PR, or the work is ready for review.
---

Follow `/sdlc:pr`: it writes the body and ends by running
`sdlc ship --closes <bead id> --title "<subject>"`. Tell dk the PR's URL
and what `sdlc` says it waits for.
