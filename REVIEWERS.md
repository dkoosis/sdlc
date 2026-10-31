# Reviewers

Which review bots can post on our PRs, what each costs, how each is asked, and where each one's own trigger is switched off. Who reviews a PR is SPEC.md's rule: R16 rates how hard it is, R20 says which reviewers are free, R35 picks one. This file holds the facts those rules use: the rating table, and each bot's cost, limits, switches and traps.

Facts here were carried from sdlc-old on 2026-10-01 (`plugins/sdlc/references/guide-pr-review.md` and `reviewers.tsv`). Each carries the date it was last seen to be true. Before relying on one, run the command under Check.

## The rules

1. **We start every review.** Each vendor's automatic review is off, and no repo carries a workflow that runs or summons a reviewer. A gap is fixed here, never by turning a vendor's automatic review back on. (dk, 2026-09-17: the decisions "PR reviewers are summoned one per PR from one control file" and "codex-review.yml is removed from every repo", nugs 8cfca0af10bc and 8ae6ea99c57a.)
2. **One reviewer per PR.** A push after the review is not reviewed again.
3. **A PR that changes only markdown gets no bot.** A PR that mixes markdown with code is reviewed like any code PR. (dk, 2026-09-28 and 09-29, nug 5566b5dab66f.)
4. **A bot leaves findings, or nothing.** No "skipped" notices, no quota notices, no status that says a review did not happen. A summary stays only if it proves its worth. (dk, 2026-10-01.)
5. **No bot's check is a required status.** A PR may rightly get no bot review when every reviewer is out of quota.

## The table

| Reviewer | Ask it with | Paid by | Limit | Quota check | Usage page | Sees | Turn |
|---|---|---|---|---|---|---|---|
| cubic | `gh pr comment <n> --body "@cubic-dev-ai review this PR"` | Team, one seat, $40/mo | 40,000 reviewed lines a month | `get_subscription` on cubic's MCP server, `https://www.cubic.dev/api/mcp`: `reviewUsage` used, limit and `resetsAt` | https://www.cubic.dev/settings/billing | every repo | 1 |
| codex | `gh pr comment <n> --body "@codex review"` | ChatGPT Plus, $20/mo | a shared weekly quota | the codex CLI's usage endpoint, `https://chatgpt.com/backend-api/wham/usage` (undocumented), with the token in `~/.codex/auth.json`: `rate_limit.limit_reached`, and the `used_percent` and `reset_at` of the window furthest over pace | https://chatgpt.com/codex/settings/usage | every repo | 2 |
| copilot | `gh pr edit <n> --add-reviewer @copilot` | Copilot Pro, $10/mo | 1,500 premium requests a month, resetting on the 1st (2026-10-12) | `gh api /copilot_internal/user` (undocumented): `quota_snapshots.premium_interactions.remaining` | https://github.com/settings/copilot/features | every repo | 3 |
| claude | not asked: `bin/sdlc ship` runs it before the push on every PR it opens, which at low, and at medium with no bot under pace, is the PR's review; `sdlc review --pr <n>` runs it at low and medium on a PR opened by hand, and at high when every bot in the rotation is benched (SPEC.md R35) | dk's Claude Code subscription | a seven-day window, shared with every Claude Code session | the last `rate_limit_event` in the newest log a headless claude wrote, under `~/.local/state/sdlc/review/` or `sweep/`: `unifiedWindows.seven_day.utilization` and `resetsAt`, the window the statusline shows. Nothing is called: Claude Code keeps no usage file | https://claude.ai/settings/usage | every repo | - |
| surmado (not wired) | `gh pr comment <n> --body /rerun-review` | Standard, $15/mo | 100 reviews a month; each push or rerun is one more | none | - | cc-plugins, ferret, memorybench, mnemd, orca, sdlc-old, snipe | - |
| CodeRabbit | not used | free on public repos | rate-limits private repos | none | - | installed, never asked | - |

