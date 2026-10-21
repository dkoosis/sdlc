---
name: ship
description: Opens the PR for this branch, or pushes new commits to it. The pull request carries the work on this branch. Use when dk says ship, open the PR, or the work is ready for review.
---

Follow `/sdlc:pr`: it writes the body and ends by running
`sdlc ship --commit <file> --closes <bead id> --title "<subject>"`. Tell dk
the PR's URL and the next step ship prints.

Ship pushes nothing while `make check` fails or a fresh review prints a P1
or P2, or judges an acceptance clause not met. Fix each in a commit, or
ship again with `--despite '<finding title or the clause>: <why it stands>'`
for each you decline.
The first ship made its commit: stage a fix and ship again with `--commit`
and a new message, or ship again without it to decline.
