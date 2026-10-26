# arete review: sdlc (`./...`), 2026-10-26

**Job:** sdlc keeps every Claude Code session and agent pointed at dk's goal. It knows where the work stands (bd, git, GitHub) and proposes the next step toward done, so agents turn dk's intent into correct software with less time, fewer tokens and less restating.

**Load:** one user, about 18 merged PRs a day, dozens of sessions a day. A short-lived Go CLI run from three hooks (SessionStart banner, PreToolUse guard, Stop watch) and by agents (ship, review, merge, sweep, wrap, title).

## Verdicts

- **Correct:** sound in the common path. Four real gaps sit where state crosses a boundary: tidy's fail-open status (F3), the merged-PR window (F4), merge not pinned to the judged head (F6), and the temp worktree tidy can delete (F7).
- **Fit for purpose:** the core job is weakest here. The banner's Next stops at the first PR even when only dk can act on it (F1). `--outcomes` measures the North Star with blind windows (F10). Two pieces earn no place: handoffs (F11) and `inflight` (F12).
- **Legible:** the docs mostly hold. Bare `sdlc` writes state, which the spec says it does not (F5), and five doc and help lines are wrong (F9).
- **Changeable:** good for its size: plain functions and one `command()` helper. One coupling has already cost a wide edit: printed text that other code parses back (F15). `make check` runs in 10 s; the full suite takes 168 s.
- **Efficient:** sound. No input grows past the banner's 25 s. `watch` polling multiplies gh calls (F13), and the handoff reader grows with all history (F11).

## Findings

### 1. [F1] `cmd/sdlc/pr.go:110` — Fit for purpose
correction · Confirmed (skeptic: survives) · 1 hr · Fit, Correct

**Diagnosis:** The banner's Next looks only at `prs[0]`, in gh's newest-first order. When that PR waits on dk or on CI, the session gets a step it cannot take, while other PRs and ready beads go unnamed.

**Why:** This is the North Star's core measure: a session starts the right work without dk restating. "dk reviews and merges #n" was the most common Next in 300 recent transcripts (27). The sweep already skips dk's PRs and waiting PRs (R18, `sweepStep`); the banner does not. R8 allows two steps, and the banner shows one.

**Evidence:** `pr.go:110` `p := prs[0]`; `nextStep` (next.go:104) returns that step before any other PR or bead is looked at. `openPRs` (pr.go:227) never sorts.

**Fix:** In `prNext`, skip PRs whose step is dk's or a wait, and fall through to the next PR the agent can act on, then to the epic's bead. Show dk's PR as the second step.

### 2. [F2] `cmd/sdlc/pr.go:112` — Correct
correction · Confirmed (skeptic: survives, first half) · 45 min · Correct, Fit

**Diagnosis:** The banner calls `waitsOn` with no review threads. A green PR whose bot finding has no reply is proposed as "merge #N", and then `sdlc merge` refuses. A high PR is sent to dk before its findings are answered.

