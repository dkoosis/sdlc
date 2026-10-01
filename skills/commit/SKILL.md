---
name: commit
description: Writes a commit message whose subject says what is now true. Use when committing work.
---

The subject says what is now true, in words a reader of `git log --oneline`
understands cold. No bead id in the subject or in the PR title, which a
squash merge turns into the subject (dk, 2026-09-30). The bead id goes in
the branch name, which is how the banner finds a bead's PR, and in the PR
body's `Closes`.
