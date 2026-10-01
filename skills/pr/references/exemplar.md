# Exemplar — a shipped PR: mnemd #143

*Copied from sdlc `exemplars/ship/reference-exemplar-pr.md`, frontmatter dropped.*

**Why this one:** of the merged PRs across sdlc, mnemd, loto, snipe, fo and canapay that close more than one bead, it is the one whose body a reader can act on with nothing else open. It gives the behaviour after the change, the rule that makes it safe, what happens when that rule cannot hold, the tests that were red on main keyed to the bead each one proves, the gates with their numbers, and `Closes:` naming both beads. It does all that in under 40 lines.

*Source: mnemd PR #143, `fix(nugbase): hold one writer lock from note to cache write`, merged 2026-09-19 as `da6d1978`, 18 files. Harvested 2026-09-21 (sd-knjr.11). The body below is the PR body with the reviewer bot's HTML badge dropped and nothing else changed. How we iterate toward one: nugbase `projects/dk/sdlc/playbooks/ship/guide-pr.md`.*

---

**fix: nugbase holds one writer lock from note to cache write**

Every mnemd writer now holds one vault writer lock from its first note of a
directory until its cache transaction commits: capture, correct, link,
delete, adopt (one turn per stamp, backup included), and each ingest copy
write or removal. The lock is an flock on <cachedir>/<key>.lock, with no
schema version in the name, so two binaries share it. While a writer holds
it, no other mnemd writer lands a file, so an advance from its note covers
only its own file (mn-pux, mn-0yk).

Store.Record writes the row, the directory's row, and the root's row (when
the verb made a directory there) in one transaction. If it fails, it marks
those directories unsettled, so recall reads them and finds the file.

A writer that waits 5 s without getting the lock still writes: the file, the
row, and an unsettled directory. It never advances. The directory fsync now
runs after the lock is released. Reindex does not take the lock; its rebuild
in short turns is mn-9fm. discard now runs under the lock.

Red on main, green here:
- mn-pux: TestCapture_IsFoundByRecall_When_AnIndexAndAnotherCaptureInterleaveWithIt
- mn-0yk: TestCapture_IsFoundByRecall_When_ACaptureBesideItFailsItsCacheWrite
- mn-0yk: TestCapture_LeavesTheInboxUnsettled_When_ItsCacheWriteFails
- lock timeout: TestCapture_LandsWithARowAndAnUnsettledInbox_When_TheWriterLockStaysHeld

The ship gate passed. Latency gate, best of 10: capture 16.6 ms, correct
20.1, link 20.0, delete raw 32.6, delete cast 36.8.

🤖 Generated with [Claude Code](https://claude.com/claude-code)

Closes: mn-pux, mn-0yk

Reviewer: cubic
