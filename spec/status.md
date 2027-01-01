# Status, the banner and outcomes

**R47.** `sdlc status <id>` MUST take any bead's id and print, in plain words and with no requirement numbers, each of an epic's beads, or a bead that is not an epic and then each bead beneath it (source: sdlc-rn7a), as landed, in review, building, stopped (with the reason its stop note gives), waiting on dk, ready, blocked or deferred until the date its defer date names (source: sdlc-v2y3.11); each branch or worktree of those beads whose work is not on GitHub; and the cost so far from the sweep's run records. Where the facts do not settle a state it MUST print "unknown"; a claim held by a sweep that has ended reads as free. It MUST change nothing (source: dk: 406cd527bb93). `sdlc status` with no id MUST print, changing nothing, the running sweep's bead, its step, how long it has run, and its pid and the file it writes to in one line, else that none runs (source: sdlc-wqjq); each bead the next sweep would build, decided by the function the sweep picks with (`picks`, `cmd/sdlc/pick.go`), and each other ready bead as skipped, with the reason the sweep gives: for a sibling in progress, the sibling, who claims it and, once that claim's lease has run out, how long ago and the command that releases it, which neither runs (source: sdlc-x2oz); each bead labelled hold with the reason its newest "Held: " comment records, else, when it has comments, the command that reads them and no advice to lift the hold (source: sdlc-lqpy), else how to lift the hold; where it names no bead to build and bd list, bd ready and the stalled beads were all read, one line counting, each once, the beads held that have such a line and the deferred beads, when there are any, and saying for at least how many whole days the oldest has stood, a hold dated by its newest "Held: " comment and a deferral by its last update, with no age when none is known or it is under a day (source: sdlc-a3kk); and each open PR (source: sdlc-02xg); and each nug tagged to/bruce that no bead cites, as a proposal for Bruce (source: sdlc-d8t5). While a sweep runs, either form MUST print the sweep's line first, within 5 seconds, and name each call that does not answer in time as "not read: <why>" rather than wait on it (source: sdlc-hs9g).

So that: "dk's attention": anyone learns where an epic or any other bead stands from one command.

**R59c.** The banner MUST print the lines of each file `~/.local/state/sdlc/health/notes/<repo>.txt`, "! " before each: every line in a session in that repo or a worktree of it, and only the first line in any other repo (source: one repo's 14 notes filled every other repo's banner; sdlc-2mgb), after the failing jobs of R59b (source: a job that runs and does nothing should not wait for dk to find it; sdlc-jiyn):

- Each repo's own nightly check writes its file whole, one plain line a note, opening with a line that counts them when there are two or more; an empty file means healthy and prints nothing. sdlc judges nothing in it.
- A file not written in 36 hours prints, in every repo and in place of its lines, "<repo>'s nightly check last ran on <date>, <n> days ago, so these notes may be out of date. Ask Claude to look into it."
- A notes directory or file it cannot read prints no note, and the banner's other lines still print.

So that: "dk's attention": a job that ran and did nothing reaches dk where he already looks.

**R30.** `sdlc --outcomes` MUST count as a fix every merged PR whose title's type is fix, as well as one that closes a bug bead, and blame it on the merged PRs that touched its lines within 30 days before it.

So that: "lands as meant": the rework rate counts every fix, so the measure is true.

