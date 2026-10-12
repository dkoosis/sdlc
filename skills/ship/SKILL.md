---
name: ship
description: Opens the pull request for the work on this branch, or pushes new commits to it. Use when dk says ship, open the PR, or the work is ready for review.
---

Follow `/sdlc:pr`: it writes the body and ends by running
`sdlc ship --closes <bead id> --title "<subject>"`. Tell dk the PR's URL
and what `sdlc` says it waits for.
