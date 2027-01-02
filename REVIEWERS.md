# Reviewers

Which review bots sdlc asks to read our PRs, how each is asked and how its answer arrives, and how sdlc rates a PR. Who reviews a PR is SPEC.md's rule: R16 rates how hard it is, R20 says which reviewers are free, R35 picks one. This file holds the facts those rules use.

Each fact carries the date it was last seen to be true.

## The rules

1. **We start every review.** Each vendor's automatic review is off, and no repo carries a workflow that runs or summons a reviewer. A gap is fixed here, never by turning a vendor's automatic review back on.
2. **One reviewer per PR.** A push after the review is not reviewed again.
3. **A PR that changes only markdown gets no bot.** A PR that mixes markdown with code is reviewed like any code PR.
4. **A bot leaves findings, or nothing.** No "skipped" notices, no quota notices, no status that says a review did not happen. A summary stays only if it proves its worth.
5. **No bot's check is a required status.** A PR may rightly get no bot review when every reviewer is out of quota.

## The table

| Reviewer | Ask it with | Paid by | Limit | Usage page | Sees | Turn |
|---|---|---|---|---|---|---|
| cubic | `gh pr comment <n> --body "@cubic-dev-ai review this PR"` | Team, one seat, $40/mo | 40,000 reviewed lines a month, so it is asked only on a PR over 1,147 lines of code | https://www.cubic.dev/settings/billing | the repos of the GitHub accounts it is installed on, which its rotation line names (2026-12-27) | 1 |
| copilot | `gh pr edit <n> --add-reviewer @copilot` | Copilot Pro, $10/mo | 1,500 premium requests a month, resetting on the 1st (2026-10-12) | https://github.com/settings/copilot/features | every repo | 2 |
| claude | not asked: `bin/sdlc ship` runs it before the push as the pre-push review, and `sdlc review --pr <n>` as the Claude review, where SPEC.md R35 routes a PR to it | dk's Claude Code subscription | a seven-day window, shared with every Claude Code session | https://claude.ai/settings/usage | every repo | - |

The bots take turns: Turn is a bot's place in the rotation, and a bot with none is not in it. No bot ranks above another. Which PRs get a bot is SPEC.md R35; PR n takes the bot at n mod the count of those that qualify, counting from 0 in Turn order.

The rotation is `~/.local/state/sdlc/rotation`: a bot a line, in turn order: its name (cubic or copilot), then the GitHub owners it serves, if any, parted by spaces, as `cubic octocat`. A line covers the PRs in the repos of the owners it names, in any letter case, or of every owner when it names none; sdlc asks the bot on no other PR and does not wait for it there, so name the owners of a bot that is not installed everywhere. A bot's second line is skipped. The file is read as each sdlc call starts, so dk turns a bot on or off with no build; read it to see who is in. A line that names no bot is skipped. With no bot named, sdlc asks no bot and the Claude review stands in for every PR that gets a review. sdlc still reads the bots' past reviews and limit notices.

sdlc writes `~/.local/state/sdlc/benched.tsv`; no one edits it by hand. Each line is a reviewer's name, a tab, the day it resumes and, after another tab, why: the first line of its limit notice. When the sweep or `bin/sdlc merge` reads a PR, a bot's own comment or review there that is its limit notice (Limit notice in the next table) benches it until the day the notice names; a notice that names none benches copilot until the 1st of next month, and any other bot for 7 days. A later bench replaces the bot's line but never shortens it. A bot passed over for silence (below) is not benched; nothing is written. `bin/sdlc ship` asks the PR's bot as soon as it opens and rates the PR, so a PR dk merges on GitHub has been asked. Check who is benched: `bat ~/.local/state/sdlc/benched.tsv`.

The pre-push review is Claude's read through dispatch, `consult.sh --job pre-push --agent claude`, which can stop a push; on a medium diff, so can the second read below. The read in a scratch copy stays on `claude -p`, since dispatch's reads are read-only.

On a medium diff, `sdlc ship` also has a second reader read the branch once, and again after a rebase or a failed read, through dispatch's `consult.sh --job pre-push` with no agent named, so dispatch gives it to the next agent on the job's roster (`agents:` in its `presets/pre-push.md`). Its findings join the pre-push review's, labelled with the model its run's `meta.json` names, and its P1s and P2s stop the push like Claude's. The section gives it a line under that model, priced at its run's `cost_usd` or else an estimated $0.50 for each read that printed anything, finished or not, which `--outcomes` reads back as that model's reviewer line. A consult that is absent or fails is one line in the section, and the next ship tries again. Its log is `review/<branch>.second`.

## The pre-push review's proof tests

