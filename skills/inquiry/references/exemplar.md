# Exemplar: an inquiry that ended in a decision (lane as the default commit path)

**Why this one:** it is the inquiry that went the whole way. The Question is one question with numbered faces. The Hypothesis was revised when dk gave a direction, and it says so. The measurement was designed before any prototype, with a baseline. Non-goals and prior decisions are named by id. Status says `decided`, links the decision nug, and says what gets built next.

Its section names are older than `assets/template.md`: Hypothesis, Eval design and Status do the work of Current thinking, Open questions and Next. Follow the template's names; follow this Brief's discipline.

*Source: vault `Inquiries/lane-as-default-commit-path/Brief.md`, opened and decided 2026-09-07 (decision nug e10cdeda65c9). dk picked it, 2026-10-01. Frontmatter dropped except its status; the body is unchanged.*

---

> status: decided
>
> # lane as the default commit path — measure before decree
>
> ## Question
>
> The conflict-class survey (nug `b2b0a9df507c`, decision D4, 2026-08-12)
> proposes that `loto lane` becomes the default commit path for fleet agents and
> the shared working tree is reserved for humans and interactive sessions. It
> rejected two alternatives with evidence: give every agent a worktree; harden
> `git commit` with more gates.
>
> D4 is the one survey decision that was NOT decomposed into a bead on
> 2026-09-07 (D1–D3 became loto beads that cite this survey in their Givens). Reason: it is
> unmeasured, and it collides with a ratified rule.
>
> 1. Is lane's per-commit cost low enough to be every agent's default? The verify
>    worktree sits on the commit path; PR #303 optimized it once already because
>    phase-2's p50 was the cut.
> 2. Does lane-as-default remove collisions the tool-ship worktree route does not
>    already remove? `standard-git.md` already makes `tool-ship.sh` the whole ship
>    route on a shared checkout: it takes a worktree under `.claude/worktrees/`,
>    carries the named files in, restores the shared checkout, ships from there.
>    Two default commit paths is a rule fight, not a rollout.
>
> ## Hypothesis
>
> Revised 2026-09-07 (dk: follow mcp_agent_mail idioms unless there is a good reason not to). Default = plain git on the shared checkout behind a strict pre-commit hook (every staged path must be locked by this session), which is their shape plus one rule. Lane is opt-in for dispatch sandboxes. The shared-checkout-plus-plain-git model is settled by mcp_agent_mail's adoption (2k stars, a few hundred forks; reservations are pointless without a shared tree). The only open measurement is our one addition, the must-hold-lock rule: count its refusals over 14 days on loto itself and soften it if it fights agents. Lane stays opt-in regardless.
>
> ## Eval design — baseline and metric BEFORE any prototyping
>
> | Metric | Baseline (shared tree + tool-ship) | Lane |
> |---|---|---|
> | commit p50 / p95, agent session | measure with `hyperfine` over 10 real ships | same |
> | collisions per week (C1, C4 classes in the survey) | count from `.beads/interactions.jsonl` + lock-conflict rows, 14 days | same window after switching one repo |
> | rule surface changed | 0 | lines touched in `standard-git.md`, `tool-ship.sh`, every repo's `workflow.md` |
>
> Run one repo (loto itself) on lane-as-default for 14 days; keep the others on
> the tool-ship route as the control.
>
> ## Non-goals
>
> - Deciding D4 by argument. The survey already did that once; the decision is
>   ratified in principle and blocked on cost.
> - Any change to the survey's per-class verdicts on worktrees vs locking.
>
> ## Prior decisions
>
> - `b2b0a9df507c` D4 and its rejected alternatives.
> - `standard-git.md`: tool-ship worktree route is the ship path on a shared
>   checkout (sd-p6rt).
> - loto-ovno (closed epic): git-gate, leased edits land as verified integration
>   commits. Lane is shipped; adoption is the open question.
>
> ## Status
>
> decided 2026-09-07: dk delegated; decision nug e10cdeda65c9. Lane is opt-in, not the default. No trial runs. The build is loto epic "Shared-checkout coordination in the mcp_agent_mail shape".
