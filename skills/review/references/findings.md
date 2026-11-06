# Kinds of bug earlier reviews missed

Each line is one kind of bug, with an example of the code it hid in. They come
from bot findings and review escapes (a bug a later fix found in a merged PR).
The incidents behind them are in this file's history, up to commit 76f184b.

## State read wrongly

- A third state read as one of two: `mergeable` UNKNOWN fell through to "CI running".
- A failed read taken as an empty value, then a permanent action on the default: an epic bd could not show became "no epic".
- A miss taken as proof of absence, with no check that the place looked is right: a note renamed in Obsidian read as the user's "no".
- A refusal read as the answer it hides: any non-zero exit from a check became "worktree held", with a plausible reason.
- A refused write dropped as done: bd would not close a bead another actor held, so a merged PR left it open and the sweep stalled.
- Presence asked by a proxy key: asking whether a branch is held, not whether a session is in the worktree.
- State read back from an error's wording, or one sentinel for every failure: a missing file and a broken one get the same words; every probe error reads as "check the connection".
- A model's free-text answer matched word for word against a stored string.
- A comparison made on values rounded for display: precision 0.5 → 0.4996 compared at three places read as no fall, so the alert never went.
- A model's JSON taken as parsed with no check of the field that decides: an answer with no `verdict` read as a refusal with an empty reason.
- A running total labelled by the latest run's kind, where earlier runs were of another: all a branch's cost put under its last read's mode.
- A partial write read as nothing sent: a write refused after earlier packets landed was marked failed.
- A CLI's wait that returns at once right after a write (no checks registered yet), read as done.
- The first match in an unordered slice, where the rule wants the extreme; one entry per install read as one per name, so the last wins.
- A file format's special case missed: a diff's `+++` is `/dev/null` for a deletion; a type whose JSON form differs from its Go shape, run through schema inference.

## Old snapshots, ordering and processes

- A decision on a read taken before a loop, a human prompt or a claim, then trusted after it: a bill paid while the confirm waited still went out.
- An update guarded on id alone, or an answer applied to the row as it is now, not as it was shown.
- A write by key that checks the row only afterward: an upsert over a row the user owns had already changed it.
- A check that answers yes or no and throws away what it read, so the caller can only drop the row, never refile it.
- A check-then-insert with the database enforcing only another key: two connects both linked one vendor.
- A state found for display and never written back; one value written by two places from different starts; a function that prints one string and records another.
- A model check with no memory of its last verdict: each run flags the fix the last run suggested, and the loop never settles.
- A model check free to refuse without limit: each new wording draws a new objection, and a title went through five.
- A step reported before the step that can fail: a success page written before the token swap; a callback handed on before its state is checked or its page is written.
- A repair run after the check it should clear the way for.
- A new skip that writes its reason ahead of the gate the old step sat behind: a later read said "no scratch copy" in a repo with no go.mod, where no copy was ever possible.
- A timeout meant for one phase that wraps the whole loop; a human step inside one blocking call the host can cut short.
- A fixed time limit on work that grows with its input: a review of 1,753 test lines hit its 10 minutes, and the PR shipped unreviewed.
- A child watched only by its total time, so a hung one sits until the whole limit ends.
- A child process left in the caller's process group, a child never waited on, or a stop-signal hold that ends before the caller's post-send work does.
- A score or gate that hangs on a network call under a latency budget, so two runs of one build disagree.
- A gate run at lower priority (a QoS or nice clamp) to spare the machine while tests in it time themselves: the hook-timing tests met their 1 s budget only on an idle Mac.
- An agent told to re-run a whole suite for a figure CI or the merged PRs already recorded: an epic checker ran the scenarios twice around one PR, ten minutes for one coverage number.

## Half-done work and other people's edits

- A reset or cleanup on an error path that destroys work an earlier step left, or that handles one of two copies of the same thing.
- A retry that selects one status of a half-done write, or hangs on state the same pass removes.
- A resume record kept across a change to the work it records; an update or staleness gate that clears a landed half, so it is written again.
- A later, optional step's error reported as the whole write failing, though the main change landed.
- An early-exit branch that resets state it does not own; an early `continue` before a side effect every case needs.
- A second path to a recorded state that skips a step the first path takes: a batch marked accepted, its bills never marked paid.
- A generated or mirrored file rewritten or deleted with no check that it still holds the tool's last write: lines dk wrote were dropped.
- An "edited since" check that compares only the body, or a fingerprint taken before the tool's own last write.
- A log trim or stale-data cleanup with one rule: keeping the newest line per key dropped the ownership line; old schema versions grew for ever.
- A schema check that rebuilds a table when a column is unregistered, erasing what it held.

## A rule or a fix that reaches too little

