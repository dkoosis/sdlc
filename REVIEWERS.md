# Reviewers

Which review bots can post on our PRs, what each costs, how each is asked, and where each one's own trigger is switched off. This is the one place that is edited. The engine's routing rule is `route` in `cmd/sdlc/review.go` (see Routing).

Facts here were carried from sdlc-old on 2026-10-01 (`plugins/sdlc/references/guide-pr-review.md` and `reviewers.tsv`). Each carries the date it was last seen to be true. Before relying on one, run the command under Check.

## The rules

1. **We start every review.** Each vendor's automatic review is off, and no repo carries a workflow that runs or summons a reviewer. A gap is fixed here, never by turning a vendor's automatic review back on. (dk, 2026-09-17: the decisions "PR reviewers are summoned one per PR from one control file" and "codex-review.yml is removed from every repo", nugs 8cfca0af10bc and 8ae6ea99c57a.)
2. **One reviewer per PR.** A push after the review is not reviewed again.
3. **A PR that changes only markdown or config gets no bot.** A PR that mixes them with code is reviewed like any code PR. (dk, 2026-09-28 and 09-29, nug 5566b5dab66f.)
4. **A bot leaves findings, or nothing.** No "skipped" notices, no quota notices, no status that says a review did not happen. A summary stays only if it proves its worth. (dk, 2026-10-01.)
5. **No bot's check is a required status.** A PR may rightly get no bot review when every reviewer is out of quota.
6. **A reviewer with budget is used.** Every PR that changes code, in any repo, is asked of the best-ranked reviewer that is not benched. When none has budget, no one is asked and nothing waits. (dk, 2026-10-01.)

## The table

| Reviewer | Ask it with | Paid by | Limit | Sees | Rank | sdlc asks it |
|---|---|---|---|---|---|---|
| cubic | `gh pr comment <n> --body "@cubic-dev-ai review this PR"` | Team, one seat, $40/mo | 40,000 reviewed lines a month | every repo | 1 | yes |
| codex | `gh pr comment <n> --body "@codex review"` | ChatGPT Plus, $20/mo | a shared weekly quota | every repo | 2 | yes |
| copilot | `gh pr edit <n> --add-reviewer @copilot` | Copilot Pro, $10/mo | 300 premium requests a month, 13 per review: about 23 reviews | every repo | 3 | no |
| surmado | `gh pr comment <n> --body /rerun-review` | Standard, $15/mo | 100 reviews a month; each push or rerun is one more | cc-plugins, ferret, memorybench, mnemd, orca, sdlc-old, snipe | 4 | no; out of reviews until 2026-12-31 |
| CodeRabbit | not used | free on public repos | rate-limits private repos | installed, never asked | - | no |

Rank 1 is best. The ranks were seeded from a measurement on 2026-09-17: cubic never refused and posted the least filler. Through 2026-09-25 cubic had answered 126 PRs with 212 inline findings and no refusals. sdlc is a private repo, and surmado has never reviewed in it.