**Why:** The banner, merge and sweep should say the same thing about a PR (#87). Today an agent follows the banner into a refusal.

**Evidence:** `pr.go:112` `what, b, why := waitsOn(p, nil, benched)`. A bot's posted review sets `reviewedBy`, so `awaits` is false, and bot reviews are COMMENTED, so `ReviewDecision` never fires.

**Fix:** Have the banner read review threads for the PR it names, using `threadsQuery` (one GraphQL call inside `sourceWait`), and add a `finding` case to `prNext` ("answer the findings on #N", `sdlc:findings`). Typed constants: dropped by the skeptic.

### 3. [F3] `cmd/sdlc/tidy.go:82` — Correct
correction · Confirmed (skeptic reproduced it) · 5 min · Correct

**Diagnosis:** tidy discards `git status`'s error, so a worktree whose status fails reads as clean and is removed with `--force --force`, uncommitted work included.

**Why:** At this scale, losing dk's uncommitted work ranks top. It is rare (a corrupt worktree index; a ctx timeout fails safe), but the fix is one condition.

**Evidence:** `tidy.go:82` `if dirty, _ := command(t.ctx, "git", "-C", wt, "status", "--porcelain"); dirty != "" {`. Reproduced in a scratch repo: status exited 128, `rev-list` printed 0, the remove exited 0, and the work was gone.

**Fix:** `if dirty, err := …; err != nil || dirty != ""`: keep the worktree and name the error.

### 4. [F4] `cmd/sdlc/pr.go:278` — Correct
correction · Confirmed (skeptic: survives, low) · 5 min · Correct, Fit

**Diagnosis:** "The last 20 merged PRs" are the 20 most recently created, because `gh pr list` orders by creation. A PR dk takes two days to merge on GitHub drops out, and nothing closes its bead.

**Why:** `closeMerged` is the only thing that closes a bead for a PR dk merges on GitHub, and those are the PRs that wait longest. A missed bead is ready again, and the sweep builds it a second time. There has been no miss in 361 PRs, but #182 and #189 came within one.

**Evidence:** `pr.go:278` `ghJSON(gh, &prs, "pr", "list", "--state", "merged", "--limit", "20", …`. Live: #343 (created 10-25, merged 10-26) lists below #344–364. `outcomes.go:28` and `wrap.go:177` share the root.

**Fix:** Select by merge date: `--search "merged:>=<14 days ago>"`, as `mergedFindings` already does.

### 5. [F5] `cmd/sdlc/main.go:355` — Legible
correction · Confirmed · 30 min · Legible, Correct

**Diagnosis:** Bare `sdlc` closes beads, comments on PRs, updates plugins, and rewrites `seen.tsv` and `benched.tsv`. SPEC says the report proposes and does not act, and seven skills tell agents to run it as a lookup.

**Why:** A bench note shows "on the first banner that sees its cause … and not after". An agent's lookup in triage uses it up before dk's next session start sees it. Each lookup also spends up to 15 s on plugin updates.

**Evidence:** `main.go:355` `ack()`; `main.go:315` `closeMerged` leads to `bd close` and `gh pr comment`; `main.go:293` `refresh(ctx, freshWait, freshen)`. SPEC.md:14 lists "A report that decides or acts" as a non-goal.

**Fix:** Call `ack()` only on `--hook` runs, and name the report's tidy-ups as exceptions in SPEC's non-goal and R8.

### 6. [F6] `cmd/sdlc/merge.go:150` — Correct
correction · Confirmed mechanism · 15 min · Correct

**Diagnosis:** `gh pr merge` squashes whatever head the PR has when the call lands, not the head whose CI, threads and rating were checked.

**Why:** A sweep or another session can push between the read and the merge, and an unreviewed head merges with no CI.

**Evidence:** `merge.go:150` `command(ctx, "gh", "pr", "merge", n, "--squash", "--delete-branch", "--repo", repo)`.

**Fix:** Add `--match-head-commit p.Head`.

### 7. [F7] `cmd/sdlc/ship.go:853` — Correct
correction · Plausible (two agents found it) · 15 min · Correct

**Diagnosis:** The sweep's Claude review runs in an unlocked, clean, detached temp worktree. tidy, which fires automatically 10 min after an idle turn, can remove it mid-review.

**Why:** The review fails and is paid for twice. In the worst case it prints `{"findings":0}` and an empty review posts, which marks the PR reviewed.

**Evidence:** `ship.go:853` `command(ctx, "git", "worktree", "add", "-q", "--detach", dir, p.Head)`; tidy.go:80 keeps only locked worktrees. Missing evidence: how long before loto registers the headless reviewer.

**Fix:** `worktree add --lock` at ship.go:513 and :853, and remove with `--force --force`.

### 8. [F8] `cmd/sdlc/sweep.go:145` — Correct
correction · Confirmed (cancel) / Plausible (fix) · 20 min · Correct

**Diagnosis:** After ^C, `build`'s dirty check runs on the cancelled ctx and reads clean. `fix` never checks status at all. Either way, uncommitted edits ride along to `main`, into the next bead's builder.

**Why:** A bypassPermissions builder that finds a dirty tree may stash, discard, or commit another PR's half-done fix.

**Evidence:** `sweep.go:145` `if dirty, _ := command(ctx, "git", "status", …); dirty != ""`; `fix` already uses `context.WithoutCancel` (sweep.go:446), but `build` does not.

**Fix:** Run `build`'s checks on `context.WithoutCancel(ctx)`, and stop the sweep in `fix` when the tree is dirty, as `build` does.

### 9. [F9] `REVIEWERS.md:60` — Legible
correction · Confirmed · 30 min · Legible

**Diagnosis:** Five doc and help lines contradict the code.

**Why:** "dk can hold the whole system in mind", and an agent reading cold must not guess.

**Evidence:**
- REVIEWERS.md:60 says the banner rates a new push; `rating` never writes.
- SPEC R14 (SPEC.md:166) says a refused merge "change[s] nothing", but it rates the head and rewrites the quota and bench files. Its "in sdlc's own repo" is also untrue: freshen runs everywhere.
- skills/wrap/SKILL.md:10 lists escapes "not yet in findings.md", but wrap uses a cursor that any run moves on.
- README.md:81 says "two hooks"; there are three, and `watch` is the one left out.
- main.go:41 guard help omits the PR refusal; `--outcomes` and `--hook` are accepted on subcommands and silently ignored.

**Fix:** Correct each line, and refuse root flags given with a subcommand.

### 10. [F10] `cmd/sdlc/outcomes.go:28` — Fit for purpose
correction · Confirmed · 1.5 hr · Fit

**Diagnosis:** `--outcomes` judges rework on the last 50 merged PRs, all under two days old, so no fix has had time to land. Its start measure also scores Nexts the session cannot take.

**Why:** REVIEWERS.md tells dk to move rating cut-offs by what `--outcomes` shows. Today it shows "reworked within 14 days: 1 of the last 50", against 125 of 361 over 30 days. The start measure scores 13 of about 250 sessions.

**Evidence:** `outcomes.go:28` `"--limit", "50"`; `outcomes.go:429` `const escapeWindow = 14 * 24 * time.Hour`; `outcomes.go:1071` scores any Next with `#PR`.

**Fix:** Measure rework on the last 50 PRs merged at least `escapeWindow` ago, and score only Nexts an agent can take.

### 11. [F11] `cmd/sdlc/outcomes.go:541` — Fit for purpose
recommendation · Confirmed · 45 min · Fit, Efficient, Legible

**Diagnosis:** `--outcomes` still measures handoffs, which no session has written since 10-17. It spawns one `bd comments` per bead with comments: 64 now, about 800 in a year, at 0.4 s each.

**Why:** It is frozen history that grows in cost. Three always-on lines still describe it (AGENTS.md:23, SPEC R24, main.go:44).

**Evidence:** `outcomes.go:541` `bdJSON(ctx, &cs, "comments", b.ID)`; bd.go:28 "sessions once wrote … --outcomes still reads them".

**Fix:** Delete `followed`, `readHandoffs`, `steps`, `cutNext` and their tests, and the clauses in AGENTS.md, R24, README and the help text. The rule edits go to dk.

### 12. [F12] `cmd/sdlc/inflight.go` — Fit for purpose
recommendation · Confirmed · 20 min · Fit, Legible

**Diagnosis:** `sdlc inflight` has no caller: no transcript, skill, hook or rule runs it. It also lists inquiries and pins, which live in mnemd (85a8481d9124).

**Why:** It is 155 lines plus a scenario that dk must hold in mind for nothing.

**Evidence:** `main.go:40` `Inflight Inflight cmd:"" help:"List every open epic under the projects folder, every inquiry and every unticked pin…"`. Zero runs in any transcript, against ship 1510, merge 939 and wrap 922.

**Fix:** Delete the command, inflight.go and its scenario, and move `frontmatter` into main.go.

### 13. [F13] `cmd/sdlc/watch.go:140` — Efficient
recommendation · Confirmed mechanism · 1.5 hr · Efficient, Correct

**Diagnosis:** Every idle session's watch makes 4–5 gh calls for each open PR every 90 s, for up to 8 h.

**Why:** 5 idle sessions on 3 PRs make about 2,700 calls an hour against the 5,000/hr limit the banner, merge and sweep share. Four watches were alive during this review.

**Evidence:** `watch.go:140` `now, err := w.step(ctx, n)`, which leads to `peekPR`: `pr view`, threads GraphQL, compare, rating status.

**Fix:** Make one `gh pr list` with heads, checks and `updatedAt` per tick, and call `peekPR` only for a PR whose fingerprint changed.

### 14. [F14] `cmd/sdlc/publish.go:132` — Correct
correction · Plausible (two agents found it) · 30 min · Correct

**Diagnosis:** freshen's `claude plugin update` writes run under the banner's 15 s timeout, which SIGKILLs them. Two sessions starting together run them side by side, though publish.go:68 admits they conflict.

**Why:** In the worst case a plugin, sdlc included, is left half-installed until the next freshen. Missing evidence: whether claude's own writes are atomic.

**Evidence:** `publish.go:132` `ctx, cancel := context.WithTimeout(ctx, wait)`; `publish.go:68` "one at a time: each writes claude's marketplace list".

**Fix:** Run the writes under `context.WithoutCancel`, and hold a non-blocking flock in `stateDir()/freshen.lock`, as `watchLock` does.

### 15. [F15] `cmd/sdlc/outcomes.go:325` — Changeable
recommendation · Confirmed · 30 min · Changeable, Correct

**Diagnosis:** Three printed formats are parsed back by regexps elsewhere, and no test ties writer to reader.

**Why:** If the wording drifts, medium PRs are silently routed to a Claude review and `--outcomes` counts go quiet. #363's one-word rename touched 7 files by hand.

**Evidence:** `outcomes.go:325` `prePush = regexp.MustCompile(…findings, (\d+) fixed, (\d+) declined)` parses ship.go:628. `reviewLine` (sweep.go:527) parses fresh.go:168 and title.go:87, and `scored` (outcomes.go:152) parses review.go:201.

**Fix:** Keep each format as one constant next to its regexp, and add one test per pair that formats with the writer and parses with the reader.

## Below the cut

These are real but smaller; one line each:
- ship `--closes none` with a new body drops `Closes:` (ship.go:150): no documented path triggers it, and the bead is left in progress. Fix: `withCloses(…, judge)`, 15 min.
- Two branches bumping one plugin merge to the same version, so the second change never installs (ship.go:708). This hits cc-plugins, not sdlc.
- A reopened bead is closed again while its PR stays in the window (pr.go:360).
- `rev-list origin/main..HEAD` fails the whole banner in a repo with no origin (git.go:27).
- The guard misses `gh pr create` from a subdirectory (guard.go:47).
- `prFor` matches a bead id that is a prefix of a longer one (next.go:83).
- `askCold` is a second way to run headless Claude (wrap.go:511).
- `rotation` is read at package load from dk's real state, so tests see his file (review.go:121).
- main.go holds the banner; review.go holds routing; fresh.go holds `sdlc review`.
- Banner bd reads run in series, and `openWork` reads all bead history each start (main.go:334).
- `--outcomes` reads 50 PRs in series (outcomes.go:33).
- The `bin/sdlc` wrapper runs `find` on every guard call for a rebuild that never fires (bin/sdlc:8).
- Unlocked read-modify-write of the `.tsv` state files: it heals itself.

## Receipts

No prior rejection matched. Every agent ran: go-bug-audit pass 1–3, plus Changeable, Legible, Efficient and Fit, and five skeptics on F1–F5 (original numbering). The skeptics dropped F2's typed-constants half, demoted `--closes none` below the cut, and narrowed F3's triggers to a corrupt index.