SPEC.md R26 says when the pre-push review reads a scratch copy of the branch and when it gets the read-only read. The scratch copy is a locked worktree of the branch's head that the review removes when done; there it may write a test and run it with `go test`, or, in a repo whose AGENTS.md states its tests, with the command listed for the test's file. The section's line for these reads is `opus+test, …, N with a failing test`, and `bin/sdlc --outcomes` gives it its own line, `pre-push+test`, beside `pre-push`. A branch whose reads switch between the two modes has a section line for each, with each mode's cost and findings from its own reads; a finding both read counts in each. The trial ended in its favour (sdlc-rypz.6, 2026-11-03): on 14 PRs, $1.50 per addressed finding against the read-only read's $2.84, with 18 of 25 findings addressed and 18 with a failing test.

## Each bot: what it leaves

| Reviewer | Arrives as | Limit notice | Done when |
|---|---|---|---|
| cubic | a review from `cubic-dev-ai[bot]` | a comment or review whose body matches `cubic can.t start this review because (you.ve\|your workspace has) reached (its\|your) .*review limit`; the date after its `resume on` is the day it is unbenched | its review. Its check run `cubic · AI code reviewer` also completes when it did not review: "not started after branch rewrite", "not needed for merge commit". Each "AI review completed" seen came with a review: mnemd PRs 240 to 320, 2026-10-13 |
| copilot | a review from `copilot-pull-request-reviewer[bot]`; gh gives the login without `[bot]`. A refusal is a review whose body matches `Copilot was unable to review this pull request because .* quota` or `Copilot (encountered an error\|was unable to review)`, and is not a review | a refusal whose body matches `Copilot was unable to review this pull request because .* quota` | its review event |

## Rating

`rate` in `cmd/sdlc/rating.go` gives each PR a rating from this table (SPEC.md R16), from the lines of code it changes. No path rates higher: a PR that touches the gate, hooks, settings or the module map is rated by its lines like any other, since almost every fix touches one and holding them for dk only delayed work. The first row that matches wins. The rating and its reason go on the PR's head commit as the status `sdlc/review` (`gh pr checks <n>`). A new push is rated again by `bin/sdlc ship`, or by the first of the banner, merge and the sweep to read the PR.

| The change | Rating |
|---|---|
| edits `SPEC.md` or `AGENTS.md`, a rule or not | by the rows below, and a rule changed is named in the reason: dk reads it after the merge, in his review queue |
| deletes test lines, or changes over 100 lines of code (markdown and tests are not counted) | medium |
| changes under 25 lines of code | none |
| changes 25 to 100 lines of code | low |

The reason names the lines of code a PR changes, and whether it deletes test lines. Over PRs #331-#390, lines predicted pre-push findings and rework (Spearman +0.45 and +0.23). Under 25 lines, 0 of 27 PRs were reworked; 25 to 100, 3 of 16, and bots added 0.21 findings a PR; over 100, 3 of 9, and bots added 1.1. The cut-offs are `small` and `large` in `rating.go`; move them as `bin/sdlc --outcomes` shows what holds.

## Facts the routing rests on

- Medium gets a bot not benched because a non-Anthropic model exposes defects Claude misses; cubic is asked only on a PR over 1,147 lines of code (`cubicOver` in `rating.go`), so it reviews the largest PRs and its 40,000 reviewed lines last the month. Over 300, the cut-off before, it ran out in both of the periods to 2026-12-08. From 2026-10-09 to 2026-12-08, cubic reviewed 126 PRs in the 27.4 days it was not benched, and its meter counted 1.33 reviewed lines for each line of code (40,061 lines for PRs with 30,105 lines of code). Over 300, 72 PRs changed 52,815 lines of code: about 77,000 reviewed lines a month. Over 1,147, the lowest cut-off that leaves a fifth to spare, 9 PRs changed 21,655: about 31,500 a month, against 32,000; over 1,146, a tenth PR takes it to 33,200. Before that, over the last 50 merged PRs, the 10 over 300 code lines had 3 reworked against 2 of the 28 smaller medium PRs; with every bot benched, or none that fits, medium takes the pre-push review when `sdlc ship` ran one, else a Claude review. Low gets the pre-push review alone. R35 has the exceptions: no bot free, no code changed, a PR opened by hand.
- The Claude review runs on the model the rating names (haiku at low, opus at medium): a fresh claude reads the PR's diff and posts its findings as one review from dk's login whose first line is `Review: claude/<model>`; a reply from dk's login answers a finding.
- The banner's next step names the command that asks the bot: a PR comment, or for copilot a review request, so copilot's ask is read from the PR's review requests, not its comments.
- A review is a review object from the bot's login that is not a refusal (copilot's refusal wordings are in the table above). The engine reads no other bot prose. A bot that answers with any other comment has not reviewed. A bot silent 20 minutes after an ask is passed over on that PR (R35) whatever it said, so a new wording is not waited on (#507 waited 15h on a review sdlc misread; #339 waited on a bot run that hung, so the wait is 20 minutes). When GitHub accepts copilot's review request and does not show it, the 20 minutes run from sdlc's own ask, kept in `~/.local/state/sdlc/asks.tsv`, and the sweep's line says GitHub dropped the request (lifund/data-warehouse #652).