Who is benched: `cat ~/.local/state/sdlc/benched.tsv`, one line a reviewer, `name<TAB>until` (a date). `bin/sdlc review` adds a line when a reviewer answers that it is out of budget: until the day the answer names (cubic: "Reviews resume on 23 October 2026"), or for 7 days when it names none. To bench one by hand, or to end a bench, edit the file. The file is outside the plugin because the plugin runs in every repo and its own files are replaced on each update. (sdlc-old's record, `reviewer-exhausted.tsv`, was deleted by mistake on 2026-10-01; its two live rows are in the table above.)

## Each bot: what it leaves, and its switch

| Reviewer | Arrives as | Done when | Where its own trigger is switched off | State when last seen |
|---|---|---|---|---|
| cubic | a review from `cubic-dev-ai[bot]` | its check run `cubic · AI code reviewer` completes; a clean pass may leave no written review | cubic's dashboard, per repo; or a root `cubic.yaml` with `reviews: enabled: false`, which beats the dashboard | automatic review off, 2026-09-17 |
| codex | comments from `chatgpt-codex-connector[bot]` | its comment | chatgpt.com/codex/settings/code-review: one personal "Auto review" switch; a repo follows it or overrides it to on. No API | personal switch off, every repo on "follow", 2026-09-17 |
| copilot | a review from `copilot-pull-request-reviewer[bot]` | its review event | a repo ruleset named `copilot-review`; `gh api repos/dkoosis/<repo>/rulesets` lists it | account setting off, 16 rulesets deleted, 2026-09-17 |
| surmado | a comment from `surmado-code-review[bot]` | its comment | `surmado-code-review.yml` in the private `dkoosis/.github` repo, `auto_review_on_open: false`, for every repo. A repo's own copy overrides it: keep none | off for every repo, 2026-09-21 |
| CodeRabbit | a review from `coderabbitai[bot]`, and a commit status | - | github.com/apps/coderabbitai, Configure, repo list; `.coderabbit.yaml` optional | automatic review off, 2026-09-17 |

## Noise seen, and its cure

| Seen | On | Cure | Done |
|---|---|---|---|
| CodeRabbit sets a commit status, "Review skipped: automatic reviews are disabled", on every PR | sdlc PRs 30, 31, 32, 2026-10-01 | Take sdlc off CodeRabbit's repo list (we never ask it), or silence the status in `.coderabbit.yaml` | no |
| cubic adds a check run, "Automatic AI review not started after branch rewrite", after a force-push | sdlc PR 32, 2026-10-01 | Not known. Do not take the repo off cubic's list: a summon in a repo the app cannot see gets no reply and no error | no |
| Out-of-quota notices: 56 of 122 bot comments on the last 12 PRs of five repos | 2026-09-17 | Rule 1, and benching a reviewer that says it is out of quota | yes |

## Traps

- A refusal arrives the same way a review does (codex: a comment; copilot: a review event). Read the body, not the event type.
- A bot's inline findings are not in `gh pr view`. Read `gh api repos/dkoosis/<repo>/pulls/<n>/comments`.
- On a private repo, CodeRabbit's reply is billing text around no findings.
- A repo that still has `codex-review.yml` answers a codex summon twice, once on the OpenAI API bill. The file is a defect wherever it is found.
- A workflow named `pr-review.yml` that calls cc-plugins' `bot-review.yml` runs no bot. It is commit lint and preflight; leave it.

## Routing

What the engine does, in `route` (`cmd/sdlc/review.go`), for every repo the plugin runs in:

- `bin/sdlc ship` asks a reviewer when it opens or pushes a PR. `bin/sdlc review <pr>` asks for a PR opened another way, or asks the next reviewer after one refuses.
- A PR that changes only markdown or config (`.md`, `.json`, `.yaml`, `.yml`, `.toml`) is asked of no one.
- Otherwise the best-ranked reviewer that sdlc asks and that is not benched gets one comment, the one under "Ask it with". A PR that a reviewer has answered is not asked again.
- `bin/sdlc merge` refuses a code PR while the asked reviewer has not answered, and while no one has been asked and a reviewer has budget. It does not wait when every reviewer is benched.
- An answer that says the reviewer is out of budget benches it, and the next reviewer is asked. cubic's "I have started the AI code review" is not an answer.
- A reviewer that has not answered 30 minutes after it was asked is passed over for that PR: an app that cannot see the repo never answers.
- A PR that touches the spec, `AGENTS.md`, `CLAUDE.md`, `.claude/`, `hooks/`, `bin/sdlc`, the `Makefile`, the lint config or `.github/` also waits for dk (`reviewer` in `cmd/sdlc/github.go`).

Not built: asking copilot (a review request, not a comment) or surmado; choosing a reviewer by the size or risk of the change, from snipe's level (sdlc-1sk.2).
