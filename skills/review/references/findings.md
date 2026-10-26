# Findings earlier reviews made here

The 19 findings bots left on sdlc PRs 202 to 222, each true, then each
review escape: a bug a later fix found in a merged PR. One line each: the
bug's kind, and the shape of code it hid in. An escape's line names the PR
and its fix, as #<pr>→#<fix>; sdlc wrap lists each escape until one does.

- #202 `pr.go`: an API's third state read as one of the other two: `mergeable` UNKNOWN (still being worked out) fell through to "CI running".
- #204 `review.go`: a deleted file's lines lost: a diff parser took the path from `+++` only, which is `/dev/null` for a deletion.
- #205 `sweep.go`: a guard checked once before a loop whose body can change what it guards (a merge installs a newer sdlc).
- #206 `review.go`: a fallback that drops a required step when every option is out: "no bot left, so no reviewer", where the rule says wait for the first.
- #206 `review.go`: a state found for display and never written back, so later decisions in the same run read the old map.
- #206 `review.go`: a search over one of two lists the same event lands in: comments searched, reviews not.
- #207 `pr.go`: the first match in an unordered slice taken where the rule wants the extreme: the first hung check, not the oldest.
- #209 `sweep.go`: one value written by two places from different starts: a deadline published at start, then a fresh one later.
- #209 `sweep.go`: a function prints one string and records another: the stored copy drops the prefix the caller passed.
- #212 `sweep_test.go`: a test sleeps a fixed time, then checks a process is gone; a zombie or a loaded machine fails it.
- #213 `sweep.go`: an unconditional reset on an error path destroys work an earlier step left: cleanup that assumes a clean start.
- #214 `sweep.go`: a CLI's wait returns at once in the window right after a write (no checks registered yet), and the caller reads it as done.
- #215 `banner.go`: the wrong escaper for the context: `url.PathEscape` on a query value leaves `&` and `+` raw.
- #217 `pr.go`: each turn of a loop filters against a snapshot taken before it, while earlier turns change what is true.
- #217 `pr.go`: an early `continue` placed before a side effect every case needs.
- #218 `sweep.go`: a tree rolled up one level only: each node updates its parent, not every ancestor.
- #219 `pr.go`: a retry that hangs on state the same pass removes: the bead closes, so a failed note is never tried again.
- #221 `pr.go`: an error thrown away, so a failed read looks like an empty value and a permanent action is taken on the default.
- #222 `sweep.go`: a timeout meant for one phase wraps the whole loop and kills the long phase after it.
- #284→#289 `title.go`: a failed lookup read as an empty value: a parent epic bd could not show became "no epic", and the read passed a title its epic would flag.
- #286→#288 `Makefile`: a path passed to a shell command unquoted: `basename $(CURDIR)` split on a space and took the second word as a suffix.
- #271→#312 `ship.go`: a model check run fresh each time with no memory of its last verdict, so each run flags the fix the run before suggested and the loop never settles.
- #284→#312 `title.go`: the same stateless re-read, reached from the bead recipes' title check.
- #208→#308 `environment.go`: a hand-written line scanner edits a file format a real parser exists for: setSFTPEnvironment's line edits misread an array whose last element closes it on the same line.
- #227→#308 `environment.go`: the same scanner grown to more keys: setPaymentAccount matched `key = "value"` by text and missed single quotes, inline tables and a comment right after the value.
- #285→#308 `setup_sftpkey.go`: a scanner helper reused for a new key: isTOMLKey read a `#` or `]` inside a quoted value as syntax.
- #496→#569 `store.go`: a resume record kept across a change to the work it records: an upsert refiled a proposal's new calls but kept the results an interrupted apply had recorded for the old ones, so apply skipped new calls as landed, bound `$N` to old ids, or sliced past a shorter list.
- #247→#312 `sftp.go`: a partial write read as nothing sent: an SFTP write refused after earlier packets landed was marked failed and the file removed, though close had already handed the server a truncated file.
- #178→#319 `publish.go`: a list with one entry per install read as one per name, so the last entry won: a stale install in another project made the banner warn.
- #310→#322 `wrap.go`: a printed step that names a file in another repo but not where to edit it, so an agent switched that repo's live checkout to its branch.
- #207→#323 `sweep.go`: a switch whose default is the action, not the hold: a wait it did not name (a draft) fell to "fix" and sent a builder.
- #217→#323 `pr.go`: a merge gate that lists the blocking states it knows and leaves out one GitHub enforces: a draft passed waitsOn, and gh refused the merge.
- #174→#327 `sweep.go`: a switch whose default is the action, not the hold: a wait sweepStep did not name fell to "fix" and sent a builder.
- #323→#327 `sweep.go`: a fix that added its case to the hold list and left the default as the action, so the next wait not named would fall to "fix" again.
- #509→#572 `client.go`: a child process left in the caller's process group, so the terminal's Ctrl-C reached a mnemd write mid-flight and cut it short, and the forwarded copy of the same signal was counted as a second one.
- #573→#575 `hub.go`: a generated file rewritten whole from what the generator knows, so lines dk wrote in reference/_index.md were dropped; and one item still in progress (a hub refresh applying) halted the whole phase instead of being skipped.
- #574→#576 `check.go`: a count flag taken without a lower bound (`--check-n -1` panicked in a slice), and an escape that handles the delimiter but not the escape character itself (`\|` split a table cell).
- #507→#579 `queue.go`: a file missing from its recorded path read as the user's "no": a proposal note dk renamed in Obsidian was declined, and for distill its nugs deleted.
- #566→#579 `queue.go`: an undo that deletes what the garden wrote without checking it is still what the garden wrote, so a nug dk edited after a distill was deleted with the notice.
- #577→#580 `feed.go`: a name derived from a sorted list of siblings, so skipping one unread item shifted every sibling's file name and pruned their nugs: a per-item guard where the name depends on the whole set.
- #535→#584 `delete.go`: a multi-step write whose later, optional step's error is reported as the whole write failing, though the main change had landed: a retry then hit "no such nug".
- #496→#585 `review.go`: an answer applied to the row as it is now, not as it was shown: a proposal refiled after the screen was drawn took the y meant for the old calls.
- #569→#585 `store.go`: a status update guarded on id alone, with no check that the row still holds what the reader saw.
- #554→#587 `lint.go`: a name rule checked against every file, blind to the file names the structure page fixes (`_index.md`, `brief.md`), so lint told dk to rename files into breaking.
- #224→#309 `qbomark.go`: an early-exit branch that resets a state it does not own: a retry that stopped before writing set an "unknown" mark back to "pending", so a later run read canapay's own payment as one made outside it.
- #254→#311 `pwlocate.go`: a miss counted as proof of absence without checking that the place looked is the right one: a processed-folder setting pointing at the drop folder made "not there" read as "in neither place".
- #233→#314 `setup_signin.go`: a started child process never waited on: each browser `open` in the long-lived MCP server left a zombie and a goroutine.
- #266→#319 `verify.go`: a check that warns and goes on where it should refuse: verify flagged a wrong processed folder, then promoted the batch anyway.
- #274→#319 `settle.go`: the same warn-and-go-on, kept when the reply wording was rewritten: a read under a flagged folder still offered a batch to settle.
- #303→#333 `ship.go`: a path from the tool's own repo hard-coded into a command it runs in other repos: clauseTests ran `go test ./cmd/sdlc/`, which does not exist outside sdlc, so every clause test read as not run.
- #305→#333 `ship.go`: the same hard-coded path copied into onMain, so red before green read every new test as failing on main.
- #233→#338 `tidy.go`: presence asked by a proxy key: tidy asked loto whether the branch was held, not whether a session was in the worktree, and loto says held for any worktree it never tracked, so about 25 were kept forever.
- #283→#338 `wrap.go`: a refusal read as the answer it hides: every non-zero exit from loto check --branch became a kept worktree with a plausible reason, so the wrong question went unnoticed.
- #172→#338 `wrap.go`: a repair run after the check it should clear the way for: loto doctor -repair ran after tidy, so a dead session's stale lock read as a live peer and kept every worktree.
- #321→#328 `vendorlink.go`: a check-then-insert across a confirm prompt, with the database enforcing only the other key: two connects each found the QuickBooks vendor free, then both linked it, because vendor_links was unique on registration alone.
- #321→#328 `connect.go`: a safety check run in the planning step, skipped on the branch where the thing to check does not exist yet: a vendor created at apply time sent its new Id to PaymentWorks without the ownership check the matched path ran.
- #539→#593 `lint.go`: a verb's reach fixed at one by a single `id` string whose empty value means "the whole base": the unreadable-file report and verdict took that one id, so lint refused two ids and no caller could grade a chosen set.
- #578→#593 `lint.go`: the same one-id shape in the walk's state (`id`, one `matches` list), where the duplicate-id check ran only when `id` was empty: a call naming several ids had no per-id answer for an unknown or twinned id.
- #580→#595 `feed.go`: identity by position: the feed found each memory's file by its rank in sorted slug order, so a sibling that slugs alike, added or deleted, moved other memories' text and ids.
- #594→#596 `move.go`: a check run on the resolved path, not the given one: resolvedAbove turned an absolute path through an in-root symlink into its target before linkedFolder looked, so move and capture --path wrote through the symlink the check exists to refuse.