The bots take turns: Turn is a bot's place in the rotation, and a bot with none is not in it. No bot ranks above another. Which PRs get a bot is SPEC.md R35; PR n takes the bot at n mod the count of those that qualify, counting from 0 in Turn order. Through 2026-09-25 cubic had answered 126 PRs with 212 inline findings and no refusals. sdlc is a private repo, and surmado has never reviewed in it.

The rotation is `~/.local/state/sdlc/rotation`: a bot's name a line (cubic, codex, copilot), in turn order, read as each sdlc call starts, so dk turns a bot on or off with no build. A line that names no bot is skipped. It was empty from 2026-10-21, when the bots seemed to give no value; measured on each bot's own last 20 reviews they did (nug 820b3d9a46e8), so from 2026-10-22 it names all three again (dk). From 2026-10-27 it names cubic and copilot: on its last 20 PRs codex gave 2 addressed findings, against cubic's 12 on 5 and copilot's 9 on 7, so dk dropped it (`bin/sdlc --outcomes`). With no bot named, sdlc asks no bot, the Claude review stands in for every PR that gets a review, and the banner notes no bot's quota check. sdlc still reads the bots' past reviews and limit notices.

sdlc writes `~/.local/state/sdlc/benched.tsv`; no one edits it by hand. Each line is a reviewer's name, a tab, the day it resumes (or, for a silence, the local time, `2026-10-25 22:44`) and, after another tab, why: the first line of its limit notice; then, after a last tab, its kind: `limit` (a limit notice), `silent`, `quota` or `unpaid` (a quota check). What sdlc does with a bench turns on its kind; why is only shown. A line written before the kind column reads by its why. When the sweep or `bin/sdlc merge` reads a PR, a bot's own comment or review there that is its limit notice (Limit notice in the next table) benches it until the day the notice names; a notice that names none benches codex for 7 days, copilot until the 1st of next month, and any other bot for 7 days. A later bench replaces the bot's line but never shortens it. A bot asked to review a PR and silent there for 20 minutes is benched for four hours more, counted from the ask, with the PR as why, so sdlc holds one record of whether each bot works and routes every PR on it. `bin/sdlc ship` asks the PR's bot as soon as it opens and rates the PR, so a PR dk merges on GitHub has been asked. Before ship, the sweep or `bin/sdlc merge` asks a bot, it also reads cubic's, codex's and Copilot's usage from each vendor (`cmd/sdlc/quota.go`; cubic's with dk's personal key, `keyring set sdlc cubic`, made at cubic.dev, Settings, API, CLI & MCP), and claude's from its last log, and records what each said in `~/.local/state/sdlc/quota.tsv`: a line each of its name, usable, benched or unknown, the day a bench ends, why, when it was read, the share of its quota used, when that resets (the time, in RFC 3339, when the vendor gives one, else the day) its usage page (the Usage page column; glance links each name to it) and the length in seconds of the window that share and reset describe (a month for cubic and copilot, a week for claude, codex's own; empty when unknown); a bot out of quota is benched until its reset day, a check that finds it usable again lifts that bench the same hour (a silence bench stays), and unknown benches no one. A check that fails keeps the bot's last share, reset and window in its line until that reset passes. The banner reads no vendor. It says once when a bot is benched, or its quota check is unknown, and not again for the same why; `~/.local/state/sdlc/seen.tsv` keeps the whys it has shown. Check who is benched: `bat ~/.local/state/sdlc/benched.tsv`.

`~/.local/state/sdlc/candidates.tsv` lists outside models dk wants to try on easy tasks, display only: glance draws it. A line each, tab-separated: name, harness (`pi` or `agy`), model (`provider/model` for pi, the id for agy), state, why. State is `usable` when the harness is installed and its probe (`pi --list-models`, `agy models`) lists the model, `missing` when the harness or model is absent, `unknown` when the probe fails or times out; why names what was absent or failed. The quota check writes it with the vendor reads. A candidate is never routed, benched, rated or given a turn, and the pre-push review stays `claude -p` (R35 unchanged); agy and codex are not pre-push reviewers. The list is fixed in `cmd/sdlc/quota.go`.

## Each bot: what it leaves, and its switch

| Reviewer | Arrives as | Limit notice | Done when | Where its own trigger is switched off | State when last seen |
|---|---|---|---|---|---|
| cubic | a review from `cubic-dev-ai[bot]` | a comment or review whose body matches `cubic can.t start this review because (you.ve\|your workspace has) reached (its\|your) .*review limit`; the date after its `resume on` is the day it is unbenched | its review. Its check run `cubic · AI code reviewer` also completes when it did not review: "not started after branch rewrite", "not needed for merge commit". Each "AI review completed" seen came with a review: mnemd PRs 240 to 320, 2026-10-13 | cubic's dashboard, per repo (a `cubic.yaml` needs `version: 1`, and its `reviews.enabled` may also block a summoned review, so sdlc has none) | automatic review off, 2026-09-17 |
| codex | comments from `chatgpt-codex-connector[bot]` | a comment whose body matches `reached your Codex usage limits\|Codex usage limit reached` | its comment | chatgpt.com/codex/settings/code-review: one personal "Auto review" switch; a repo follows it or overrides it to on. No API | personal switch off, every repo on "follow", 2026-09-17 |
| copilot | a review from `copilot-pull-request-reviewer[bot]`; gh gives the login without `[bot]`. A refusal is a review whose body matches `Copilot was unable to review this pull request because .* quota` or `Copilot (encountered an error\|was unable to review)`, and is not a review | a refusal whose body matches `Copilot was unable to review this pull request because .* quota` | its review event | a repo ruleset named `copilot-review`; `gh api repos/dkoosis/<repo>/rulesets` lists it | account setting off, 16 rulesets deleted, 2026-09-17 |
| surmado | a comment from `surmado-code-review[bot]` | not read | its comment | `surmado-code-review.yml` in the private `dkoosis/.github` repo, `auto_review_on_open: false`, for every repo. A repo's own copy overrides it: keep none | off for every repo, 2026-09-21 |
| CodeRabbit | a review from `coderabbitai[bot]`, and a commit status | not read | - | github.com/apps/coderabbitai, Configure, repo list; `dkoosis/coderabbit` holds the one `.coderabbit.yaml` | automatic review off, 2026-09-17 |

## Noise seen, and its cure

| Seen | On | Cure | Done |
|---|---|---|---|
| CodeRabbit sets a commit status, "Review skipped: automatic reviews are disabled", on every PR | sdlc PRs 30, 31, 32, 2026-10-01 | One `.coderabbit.yaml` for every repo, in the private repo `dkoosis/coderabbit`, with `reviews.commit_status: false` and `reviews.review_status: false`. It also needs `reviews.auto_review.enabled: false`: the file replaces the dashboard's settings, and without that key CodeRabbit reviewed every PR. A repo needs no file of its own. Do not take a repo off CodeRabbit's list | every repo: yes, checked 2026-10-04 on upcheck PR 7, which has no file, and on the PR that removed sdlc's own; no automatic review, checked 2026-10-05 on mnemd PRs 360, 364 and 367 |
| cubic adds a check run, "Automatic AI review not started after branch rewrite", after a force-push | sdlc PR 32, 2026-10-01 | Not known. Do not take the repo off cubic's list: a summon in a repo the app cannot see gets no reply and no error | no |
| Out-of-quota notices: 56 of 122 bot comments on the last 12 PRs of five repos | 2026-09-17 | Rule 1, and benching a reviewer that says it is out of quota | yes |

## Traps

- A refusal arrives the same way a review does (codex: a comment; copilot: a review event). Read the body, not the event type.
- A bot's inline findings are not in `gh pr view`. Read `gh api repos/dkoosis/<repo>/pulls/<n>/comments`.
- On a private repo, CodeRabbit's reply is billing text around no findings.
- A repo that still has `codex-review.yml` answers a codex summon twice, once on the OpenAI API bill. The file is a defect wherever it is found.
- A workflow named `pr-review.yml` that calls cc-plugins' `bot-review.yml` runs no bot. It is commit lint and preflight; leave it.

## Rating

`rate` in `cmd/sdlc/review.go` gives each PR a rating from this table (SPEC.md R16), from what it touches and the lines of code it changes. The first row that matches wins. The rating and its reason go on the PR's head commit as the status `sdlc/review` (`gh pr checks <n>`). A new push is rated again by `bin/sdlc ship`, or by the first of the banner, merge and the sweep to read the PR.

| The change | Rating |
|---|---|
| touches `CLAUDE.md`, `.claude/`, `hooks/`, `bin/sdlc`, the `Makefile`, the lint config, `.github/` or `docs/module-map.yaml` (not a diff that only adds entries with `mayImport: []`) | high |
| edits `SPEC.md` or `AGENTS.md`, a rule or not | by the rows below, and a rule changed is named in the reason: dk reads it after the merge, in the banner (dk, 2026-10-27, nug ba577394cffc: all 9 of the last 40 PRs rated high were high only for a rule line, none reworked) |
| deletes test lines, or changes over 100 lines of code (markdown and tests are not counted) | medium |
| changes under 25 lines of code | none |
| changes 25 to 100 lines of code | low |

snipe's risk score (`snipe risk`) is in the reason, and `bin/sdlc --outcomes` records it, but no row reads it. Over PRs #331-#390, lines predicted pre-push findings and rework better than the score (Spearman +0.45 and +0.23 against +0.33 and +0.20), and no PR scored 0.50. Under 25 lines, 0 of 27 PRs were reworked; 25 to 100, 3 of 16, and bots added 0.21 findings a PR; over 100, 3 of 9, and bots added 1.1 (dk, 2026-10-27). The cut-offs are `small` and `large` in `review.go`; move them as `bin/sdlc --outcomes` shows what holds.

## Facts the routing rests on

- High gets a bot because rework comes there: 2 of the last 50 PRs reworked, both high (dk, 2026-10-22). Medium gets a bot under pace because prepaid quota unused is review lost (dk, 2026-10-25). Low gets the pre-push review alone (dk, 2026-10-24). R35 has the exceptions: no bot free, no code changed, a PR opened by hand.
- Under pace: codex's window starts at its first use, so a codex with nothing used is under pace.
- The Claude review runs on the model the rating names (haiku at low, opus at medium and high): a fresh claude reads the PR's diff and posts its findings as one review from dk's login whose first line is `Review: claude/<model>`; a reply from dk's login answers a finding. Its seven-day share is read from its last log into `quota.tsv`; a spent week benches it there, but it still stands in when every bot is benched, and its review then fails and says so.
- The banner's next step names the command that asks the bot: a PR comment, or for copilot a review request, so copilot's ask is read from the PR's review requests, not its comments.
- A review is a review object from the bot's login that is not a refusal (copilot's refusal wordings are in the table above), or codex's comment that it found nothing, which starts `Codex Review:`. The engine reads no other bot prose. A bot that answers with any other comment has not reviewed. A bot silent 20 minutes after an ask is benched (R20) whatever it said, and the banner quotes what it said, so a new wording is seen the same day, not waited on (dk, 2026-10-17: #507 waited 15h on a review sdlc misread; dk, 2026-10-25: #339 waited on a codex run that hung, so the wait is 20 minutes and the bench four hours).
- snipe gives no score when it cannot measure: no changed Go files, a stale or missing index, the branch not fetched, or snipe not installed. The reason then says so; the rating is by lines all the same.
- surmado is not wired: the engine never asks it (dk, 2026-10-13).