**R94.** (changes R30's measure, keeps its count) `sdlc --outcomes --readings` MUST print "lands as meant (%)", direction up: of the last 50 merged PRs, the share that R30 counts no fix for within 30 days and that no correction from dk names after its merge. `--outcomes` MUST keep printing "reworked within 30 days: N of the last 50", which AGENTS.md's gate reads.
(source: dk said: "yes, as you recommend", 2026-12-20; the source of a correction waits on the needs-dk child; the rest: mine)

So that: "lands as meant": a PR that works but is not what dk meant counts against the measure. Check: an outcomes test with one fixed PR and one PR a correction names reads 96 on 50 PRs.

**R71.** `sdlc --outcomes` MUST print beside each North Star measure it reads from Claude Code transcripts (dk's minutes per closed bead, cost, and dk's replies that only confirmed) the value `sdlc health` kept for it in its ledger (R62) about 30 days before: the newest reading of that measure and repo 27 to 34 days old, or "no earlier reading". It MUST NOT read transcripts for the 30 days before the last 30, since Claude Code deletes them after 30 days (epic sdlc-h97f) (source: mine, from --outcomes printing 338 beads closed in 0.7 session hours for that window on 2026-11-18).

So that: "cost": a month-on-month comparison reads the month that was, not the few transcripts left of it.

**R74.** `sdlc --outcomes` MUST read sdlc's North Star measures over the 30 days before it runs, DORA's definitions where DORA has one (the bead sdlc-iu1g) (source: dk approved the set; dk: close reason of sdlc-v2y3.1 for the guardrail, the p90 and list price; each cap, window and threshold: mine):

- deployment frequency: PRs merged to main a week, a guardrail held flat, since it is an ambient signal and not a goal. A merge is our deploy, as the next session installs it. Its reading's value starts with its count of flags, so health ranks it only when one is raised or cleared: a sharp change, when the last 7 days' merges are under half or over twice the weekly mean of the 21 days before them; and a hotspot, when the file the most merged PRs changed, test files and SPEC.md aside, was changed by more than a quarter of them and at least 8.
- lead time for changes: the median hours from a PR's first commit, by its author date, to its merge.
- rework: DORA's deployment rework rate, the share of the last 50 merged PRs reworked (R30, R36).
- dk's attention: dk's minutes per closed bead, read from Claude Code transcripts of sessions he was in: for each reply of his, the time since Claude's last reply before it, or since his own reply after that, so a wait counts once, at most 10 minutes, as a reply read on return from a break still costs a read; agent time is cost, not this. The reading is the mean; `--outcomes` also prints its p90 over the beads closed, each session's minutes split evenly among the beads closed while it ran, and names the three beads of the last 7 days that took the most. And the share of his replies that only confirmed a recommendation.
- cost: list-price dollars per closed bead: tokens priced at the API's list rates, not dk's subscription bill, so it tracks effort and costly against cheap model use.

DORA's failed deployment recovery time is not read: a bad merge here is fixed by the next bead, and rework counts it.

So that: "dk's attention": each measure means what its name means outside sdlc, and dk's own minutes are read, not guessed.

**R92.** (changes R74) `sdlc --outcomes` MUST read sdlc's North Star as five measures and two limits: lands as meant (R94), lands without rescue (R95), dk's attention (as R74 reads it today), bloat (R97) and documents hold (R96); and lead time for changes and cost, each a limit (R93), read as R74 reads them today. It MUST NOT read deployment frequency or its guardrail, nor size.
(source: dk said: "yes, as you recommend", 2026-12-20, approving the seven measures and their directions; dk said the old statement "no longer says anything about the quality of what's being produced. It's entire focus now seems to about making everyting small", 2026-12-20; each definition's wording: mine, as nug 35adaf9beb4b holds it)

So that: "lands as meant": the measures health ranks are the ones dk's North Star names. Check: `bin/sdlc --outcomes --readings` prints one line for each, and none named deployment frequency.

**R100.** (adds) A stalled bead is one in progress with no open PR, no live claim, no defer date and no commit on its branch for 48 hours. `sdlc status --due` MUST print, across every repo `sdlc health` walks, each bet bead (R99) whose defer date has passed or falls within 2 days, with its replay command, baseline and expected value, and each stalled bead with the day it was last touched and its branch, one line each, oldest first; a stalled bead whose PR merged, with no commit on its branch since, is printed as owed a close instead. `--count` MUST print only how many are past due. It MUST change nothing, and a repo that does not answer within 30 s prints as not read (source: mine; the close owed: the bead sdlc-e2rp; 30 s, as bd can take that long on a repo other sessions are using: the bead sdlc-jg91.8).

So that: "dk's attention": one command says what open work is owed.

Check: `TestStatusDue`, with a repo whose `bd` hangs.
