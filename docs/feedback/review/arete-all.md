# arete review: sdlc (`./...`), 2026-11-14

**Job:** sdlc is dk's personal CLI and Claude Code plugin. It reads beads, git and GitHub to show each session where the work stands and the next step, and it ships, reviews, merges and sweeps PRs, so agents build dk's intent with the least of his attention and the fewest tokens.

**Load:** one user. The banner hook runs at every session start, dozens a day, within a 25 s budget. ship and merge run per PR, 10–40 a day. `sdlc sweep` runs unattended for hours and drives `claude -p` builders. Everything else is a one-shot CLI.

## Verdicts

- **Correct:** sound where it guards durable state (tidy, wip refs, merge pinned to head). Two defects survived a skeptic. A sweep can hang on its own pending gate (F1). The banner closes a bead dk reopened for rework (F2). An epic sweep loses a child of a closed bead (F5).
- **Fit for purpose:** two of the five North Star measures do not measure. Cost is blank because the session model has no price (F3), and size works only in sdlc's own layout (F8). `--outcomes` reads a capped count of PRs against time windows (F4). The automatic simplify read costs tokens and nothing acts on it (F6). Two skills start the same sweep (F11).
- **Legible:** the docs say the report and `readPR` only read, but they close beads, comment on PRs and write the merge gate (F7). Three doc lines are stale (F15).
- **Changeable:** one package and plain functions. `go test -short` takes 20 s, but ship, sweep and merge are tested only by the nightly scenarios, which now take 11 min (below the cut, under R40). Two hidden contracts each cost a wide edit: sweep liveness is checked three ways at five sites (F10), and printed metric lines are parsed back by regex (F14).
- **Efficient:** fine at today's load. The banner's reads grow with history, not with change (F12), and with no recent recap the recap walk reads every transcript (F9). No speed machinery is spent where it does not pay.

## Findings

### 1. [F1] `cmd/sdlc/sweep.go:461` — Correct
correction · Confirmed (skeptic: survives) · 30 min · Correct, throughput
**Diagnosis** A sweep's fix round waits on `gh pr checks --watch` with no deadline, and that watch counts sdlc's own `sdlc/gate` status, which the round can leave pending with nothing to flip it.
**Why** An unattended overnight sweep hangs past `-t` while it holds the repo lock, so nothing else is built that night.
**Evidence** `watchChecks(ctx, n) // the next round reads what CI said` (sweep.go:461), which runs `command(ctx, "gh", "pr", "checks", n, "--watch")` (sweep.go:859). `readPR` → `writeGate` sets the gate pending while a finding has no answer (merge.go:103, 111). `gh pr checks 608 --json` lists `sdlc/gate` as a check.
**Fix** Bound the wait as `awaitCI` does (`WithTimeout(ctx, min(s.Replay, time.Until(s.end)))`), or poll `--json name,bucket` and ignore the `sdlc/*` contexts as `pr.ci` does with `notCI`.

### 2. [F2] `cmd/sdlc/pr.go:392` — Correct
correction · Confirmed (skeptic: survives) · 1 hr · Correct, Legible
**Diagnosis** `closeMerged` closes every open bead named on a `Closes:` line of a PR merged in the last 14 days, even one reopened after that merge. If a session has claimed it, the close is retried as the claim's holder.
**Why** The README says reopening a bead is how an epic moves back. The next banner undoes that silently, so rework drops off the board and out of `--outcomes`. The 10-26 review listed this below its cut.
**Evidence** `v.ids = slices.DeleteFunc(closes(p.Body), …)` (pr.go:392) and `if err := closeBead(ctx, p, id); err != nil {` (pr.go:439). `beadPR` (pr.go:151) already skips "a bead reopened after its PR merged".
**Fix** Skip an id whose bead was updated after the PR's `mergedAt`, as `beadPR` does with `since`, and add the scenario: a bead reopened after merge stays open.

### 3. [F3] `cmd/sdlc/northstar.go:57` — Fit for purpose
correction · Confirmed · 15 min · Fit, Correct
**Diagnosis** The price table has no `claude-fable-5-2`, and one unpriced model blanks the cost measure for both windows.
**Why** Cost is one of the five measures that steer all work. In sdlc, mnemd and canapay, `--outcomes` prints "no data for dollars".
**Evidence** `"claude-fable-5-1": {10, 50},` (northstar.go:57); `noDollars = append(noDollars, "model "+r.model+" is not in the price table")` (northstar.go:172).
**Fix** Add fable-5-2, and price an unknown model at its family's rate instead of dropping every dollar.

### 4. [F4] `cmd/sdlc/outcomes.go:37` — Correct
correction · Confirmed · 15 min · Correct, Efficient
**Diagnosis** `--outcomes` reads the newest 500 merged PRs, ordered by creation, to fill 60 days of windows. At today's throughput the 500th is 36 days old, so the "30 before" rework window covers about 6 days.
**Why** Rework is the R36 metric, and the gap grows as throughput, the measure meant to rise, rises.
**Evidence** `"pr", "list", "--state", "merged", "--limit", "500", ...` (outcomes.go:37)
**Fix** Read by window, as `mergedPRs` does: `--search merged:>=<now-60d>`.

