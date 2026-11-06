# Reviewers

Which review bots sdlc asks to read our PRs, how each is asked and how its answer arrives, and how sdlc rates a PR. Who reviews a PR is SPEC.md's rule: R16 rates how hard it is, R20 says which reviewers are free, R35 picks one. This file holds the facts those rules use. The bots as dk's accounts (plans, where each one's own trigger is switched off, noise seen and traps) are in nug c43f7ef9ca4e, which holds for every repo.

Each fact carries the date it was last seen to be true. Before relying on one, run the command under Quota check.

## The rules

1. **We start every review.** Each vendor's automatic review is off, and no repo carries a workflow that runs or summons a reviewer. A gap is fixed here, never by turning a vendor's automatic review back on. (dk, 2026-09-17: the decision "PR reviewers are summoned one per PR from one control file", nug 8cfca0af10bc.)
2. **One reviewer per PR.** A push after the review is not reviewed again.
3. **A PR that changes only markdown gets no bot.** A PR that mixes markdown with code is reviewed like any code PR. (dk, 2026-09-28 and 09-29, nug 5566b5dab66f.)
4. **A bot leaves findings, or nothing.** No "skipped" notices, no quota notices, no status that says a review did not happen. A summary stays only if it proves its worth. (dk, 2026-10-01.)
5. **No bot's check is a required status.** A PR may rightly get no bot review when every reviewer is out of quota.

## The table

| Reviewer | Ask it with | Paid by | Limit | Quota check | Usage page | Sees | Turn |
|---|---|---|---|---|---|---|---|
| cubic | `gh pr comment <n> --body "@cubic-dev-ai review this PR"` | Team, one seat, $40/mo | 40,000 reviewed lines a month | `get_subscription` on cubic's MCP server, `https://www.cubic.dev/api/mcp`: `reviewUsage` used, limit and `resetsAt` | https://www.cubic.dev/settings/billing | every repo | 1 |
| copilot | `gh pr edit <n> --add-reviewer @copilot` | Copilot Pro, $10/mo | 1,500 premium requests a month, resetting on the 1st (2026-10-12) | `gh api /copilot_internal/user` (undocumented): `quota_snapshots.premium_interactions.remaining` | https://github.com/settings/copilot/features | every repo | 2 |
| claude | not asked: `bin/sdlc ship` runs it before the push on every PR it opens, which at low, and at medium with every bot benched, is the PR's review; `sdlc review --pr <n>` runs it at low and medium on a PR opened by hand, and at high when every bot in the rotation is benched (SPEC.md R35) | dk's Claude Code subscription | a seven-day window, shared with every Claude Code session | the last `rate_limit_event` in the newest log a headless claude wrote, under `~/.local/state/sdlc/review/` or `sweep/`: `unifiedWindows.seven_day.utilization` and `resetsAt`, the window the statusline shows. Nothing is called: Claude Code keeps no usage file | https://claude.ai/settings/usage | every repo | - |

The bots take turns: Turn is a bot's place in the rotation, and a bot with none is not in it. No bot ranks above another. Which PRs get a bot is SPEC.md R35; PR n takes the bot at n mod the count of those that qualify, counting from 0 in Turn order.

The rotation is `~/.local/state/sdlc/rotation`: a bot's name a line (cubic or copilot), in turn order, read as each sdlc call starts, so dk turns a bot on or off with no build; read it to see who is in. A line that names no bot is skipped. With no bot named, sdlc asks no bot, the Claude review stands in for every PR that gets a review, and the banner notes no bot's quota check. sdlc still reads the bots' past reviews and limit notices.

sdlc writes `~/.local/state/sdlc/benched.tsv`; no one edits it by hand. Each line is a reviewer's name, a tab, the day it resumes (or, for a silence, the local time, `2026-10-25 22:44`) and, after another tab, why: the first line of its limit notice; then, after a last tab, its kind: `limit` (a limit notice), `silent` (a silence), `quota` or `unpaid` (a quota check). What sdlc does with a bench turns on its kind; why is only shown. A line written before the kind column reads by its why. When the sweep or `bin/sdlc merge` reads a PR, a bot's own comment or review there that is its limit notice (Limit notice in the next table) benches it until the day the notice names; a notice that names none benches copilot until the 1st of next month, and any other bot for 7 days. A later bench replaces the bot's line but never shortens it. A bot asked to review a PR and silent there for 20 minutes is benched for four hours more, counted from the ask, with the PR as why, so sdlc holds one record of whether each bot works and routes every PR on it. `bin/sdlc ship` asks the PR's bot as soon as it opens and rates the PR, so a PR dk merges on GitHub has been asked. Before ship, the sweep or `bin/sdlc merge` asks a bot, it also reads cubic's and Copilot's usage from each vendor (`cmd/sdlc/quota.go`; cubic's with dk's personal key, `keyring set sdlc cubic`, made at cubic.dev, Settings, API, CLI & MCP), and claude's from its last log, and records what each said in `~/.local/state/sdlc/quota.tsv`: a line each of its name, usable, benched or unknown, the day a bench ends, why, when it was read, the share of its quota used, when that resets (the time, in RFC 3339, when the vendor gives one, else the day) its usage page (the Usage page column; glance links each name to it) and the length in seconds of the window that share and reset describe (a month for cubic and copilot, a week for claude; empty when unknown); a bot out of quota is benched until its reset day, a check that finds it usable again lifts that bench the same hour (a silence bench stays), and unknown benches no one. A check that fails keeps the bot's last share, reset and window in its line until that reset passes. The banner reads no vendor. The session's context, not the banner dk sees, says when a bot is benched or its quota check is unknown, on every session start while it holds. Check who is benched: `bat ~/.local/state/sdlc/benched.tsv`.

The pre-push review is `claude -p`, which can stop a push; on a medium or high diff, so can Gemini's read below. On a diff of 25 code lines or more, `sdlc ship` also runs the simplify read on haiku, behind it; its log is `review/<branch>.simplify-haiku.log`.

On a medium or high diff, `sdlc ship` also has Gemini read the branch once, and again after a rebase or a failed read, through dispatch's `consult.sh --job pre-push --agent gemini` (sdlc-hfol, a trial of 30 days or 20 PRs). Its findings join the pre-push review's, labelled gemini, and its P1s and P2s stop the push like Claude's. The section gives it its own line, priced at an estimated $0.50 for each read that printed anything, finished or not, which `--outcomes` reads back as the gemini reviewer. A consult that is absent or fails (no dispatch plugin, no `OPENROUTER_API_KEY`) is one line in the section, and the next ship tries again. Its log is `review/<branch>.gemini`.

## The pre-push review's proof tests

SPEC.md R26: on a medium or high diff in a Go repo, `sdlc ship`'s pre-push review reads a scratch copy of the branch, a locked worktree of its head that it then removes. There it may write a test for a suspected P1 or P2 and run it with `go test`; a passing test drops the finding, and a failing one goes in the finding. A scratch copy that cannot be made, or a diff that changes over 500 test lines, which that read cannot finish in its limit, gives the read-only read, and the section says why. So does a later read whose change since the last rates below medium, unless an open earlier finding has a failing test to run again (R40). The section's line for these reads is `opus+test, …, N with a failing test`, and `bin/sdlc --outcomes` gives it its own line, `pre-push+test`, beside `pre-push`. A branch whose reads switch between the two modes has a section line for each, with each mode's cost and findings from its own reads; a finding both read counts in each. The trial ended in its favour (sdlc-rypz.6, 2026-11-03): on 14 PRs, $1.50 per addressed finding against the read-only read's $2.84, with 18 of 25 findings addressed and 18 with a failing test.

## Each bot: what it leaves

| Reviewer | Arrives as | Limit notice | Done when |
|---|---|---|---|
| cubic | a review from `cubic-dev-ai[bot]` | a comment or review whose body matches `cubic can.t start this review because (you.ve\|your workspace has) reached (its\|your) .*review limit`; the date after its `resume on` is the day it is unbenched | its review. Its check run `cubic · AI code reviewer` also completes when it did not review: "not started after branch rewrite", "not needed for merge commit". Each "AI review completed" seen came with a review: mnemd PRs 240 to 320, 2026-10-13 |
| copilot | a review from `copilot-pull-request-reviewer[bot]`; gh gives the login without `[bot]`. A refusal is a review whose body matches `Copilot was unable to review this pull request because .* quota` or `Copilot (encountered an error\|was unable to review)`, and is not a review | a refusal whose body matches `Copilot was unable to review this pull request because .* quota` | its review event |

## Rating

`rate` in `cmd/sdlc/rating.go` gives each PR a rating from this table (SPEC.md R16), from what it touches and the lines of code it changes. The first row that matches wins. The rating and its reason go on the PR's head commit as the status `sdlc/review` (`gh pr checks <n>`). A new push is rated again by `bin/sdlc ship`, or by the first of the banner, merge and the sweep to read the PR.

| The change | Rating |
|---|---|
| touches `CLAUDE.md`, `.claude/`, `hooks/`, `bin/sdlc`, the `Makefile`, the lint config, `.github/` or `docs/module-map.yaml` (not a diff that only adds entries with `mayImport: []`) | high |
| edits `SPEC.md` or `AGENTS.md`, a rule or not | by the rows below, and a rule changed is named in the reason: dk reads it after the merge, in the banner (dk, 2026-10-27, nug ba577394cffc: all 9 of the last 40 PRs rated high were high only for a rule line, none reworked) |
| deletes test lines, or changes over 100 lines of code (markdown and tests are not counted) | medium |
| changes under 25 lines of code | none |
| changes 25 to 100 lines of code | low |

snipe's risk score (`snipe risk`) is in the reason, and `bin/sdlc --outcomes` records it, but no row reads it. Over PRs #331-#390, lines predicted pre-push findings and rework better than the score (Spearman +0.45 and +0.23 against +0.33 and +0.20), and no PR scored 0.50. Under 25 lines, 0 of 27 PRs were reworked; 25 to 100, 3 of 16, and bots added 0.21 findings a PR; over 100, 3 of 9, and bots added 1.1 (dk, 2026-10-27). The cut-offs are `small` and `large` in `rating.go`; move them as `bin/sdlc --outcomes` shows what holds.

## Facts the routing rests on

- High gets a bot because rework comes there: 2 of the last 50 PRs reworked, both high (dk, 2026-10-22). Medium gets a bot not benched because a non-Anthropic model exposes defects Claude misses (dk, 2026-11-05); with every bot benched, medium takes the pre-push review when `sdlc ship` ran one, else a Claude review. Low gets the pre-push review alone (dk, 2026-10-24). R35 has the exceptions: no bot free, no code changed, a PR opened by hand.
- The Claude review runs on the model the rating names (haiku at low, opus at medium and high): a fresh claude reads the PR's diff and posts its findings as one review from dk's login whose first line is `Review: claude/<model>`; a reply from dk's login answers a finding. Its seven-day share is read from its last log into `quota.tsv`; a spent week benches it there, but it still stands in when every bot is benched, and its review then fails and says so. At `sdlc ship` a benched Claude is not run.
- The banner's next step names the command that asks the bot: a PR comment, or for copilot a review request, so copilot's ask is read from the PR's review requests, not its comments.
- A review is a review object from the bot's login that is not a refusal (copilot's refusal wordings are in the table above). The engine reads no other bot prose. A bot that answers with any other comment has not reviewed. A bot silent 20 minutes after an ask is benched (R20) whatever it said, and the banner quotes what it said, so a new wording is seen the same day, not waited on (dk, 2026-10-17: #507 waited 15h on a review sdlc misread; dk, 2026-10-25: #339 waited on a bot run that hung, so the wait is 20 minutes and the bench four hours).
- snipe gives no score when it cannot measure: no changed Go files, a stale or missing index, the branch not fetched, or snipe not installed. The reason then says so; the rating is by lines all the same.
