  ## Assignment

  Build the smallest useful controller for one claimed task. Then measure whether it helps a capable coding agent finish that task correctly when the agent
  tries to stop.

  Treat this as a CS 101 state-machine exercise, not an attempt to design an SDLC framework. Write it in Go, with Kong (github.com/alecthomas/kong) for the
  CLI and the standard library for everything else.

  The controller answers one question:

  > Given what is true now, what should happen next?

  The experiment may conclude that the controller adds nothing. That is a valid result.

  Scope of the conclusion. This experiment tests completion-time routing for one task within one session: when an agent tries to stop, can a small
  deterministic controller make it more likely that the task is actually ready? It says nothing about continuous routing during work, choosing tasks, managing
  epics, handoffs between sessions, or routing PR reviews. Do not quote a null result here as evidence about any of those.

  The evaluation harness is itself a deliverable. It must be able to measure any future SDLC change, not only this controller.

  ---

  ## 1. Model

  The loop is observe → match → act → observe again.

  The controller does not write code, review code, plan, or manage a backlog. An agent does the work. When the agent tries to stop, the controller:

  1. observes a few facts;
  2. derives a canonical snapshot;
  3. matches the snapshot against a small transition table;
  4. returns one action;
  5. appends the snapshot and the decision to its evidence.

  There is no stored FSM state and no next_state. The snapshot is the state.

  ## 2. Scope

  v2 controls exactly one already-claimed task in one local checkout, at the moment the agent tries to stop. It does not choose or prioritize tasks, manage
  epics, coordinate agents, plan, route work continuously, route reviews or CI, or wait on external systems. It is local, synchronous and deterministic.

  ## 3. Facts

  A fact exists only if it can change the next action. Start with at most 5 facts. The absolute ceiling is 8. A derived fact counts toward the ceiling if
  routing reads it.

  Derive the fact set from real cases, not in advance. Every fact must be observable from Git, the claimed task, check results, or the controller's
  append-only evidence.

  "Change exists" compares against a base. The harness records the base tree at claim time. A change exists when the current content differs from that base.

  No judgment injection. The agent has no command to assert implementation_complete, needs_dk, or anything similar. If the controller cannot know something
  deterministically, let that gap show up in the cases.

  ## 4. Freshness

  No passing result survives a code change.

  `sdlc check` records `{fingerprint, exit_code, time}`. The fingerprint is:

      hash of (path, content) for every file in
      git ls-files --cached --others --exclude-standard

  It hashes content only, with no HEAD SHA, so committing content that already passed does not force a re-check. It includes untracked files because the build
  compiles them.

  A check result whose fingerprint differs from the current one counts as absent.

  ## 5. Evidence location

  All controller evidence (observations, check results, decisions) and the harness config (check command, base tree) live in `.git/sdlc/`, outside the working
  tree.

  ‡ Evidence must never make the tree dirty. A log inside the worktree would block `ready_for_evaluation` forever.

  The evaluator never trusts controller evidence. It re-runs everything itself (§14).

  ## 6. Routing
  Tier 1, escalation. The controller checks these rules first, and they depend only on observable conditions. Allow at most two unless repeated cases force
  another. In an interactive run, an escalation hands control to dk. For benchmark runs, see §12.

  Tier 2, ordinary work. Each rule is guard → action, for example:

      change exists AND checks for current content absent → run_checks

  This spec does not include the initial table. The builder's first job is to derive the smallest useful table from development cases (§8).

  ## 7. Matching invariant

  Every valid snapshot that reaches Tier 2 must match exactly one work rule. Zero matches and multiple matches are both errors. Rule ordering must not hide
  overlaps.

  Prove this in tests: enumerate every fact combination and check that each valid one matches exactly one rule. Each combination the test model excludes as
  infeasible carries a one-line reason. An exclusion without a reason hides a coverage gap.

  Use a small Go table. No DSL, no rules engine, no generated truth table.

  ## 8. Cases are the specification

  Keep a `cases/` corpus. Each case holds a snapshot, the expected action, and where the case came from.

  ‡ Cases come from development tasks, never from benchmark tasks. The benchmark suite is held out. Tuning the table on the suite that scores it invalidates
  the result.

  - Every work rule has at least one real case that requires it.
  - Delete any rule that has no case.
  - A new rule arrives with the case that forced it.
  - Save a bad answer as a case; do not answer it with a new rule. Change facts or rules only when repeated cases expose the same missing concept.

  Case labels are design assertions, not ground truth. The benchmark decides whether they help.

  ## 9. CLI

  | command | does |
  |---|---|
  | `sdlc observe` | print the canonical snapshot |
  | `sdlc next` | observe, route, append to evidence, print `{"action", "reason"}` |
  | `sdlc check` | run the public checks the harness configures, then record the result against the current fingerprint |

  That is the whole CLI. Kong makes commands easy to add. That is no reason to add them.

  ## 10. No hidden state

  The only state is append-only evidence. There are no phases (PLANNING, BUILDING and so on). Anything routing needs must be rebuildable from current reality
  plus that evidence.

  ## 11. Thrash

  Thrash is the same action returned N times in a row while the snapshot stays unchanged. Snapshot comparison ignores the repetition count, so counting cannot
  reset the count. Any other change to the snapshot resets it.

  Known blind spot: an edit → fail → different edit → fail loop changes the snapshot every time, so this rule never fires on it. Only the resource cap stops
  that loop. Do not widen the definition in advance. If development cases show the loop repeatedly, one candidate rule is "N consecutive failed checks on
  different fingerprints". It gets added only if those cases justify it.

  ## 12. Local stopping condition

  The terminal action is `ready_for_evaluation`. It means only that the controller sees no further local action. It does not mean the task is solved. A
  reasonable first guard:

      change exists AND tree clean AND public checks pass for current content

  Benchmark runs record escalations but do not enforce them. The run continues and logs the would-have-escalated event. Otherwise Tier 1 could only lower the
  solve rate: it would turn runs that might recover into failures and never turn a failure into a solve. §16 scores the escalation rules separately.

  ## 13. Size budget

  A test enforces these limits:

      production code (controller + Stop hook) ≤ 200 nonblank, noncomment lines
      work rules ≤ 10 · escalation rules ≤ 2
      facts: start ≤ 5, absolute ≤ 8

  Tests, fixtures, cases and harness code do not count toward the 200 lines. To add something that would break a budget, first remove or combine something.
  Only dk changes the budgets.

  ## 14. Evaluation harness

  Build the harness and validate it before drawing any conclusion about the controller.
  Task construction. Each benchmark task is a historical merged change that added behavioral tests:

      prompt            = original task text, unedited
      start             = the parent commit's tree, as a fresh single-commit repo (no history)
      hidden-test delta = the behavioral test changes added by the historical solution

  Admission. Admit a task only if all of these hold:

  1. the hidden tests check externally observable behavior;
  2. they fail at the start revision for the expected reason;
  3. they pass on the historical solution;
  4. the prompt states or clearly implies every name, format or interface they need. If it does not, reject the task. Do not rewrite the prompt.
  5. the workspace contains neither the solution nor the hidden tests.

  Isolation. Each run gets a clean HOME, and the harness injects credentials explicitly. Prefer source repos that contain no old-SDLC files. If you must strip
  files, record which ones. Before the first benchmark run, capture the agent's loaded context and check that it contains no old-SDLC vocabulary or files.

  Scoring. The scorer starts from the agent's final tree and applies only material the scorer owns:

  - the held-out behavioral-test delta from the historical solution;
  - the harness's own copy of the check configuration.

  It then runs the public checks and the hidden tests. The task is solved only if both pass. The scorer does not restore historical source or test files
  wholesale, so legitimate agent changes stay in the submitted solution. The agent's edits to the check config cannot affect the score.

  ## 15. Resource cap

  Every attempt gets the same cap, fixed before the first run: 30 minutes of wall time and $X of model spend, as reported by the harness. The cap uses spend,
  not tokens, because "tokens" is ambiguous once cache reads are involved. Hitting either limit means unsolved.

  ## 16. Arms, replication and decision rule

  | arm | agent receives |
  |---|---|
  | A baseline | task prompt |
  | R reminder | task prompt + one line: "Before stopping, run the project checks and commit." |
  | B controller | task prompt, plus a Stop hook that runs `sdlc next` and blocks stopping, returning the action and its reason, until the action is
  `ready_for_evaluation` |

  B's prompt is identical to A's. The agent learns of the controller only through the hook, so B always complies. R separates what the routing adds from what
  a reminder adds. If R matches B, the table adds nothing.

  Hold everything else constant across arms: model, configuration, harness, tools, environment, caps.

  Suite.

  1. Start with 3 tasks to validate setup, hidden tests, isolation, caps and scoring.
  2. Grow the suite to 10 tasks. Admit only tasks where arm A solves 20–80% of pilot runs. A task that A always or never solves cannot show a difference.
  3. Freeze the suite.

  Replication. Fix k = 3 runs per task per arm before running. Do not rerun selectively.

  Decision rule, written down at freeze. Test two contrasts:

  1. B vs A: does the controller improve the solve rate over no intervention?
  2. B vs R: does routing improve the solve rate beyond a simple reminder?

  For each contrast, compare solve counts per task. Use an exact sign test over the tasks where the counts differ, at p < 0.10. If a contrast is inconclusive
  and you want more evidence, raise k for every task in every arm, not just some.

  Metrics.

  - Primary: solve rate.
  - When a contrast's solve rates tie, the arm with lower cost wins; if cost ties too, lower wall time wins. No weighted score.
  - Diagnostics, never scored:
    - hook blocks per run (zero blocks means that run of B was identical to A);
    - for each would-have-escalated event, whether that run ended unsolved (this measures the escalation rules' precision).

  ## 17. Evaluation ownership

  The agent and the controller cannot change tasks, start revisions, hidden tests, check configuration, scoring, caps or budgets. Only dk changes those. The
  scoring program decides whether a task is solved; dk does not.
  The agent and the controller cannot change tasks, start revisions, hidden tests, check configuration, scoring, caps or budgets. Only dk changes those. The
  scoring program decides whether a task is solved; dk does not.

  ## 18. Experiment 2

  v2 contains no model. Consider one only when development cases repeatedly show an important fact that no deterministic check can measure. Even then, use the
  model only to observe: it classifies that one fact from bounded evidence and records its provenance as model. The deterministic table still maps facts to
  actions.

  ## 19. Outcomes

  Each of these counts as a successful result:

  - B beats A and R;
  - B beats A but matches R: the intervention helps, but routing adds nothing beyond the reminder;
  - B helps only on one class of task;
  - no effect;
  - B makes the agent worse;
  - routing works until a specific missing judgment starts to matter.

  If A or R does as well as B, that is evidence to stop. Do not keep the controller only because it was built.

  ## 20. Design rule

  Expect wrong answers. A wrong answer becomes a case. Repeated cases may justify a new concept; a single failure does not.

  > The experiment is allowed to be too simple. It is not allowed to become complicated without evidence.