### 5. [F5] `cmd/sdlc/pick.go:22` — Correct
correction · Confirmed · 15 min · Correct
**Diagnosis** An epic sweep finds its scope by walking parents through open beads only, so a child of a closed bead falls out. That is the shape triage leaves when it splits a bead. The child's merged PR then goes unclosed, and a later sweep can rebuild it.
**Why** Builder time and tokens go into work already merged, and the PR can be duplicated.
**Evidence** `if err := bdJSON(ctx, &open, "list", "--limit", "0"); err != nil {` … `in := inScope(open, id)` (pick.go:22-30)
**Fix** Compute scope from `allBeads` and filter the open set by it, with a scenario that puts a closed bead between the epic and an open one.

### 6. [F6] `cmd/sdlc/ship.go:166` — Fit for purpose
recommendation · Confirmed · 30 min · Fit, cost, size
**Diagnosis** Every ship of 25 or more code lines, and every re-ship, runs a haiku simplify read over the whole branch diff into the PR body. Nothing acts on it.
**Why** Of the last 7 PRs, 4 got no suggestion. The other 3 suggestions (#596, #593, #591) are still in the code. It costs tokens on every round and about 80 engine lines.
**Evidence** `simple, err = simplify(ctx, "origin/main", branch) // reports; never refuses` (ship.go:166)
**Fix** Delete the automatic read and its `--outcomes` line. Keep `skills/simplify` only as dk's manual ask.

### 7. [F7] `cmd/sdlc/merge.go:100` — Legible
recommendation · Confirmed · 30 min · Legible
**Diagnosis** `readPR` writes the `sdlc/review` and `sdlc/gate` statuses that guard merges. The report, which the package doc says "reads", closes beads, comments on PRs and updates plugins.
**Why** A reader hunting a bead closed with no command run, or a gate that flipped, will not look in a function named read or report. The 10-26 review flagged the same gap (F5).
**Evidence** `_, _, _ = readPR(ctx, n) // writes the gate again, now the review is on it` (ask.go:119); `v.notes, _ = closeMerged(ctx, g.merged, bs.open())` (main.go:351)
**Fix** Rename `readPR` to `gatePR`, or split out the write. Name the report's writes in its doc, or move `closeMerged` and `freshen` to a named step in `reports`.

### 8. [F8] `cmd/sdlc/northstar.go:323` — Fit for purpose
correction · Confirmed · 15 min · Fit
**Diagnosis** The size measure hardcodes sdlc's own paths, and any path missing at a revision fails the whole line.
**Why** `--outcomes` runs in every repo, and size is blank in canapay and wrong in mnemd.
**Evidence** `{"cmd/sdlc/*.go", ":!cmd/sdlc/*_test.go"}` … `command(ctx, "git", "show", rev+":SPEC.md")` (northstar.go:323-336)
**Fix** Count a missing path as 0, and count the repo's own Go where there is no `cmd/sdlc`.

### 9. [F9] `cmd/sdlc/recap.go:36` — Efficient
recommendation · Confirmed · 10 min · Efficient
**Diagnosis** The recap walk stops early only once it has found a recap. Otherwise it parses every newer transcript, which in this folder means up to 985 files and 667 MB.
**Why** It runs on the 25 s session-start hook.
**Evidence** `if mod[f].Before(best.at) { break } ... if t, _ := readTranscript(f); ...` (recap.go:36-43)
**Fix** Stop at files older than 14 days, or after about 20 files.

### 10. [F10] `cmd/sdlc/next.go:246` — Changeable
recommendation · Plausible (how often macOS reuses a PID is unmeasured) · 1 hr · Changeable, Correct
**Diagnosis** "Is this sweep alive?" is answered three ways at five sites, all by `kill(pid, 0)`, never by the sweep lock that knows. A reused PID keeps a dead sweep's claim and stalls its epic.
**Why** One fix has to land in five places.
**Evidence** `return strings.HasPrefix(actor, "sweep-") && err == nil && pid > 0 && !alive(pid)` (next.go:246); the same check appears at pick.go:152, start.go:143, status.go:205 and wrap.go:156.
**Fix** Add one `sweepAlive` that probes the `holdSweep` lock with `F_GETLK`, and call it at all five sites.

### 11. [F11] `skills/sweep/SKILL.md:1` — Fit for purpose
recommendation · Confirmed · 30 min · Fit, size
**Diagnosis** Since #605 and #606, Bruce runs `sdlc sweep` on an epic or the whole backlog. The sweep skill is a second way to start the same run.
**Why** AGENTS.md says one way to do each thing. The skill count rose from 14 to 15 in 30 days, against the size measure.
**Evidence** bruce: "`/sdlc:bruce` with no epic … takes the whole repo … with `sdlc sweep`"
**Fix** Fold sweep's `-t` usage into Bruce, delete `skills/sweep`, and route "sweep" to Bruce in help.

### 12. [F12] `cmd/sdlc/bd.go:153` — Efficient
recommendation · Confirmed · half day · Efficient
**Diagnosis** The banner's reads grow with history:
- every bead ever, now 1.3 MB of JSON, read twice when `closeMerged` closed one;
- the same 14-day merged set searched twice;
- two gh calls per open PR for the rating.
**Why** The work is dk's wait at every session start, and it grows with throughput toward the 25 s budget.
**Evidence** `bdJSON(ctx, &all, "list", "--all", "--exclude-type", "event", "--limit", "0")` (bd.go:153); pr.go:306 and :347; pr.go:139-141
**Fix** Read open beads plus the current epic's children, mark closed ids in memory, merge the two searches into one, and read ratings in one GraphQL query.

### 13. [F13] `cmd/sdlc/tidy.go:98` — Correct
correction · Plausible (unverified whether `loto` reports a headless builder's worktree as free) · 30 min · Correct
**Diagnosis** An epic check's worktree is clean, detached and not git-locked, and tidy never asks the sweep's locks. A `wrap --tidy-only` during a sweep can therefore delete the folder a builder is working in.
**Why** The builder's run and its tokens are wasted. No committed work is lost.
**Evidence** `inUse := locked && lockLive(reason) || wt == t.here || …` (tidy.go:98)
**Fix** Have the sweep add its worktrees with `--lock --reason "sdlc (pid N)"`, as ask.go:164 does.

### 14. [F14] `cmd/sdlc/prepush.go:196` — Changeable
recommendation · Confirmed · 30 min · Changeable
**Diagnosis** `--outcomes` reads the pre-push and review lines back from PR bodies by regex. Only the nightly scenarios check what the writer actually prints.
**Why** A change of wording passes PR CI and zeroes the metric until the next audit. The 10-26 review flagged the same coupling (F15).
**Evidence** `fmt.Fprintf(&modes, "%s%s, $%.2f: %d findings, %d fixed, %d declined", ...)` (prepush.go:196) against `prePush` (addressed.go:113)
**Fix** Add one `-short` test that matches the written line against `prePush` and `reviewLine`.

### 15. [F15] `cmd/sdlc/doc.go:1` — Legible
recommendation · Confirmed · 10 min · Legible
**Diagnosis** Three doc lines mislead:
- `doc.go` holds a stray pointer, not the package doc;
- status.go:14 says `openPRs` posts a status, which it does not, and so justifies a duplicate PR read;
- main.go:27 lists the commands without `status` and `sweep`.
**Why** Each sends a reader to the wrong place.
**Evidence** `// How a PR's review level is rated: rate in rating.go runs the ladder.` (doc.go:1); `// It reads open PRs itself, not with openPRs, whose rating posts a status.` (status.go:14)
**Fix** Delete doc.go and move its line to rating.go, delete status.go's clause, and cut main.go's list to "each help tag says what it does".

## Below the cut

- The decision logic of ship, sweep and merge is tested only by the nightly scenarios, now about 11 min. 4 of the last 10 nightly audits failed. R40 keeps the scenarios off PRs. Extracting pure cores with `-short` tests would leave R40 as it is (1 day).
- `ship --closes none` with a new body drops the PR's `Closes:` lines (ship.go:174). A skeptic found that no documented path reaches it, so it is demoted to Plausible. The 10-26 review listed it too. Refusing a fresh body that drops an id would harden it (15 min).
- The sweep sets `BEADS_ACTOR` process-wide (sweep.go:63). State with no owner.
- `holdSweep`'s lock is close-on-exec, so it lapses for a few milliseconds during `handOn`'s exec.
- `benched.tsv` and `rules.seen` are rewritten unlocked. The next write heals them.
- Makefile:72 says the race run takes "about 4 minutes". It takes 10–11.
- `sdlc title` runs two Fable reads per title and logs no outcome, so `--outcomes` cannot judge it.

## Receipts

- ↩ "main is red" is cleared by any green push run (pr.go:275). Refuted: SPEC.md R41 says a failed daily run is the next step "until the next push run finishes".
- ↩ A rework branch reuses old pre-push review state (prepush.go:34). Refuted: `checkBase` (ship.go:112) refuses a branch whose PR already merged before any state is read.
- ↩ Pin the pre-push reader off gemini (prepush.go:105). Not reported: the gemini trial (sdlc-kmjg.35) runs to dk's 11-22 review.

All agents ran: pass1-correctness, pass2-concurrency, pass3-persistence, and the Changeable, Legible, Efficient and Fit for purpose reviewers, plus five skeptics on the top five.