- A fix or rule at one site where the flaw reaches its peers: one reader skipped client repos, its peer did not; the branches beside the fixed one kept the fault; a fix scoped by one value.
- A list holding one example where the rule names a class: `clientRepos` said canapay alone.
- A workaround at one drawer, where the cause is upstream.
- A switch whose default is the action, not the hold: a wait it did not name fell to "fix" and sent a builder; a merge gate that omits a state GitHub enforces.
- A fallback that drops a required step when every option is out.
- A check that warns and goes on where it should refuse; a guard that refuses the case its tool was built for.
- A guard that trusts a variable for where it came from: `rm -rf "$tmp"/*` passed because `tmp` came from `mktemp`, but a failed `mktemp` leaves it empty and the line deletes `/*` (#501 after #500).
- A skip flag accepted on every path, though only some can prove a person answered.
- A safety check in the planning step, skipped on the path where the thing to check does not exist yet.
- A search over one of two lists an event lands in; a tree rolled up one level, not to every ancestor.
- A rule run against every file, blind to the names the structure fixes (`_index.md`); a prose rule run on code, whose words the language and its APIs fix: the terms check refused Go's `context` and shell's `rm`, 155 hits on two mnemd PRs (#356 → #488).
- Identity by position or by a reused key: a file name from a sibling's rank in a sorted list; memory keyed by an id a reset restarts; one keychain slot for two environments; one `id` whose empty value means "everything".
- A signal keyed coarser than its owner: a wake keyed by repo, not by the session that shipped the PR or started the sweep, so one session's CI result woke every session in the repo.
- A lookup keyed to one harness or host: a session found by `CLAUDE_CODE_SESSION_ID` alone; a readout of a local copy of a ledger written elsewhere.
- A figure computed behind a switch it should not depend on; a replay tool that filters input differently from the code it replays; a blame count that treats a line every release rewrites as authored code.
- A path that never asks which repo it is in, so an outside model reads client code; a path from the tool's own repo hard-coded into a command run in others.
- A readiness check that reads settings where the gate also needs what only the far side knows at use.

## Tests that prove less than they seem to

- A test that sleeps a fixed time, then checks a process is gone.
- A new guard placed ahead of the step an older test checks, so the test passes on the guard's refusal.
- A changed rule whose old expectation lives in tests the PR's CI skips: #478 changed when a later read proves, and two scenario cases still expected the old rule until the daily audit failed.
- A test of the value, not the effect: it checks the href, never that a click opens it; a fake that ignores the key the real system uses; a tool never run through its library's schema check.

## Input, formats and built files

- The wrong escaper for the context: `url.PathEscape` on a query value; a value written raw into a single-quoted scalar.
- User text as a bare argument to a command that reads flags: a body starting with `-`, with no `--` before it.
- A path unquoted in a shell command; `$([[ -f x ]] && printf …)` under `set -e`, which ends the script when the test fails.
- A hand-written scanner where a real parser exists, growing with each key; a parser written for one layout of a file that comes in two.
- A format's own syntax taken as one scalar, or a list rebuilt from its plain items only, dropping the rest.
- A schema or lint rule that admits a field shape no write path can produce: a kind whose goals are a list of maps, while capture and correct wrote only scalars and lists of strings.
- A count taken without a lower bound; an escape that handles the delimiter but not the escape character.
- A check on the resolved path, not the given one, so it misses the symlink it exists to refuse.
- A skip list of prefixes that misses some cases; a summary taken from a body's first line, which is often a heading.
- A build step that puts a file where the format does not look for it, or a manifest that never names it.
- A link in a scheme the surface never opens (obsidian:// in a console); kept state migrated one field at a time, so old links stay dead.
- A thing addressed by its file path alone, where it has a stable id and moves: a nug renamed or recased in Obsidian read as absent, and a vault named by hand that Obsidian registered under another name.

## Words that reach a person

- A stop that sends the user to a person ("ask dk"), or hands them a fix they cannot make, where it must give their own next step.
- A stop that names the fix and not the likely cause; a diagnosis step where the fix is known.
- A message that tells them to watch when their next step is an action, or that treats every cause of a state alike.
- A restart instruction where nothing needs one, or a startup that drops tools on a fault its own fix needs them for.
- A warning raised on "no data to compare", or one warnings list serving both the log and the person.
- A claim about what the product cannot do, or a tool description or help line, left standing after a change makes it false.
- A printed step that names a file in another repo but not where to edit it.
- A fixed-width clip on a line a person reads, where the end carries the point: a sweep cut each builder line at 99 characters and dropped "I'll rerun it later".
- One layer's error shown to a person as another layer's: a nug page said "issue not found", the bead tracker's words.
- The project's word for a thing replaced at some sites and not others: a review queue's banners and ask lines said "note" where the term is "nug", through six PRs.
- A status row shown passing for a check that did not run: a health check rendered "signed in (live connection not tested)" green, and its headline's dot and words came from two inputs, so 🟡 sat beside "Ready to pay bills" (canapay #420→#426).
- A decorative card that reads as a button and does nothing: a sign-in page's "Go back to Claude" card with a back arrow, while the real instruction, "close this tab", sat in small grey text under it (canapay #360→#428).
