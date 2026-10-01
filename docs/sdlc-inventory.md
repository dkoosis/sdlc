# What sdlc does today, and what of it sdloop keeps

Working file, 2026-09-30. One row per thing sdlc does. dk fills **verdict**:
`keep` (intent and mechanism), `intent` (keep the intent, rebuild), `drop`, or `?`.
Nothing enters sdloop without a row here marked keep or intent, a requirement
in assignment.md, a test, and a home in the tree a cold reader can name.

Sources: sdlc plugin.json v1.10.9, its skills, hooks, references, exemplars,
17 Go verbs (~11.4K lines non-test), home/rules, ~/.claude/settings.json,
and the 43 open + 8 in-progress + 19 deferred beads.

## Opinions dk has already given

- Enforce at session end, not session start. `wrap` changed behavior; rules at
  start fight for attention. Recentering and the entropy check belong in wrap.
- Everyday sessions must be light. The `cc` wrapper exists because the full
  plugin load made sessions sclerotic.
- The plugin follows Anthropic's canonical plugin layout (to verify against
  current docs before drafting the tree).
- Each artifact the agent produces has an exemplar, a recipe, and a skill.
- Legibility from the tree alone is the admission test.

## 1. The engine: reading state and naming the step

| item | what it does | intent | question for dk | verdict |
|---|---|---|---|---|
| `sdlc status` + core.go 14-state table | reads bd/git/gh, first-match state, one next action | one place says where work stands | sdloop already does this with six stages. Anything in the 14 states you miss? (fix-ci, answer, land, unblock, wait) | |
| control-model.yaml (308 lines) | states → artifacts, predicates, skills, exemplars | one source for the map | it was never fully read by code and `sdlc render` never existed. Is a YAML map still the shape you want, or is next.go's Go ladder enough? | |
| standard-sdlc.md states table | rule copy of the table | agent knows the states | duplicate of core.go by hand. Drop once sdloop's banner says the step? | |
| reference-status-to-stage.md | bead status → stage | | superseded by sdloop's `due` | |
| bd as the store; bd-sync push/pull (Dolt) | beads, epics, comments, cross-machine sync | work state never in prose | you run two machines? Is Dolt sync still live or a bead of its own (sd-430t)? || intent: git-tracked JSONL, drop Dolt sync |
| stale-plugin hook | warns loaded plugin behind installed | | drop when plugin loads from a path | |

## 2. Artifacts and their exemplars

| artifact | exemplar exists in sdlc | recipe / skill exists | question for dk | verdict |
|---|---|---|---|---|
| North Star | discover/reference-exemplar-north-star.md (chezmoi) | none (control model names `north-star` skill, missing) | you have written three by hand this month. What did you learn is essential in one? | |
| pin (spark) | none | `sdlc:pin` → mnemd capture | keep as is? it is small and worked | |
| shaped idea / inquiry | guide-shape-exits.md | `sdlc:shape`, mnemd:inquiry | shape has four fields: known, undecided, type, settled. Still the right four? | |
| spec / requirements doc | none in sdlc; sd-2z30.6 wants exemplars at three sizes | standard-plans.md (never loads) | what does a good spec look like to you? sdloop's assignment.md? || intent: EARS + RFC 2119; rule by outcome not by author; pick among dk's examples |
| epic | plan/reference-exemplar-epic-as-beads.md | none (`decompose` missing) | goal + `North Star measure:` line + beads. Anything else an epic must say? | |
| bead (task) | plan/reference-exemplar-task-body.md, standard-task-shape.md, template-task-body/title.md | shape writes them | three copies of the bead shape drift. Which one is right today: Story · Rules · Examples · Questions, or Story · AC? || intent: Story + AC, bd lint enforces (dk 09-30, counsel below) |
| commit message | ship/reference-exemplar-commit-message.md | lint-commit-subject githook | outcome-style subjects: keep? | |
| PR body | ship/reference-exemplar-pr.md; sd-wqhc.3 wants body from bead | ship writes it | what must a PR body carry so it reads without its bead? | |
| answered findings | test/reference-exemplar-answered-findings.md | `sdlc:answer-findings` (missing; pr-fixer calls it headless) | every finding answered before merge: keep. Who answers, the session or a headless fixer? | |
| handoff | learn/reference-exemplar-handoff.md | wrap step | keep; sdloop reads it | |
| ADR / decision | standard-adr.md (EARS, RFC 2119) | none | do you still write ADRs, or did decision nugs replace them? | |
| tests-then-code | build/reference-exemplar-tests-then-code.md | none (`tdd` missing) | failing tests from a separate author first: still your standard? | |

## 3. Build → Test: getting a PR up and reviewed

| item | what it does | intent | question for dk | verdict |
|---|---|---|---|---|
| `route` → `ship` / `ship-plugin` (~3.1K lines) | branch, commit, push, PR, resume an open PR; plugin bump + marketplace sync | one call ships, no hand-walked git | five ways to ship collapse to one verb? plugin bump stays a flag? | |
| `--closes` refusal | ship refuses without a bead id or `none` | every PR names its bead | keep? | |
| `summon-reviewer` + reviewers.tsv + guide-pr-review.md | picks codex/copilot/surmado per repo, quota policy | outside eyes without dk reading | decided 2026-09-28: no paid review in sdlc, none for markdown. What is the rule for product repos now? || intent: reviewers table with quota state; the 09-28 ban was temporary, quota gone for a month |
| `risk` (1K lines: snipe triage + claude evaluator) | low/medium/high per write-set | sets dk's checkpoints | sdloop uses a path list as stand-in. Is risk = "paths that steer agents, spec, gate" enough, or do you want snipe scoring back? || intent: snipe score → investment level; router simple (counsel below) |
| pre-push githook ship gate; `make check` | gate before code leaves | | keep the gate at push or at PR? || keep as the backstop: push is outward |
| format-on-edit hook (gofmt/shfmt/shellcheck) | formats on write, findings to model | | keep as a global hook, independent of the plugin? | |
| check-vocabulary-banned | banned words gate in make check | one word per meaning | keep in the plugin or per repo? | |

## 4. Test → Ship: landing

| item | what it does | intent | question for dk | verdict |
|---|---|---|---|---|
| `land` (~3.3K lines) | waits for CI, findings answered, risk gate, merge, bump, worktree cleanup, ff main, needs-dk label | merge without dk when safe | the intent is clear. 9 open bugs are about land misreading bots, tokens, quota. Rebuild small: CI green + findings answered + risk low → merge? || intent: rebuild small; dk never read it; perpetual friction |
| reference-review-notices.tsv, advisory-checks.txt | bot noise that is not a finding; checks not blocked on | | keep as data files | |
| `pr-reply`, `pr-fixer` | reply to findings; headless fixer in the PR worktree | | should sdloop ever fix findings headless, or always in-session? | |
| `sweep-pr` (579 lines bash) | land every qualifying PR, fixer rounds | batch landing | is batch landing still a need, or a symptom of PRs piling up? || intent: same as backlog sweep |
| needs-dk label, HOLD titles | marks a PR for dk | | keep one convention: which? | |

## 5. Learn

| item | what it does | intent | question for dk | verdict |
|---|---|---|---|---|
| `sdlc:wrap` | close merged beads, comment in-flight, bd-sync, mnemd logs (friction, observation, session), raise sparks, light/full | the session leaves what the next needs | keep. Add: what was added/removed, does the epic still serve the North Star? Anything wrap does that you never read? || intent: the moment matters; the current wrap does not work well; rebuild as the end gate (counsel below) |
| mnemd-feed-index (SessionEnd) | auto-memory into nugbase, reindex | | belongs to mnemd, not the plugin? | |
| view-prompt-memory (UserPromptSubmit recall) | offers nugs before each turn | | you see these every turn. Do they help or are they noise? || out of scope: mnemd decides; dk does not see it |
| `bin/sdloop --outcomes` | fix commits within 14 days of merge | the measure | keep; wire the other measures? | |

## 6. Discover / backlog

| item | what it does | intent | question for dk | verdict |
|---|---|---|---|---|
| sweep-backlog: dossier, verdict, apply, dispatch (~3.3K lines) + schema + headless evaluator | triage every bead, build what is ready with up to 3 agents | the backlog never rots | a loop that never loses orientation should not need triage. Drop, or keep "build the ready beads" only? || intent: agents work the ready beads without dk; clean up, do not drop |
| sd-i8f9 (deferred) sustained loop delegating to agents | | AFK operation | is AFK operation a goal for sdloop v1, or later? || yes: AFK operation is a goal |
| headless_claude.go | lean `claude -p` flags | | keep as one helper if any headless call survives | |

## 7. Machine wiring

| item | what it does | intent | question for dk | verdict |
|---|---|---|---|---|
| install-hooks (1.5K lines) + hook-manifest.txt + dispatch-table.txt | copies githooks, hooks, rules, symlinks, settings rows, prune, launchd gc | one command sets a machine up | machinery managing machinery. Plugin hooks.json can carry the hooks; rules go away if enforcement moves to wrap. What remains that must be installed? || drop the machinery; a plugin may touch the machine, the 'own dir only' rule is wrong; chezmoi is deprecated |
| dispatch-pretool/posttool (one row in the table) | route Bash hooks | | drop || drop |
| githooks: commit-msg, pre-commit loto, pre-push, post-merge, post-checkout, reference-transaction | | | which githooks earned their place? || ?: each is where a rule failed; keep by test below, not thoughtlessly |
| loto | cross-session file locks | many agents, one checkout | still needed if one session per repo? || keep: several agents on one checkout is the point; worktrees produced zombies; loto worked, not 100% solid |
| tool-dashboard-gh-refresh | PR count cache for status line | | statusline plugin owns it? | |
| home/rules 14 files | standing rules | | which three would you keep if enforcement moved to wrap? || intent: scoped rules good; current load dilutes to zero benefit; ruthlessly cut |
| chezmoi / home layout | | | out of scope for the plugin? || drop: chezmoi is deprecated |

## 8. Open beads that carry intent (not machinery)

- sd-werz — each state points at an exemplar and the skill that produces it. **This is sdloop's artifact model.**
- sd-2z30.6 — spec sized to the task, exemplars at three sizes.
- sd-wqhc.3 — PR body from the bead's Story and AC.
- sd-6mt1 — one evaluator for every judgment; a failed read never passes as a verdict. **Principle worth keeping even if the evaluator is dropped.**
- sd-z9vl — risk and reviewer routing decided in one place.
- sd-c9u5 — /simplify before commit, at one step every repo passes through.
- sd-psma — every session carries only the context it reads. **The cc wrapper's principle.**
- sd-430t.3 — do bd 1.3 claim leases delete our own claim handling?
- sd-2d49 — inquiry: tokens per finished bead as a measure.
- sd-t1ch / decision 2026-09-28 — no paid review for config/markdown; none in sdlc.

## Known dead weight in sdlc (no question needed)

`sdlc render` never existed; six skills the control model names do not exist;
standard-plans and standard-bd-sync never load (paths absent); standard-identity
is empty; reference-body-aware is unloaded; three dangling test-script citations;
the state table lives in five places; the bead shape in three.

## Round 1 answers (dk, 2026-09-30) and counsel

**Beads.** dk: choose fields that carry their weight; use bd's own capabilities
(bd lint). Counsel: bd 1.3.0 `bd lint` already requires Acceptance Criteria on
task/feature, Steps to Reproduce on bug, Success Criteria on epic, and extra
sections can be added per type with `bd config set lint.sections.<type>`.
sd-k0gr.57 measured 560 beads on 09-26: Questions was empty 63% of the time and
Givens absent on a third, nothing broke. Proposed shape, enforced by bd lint,
no sdlc code: task = title naming the done state, `## Story` (one sentence +
`Not:`), `## Acceptance Criteria`, optional `## Givens`. Rules dropped: an AC
case proves each rule; a rule with no case is a wish. Epic = title naming the
done state, goal with `North Star measure:`, `## Success Criteria`. Handoffs are
comments; open questions are child beads labelled needs-dk (sdloop already
does both). One exemplar per type in the plugin; `bd lint` is the gate at wrap.

**Spec.** dk: several examples, unsure which; EARS + RFC 2119 for clarity of
obligation; rules by outcome, never by who is assigned. → next: dk names the
examples; I compare them against assignment.md and propose one shape.

**Router.** dk: investment should scale with the change; snipe scores
(complexity, page-rank-like centrality, GitHub hotspots); router is simple:
snipe score in, table of reviewers not out of quota, a mapping. Counsel: two
inputs, one table, no model. snipe returns one level 0-3 for a write-set.
Reviewer table: name, max level it is trusted for, cost, benched-until date.
Router = cheapest unbenched reviewer whose max level >= needed; level 3 = dk.
A quota notice benches the reviewer until a date (sd-k0gr.41). A path override
stays: spec, gate, agent-steering files → dk regardless of score. This departs
from nug afa1cd5cd47d (verdict belongs to an sdlc evaluator; snipe supplies
inputs): with a numeric score the evaluator has nothing left to judge. Flag for
dk. Snipe side: epic sn-qtjl, no children yet, design not ratified.

**Land.** Rebuild from the requirement, not the file: CI green, findings
answered, level permits, merge; anything it cannot read stops loudly
(sd-k0gr.61). Nine open land bugs are all misreads; a loud stop retires them.

**Sweeps.** Keep the intent: agents build ready beads and land green PRs while
dk is away. Rebuild as one verb over sdloop's `next`, not a second triage
engine: the ready bead is whatever `next` says.

**Rules.** Scoped rules stay as the mechanism; the standing set is cut to what
must hold mid-turn and cannot be checked at wrap. Candidate: three files.

**Per-turn recall.** mnemd's call, not sdloop's.

## Round 2 answers (dk, 2026-09-30) and counsel

**Wrap.** dk: the concept and the moment are important; the current wrap does
not work well; it is the last chance to catch an explosion of tests, document a
broken tool, and enforce "nothing added without something removed or refused".
Counsel: wrap is the gate, not a checklist the model reads. Scripts do the
ritual and the model judges (nug 2e387f30944d): `bd lint` on the epic's beads;
test count and file count delta for the session; tools that failed this session
(from the transcript); added vs removed lines in rules, skills and references;
then two questions the model must answer in the handoff: what was added and what
was removed or refused, and does the epic still serve the North Star. Wrap
refuses to finish with a blank answer. The next banner reads that handoff, so
recentering costs nothing at start.

**Plugin reach.** dk: a plugin touches things outside its directory; chezmoi is
gone; the 'own directory only' rule is wrong and is purged. What stays is care:
every install step is idempotent, reports what it changed, and has an uninstall.

**Githooks.** dk: each is a place where a rule failed to enforce hygiene; keep
none thoughtlessly, drop none thoughtlessly. Test per hook: does it stop an
outward or hard-to-undo failure that wrap cannot catch afterwards?
- pre-push gate: yes (push is outward; a hand push bypasses ship). keep.
- pre-commit shared-main guard: yes, and it is loto's. loto keeps it.
- reference-transaction guard: loto's. loto keeps it.
- commit-msg subject lint: no; a commit is amendable and ship reads the subject.
  fold into ship's refusal, one place.
- post-merge plugin cache sync: no; gone when the plugin loads from a path.
- post-checkout: bd's, not ours.

**Concurrency.** dk: several agents at once on one checkout is the point;
worktrees left zombies on every disconnect; loto has worked pretty well but the
locking is not 100% solid. Counsel: loto stays the model and stays its own
plugin; sdloop depends on it. The one worktree that remains is ship's, created
and removed inside one call, and wrap removes any it finds (sd-u7vq is the
bug). Lock soundness on disconnect (lease expiry) is a loto bead, not sdloop's.

**Bead store.** git-tracked JSONL; Dolt sync dropped, sd-430t.2 and
standard-bd-sync.md go with it.

## Spec and plan documents found (scan 2026-09-30)

Four families, by shape:
1. **Requirements spec, numbered shall + check.** sdlc SPEC.md (nugbase primary,
   211 lines: 54 shall, 42 checks; A1..A5 style, each with a `Check:` test).
   a2a-cli SPEC.md (645 lines, 85 MUST, RFC 2119 conventions section, almost
   no tests). The EARS paper and the requirements-quality paper are in the
   nugbase as sources; checklist-requirements.md is the CxOne per-line test.
2. **Design, stated for attack.** loto enforcement-design.md (960 lines:
   problem, ground, measured evidence, objects, interfaces, invariants, one
   trace). loto DESIGN.md (469). Prose, no obligation keywords.
3. **Small design with Outcome / Non-goals / Verification.** beadwatch-design
   (85 lines), statusline-context-status-design (140), template-design.md
   (Context, Goals/Non-goals, Decisions, Risks, Open Questions).
4. **Assignment / plan.** sdloop assignment.md (77: purpose, map, engine,
   principles, settled, open). sdlc PLAN.md (63: why, building, measures,
   sessions, finish test, not in scope). reference-exemplar-implementation-plan
   (problem, approach, files, test plan, acceptance, risks, questions, logs).
Prior decisions that bind: OpenSpec removed 2026-08-22, keep one spec per
capability that changes fold into; one lifecycle 2026-08-25, requirements work
is a toolkit not a stage.

**North Star, the shape that worked (dk, 2026-09-30, nug c7cb226a4fce).**
~30 lines: one sentence of purpose; five measures that name a direction, not a
number; five rules, each headed by the question an agent is facing when it needs
the rule ("Should I ask dk?", "Something went wrong. What do I change?"). It is
a decision document, not a description. Carry the pattern: every steering
artifact is indexed by the decision it answers.

## The artifacts (proposed 2026-09-30; dk curates the exemplars)

One folder per artifact: exemplar, recipe, and the skill or command that
produces it. Beads worked as the plan (epic + dependent tasks); there is no plan
document. ADRs fold into decision nugs. tests-then-code is a technique in the
task recipe, not an artifact.

| # | artifact | stage | record or document | exemplar today |
|---|---|---|---|---|
| 1 | North Star | discover | nugbase doc | have: c7cb226a4fce (sdlc) |
| 2 | pin | discover | mnemd nug | have: any pin; one line, no hunt |
| 3 | inquiry brief | discover | nugbase doc | curate: pick one Inquiries/*/Brief.md that ended in a decision |
| 4 | decision | discover/plan | mnemd nug | curate: pick one (openspec-removed is a candidate) |
| 5 | spec | plan | repo doc, one per project | GAP: purpose, non-goals, prior decisions, numbered shall + check, open questions |
| 6 | epic with beads | plan | bd | have: sd-paf7 exemplar; re-check goal names a measure |
| 7 | task bead | plan | bd | have: task-body exemplar; trim to Story + AC (+Givens) |
| 8 | bug bead | plan | bd | GAP: Steps to Reproduce + AC (bd lint shape) |
| 9 | commit | build | git | have: commit-message exemplar |
| 10 | PR | test | GitHub | have: mnemd #143; body must read without the bead |
| 11 | answered findings | test | GitHub threads | have: snipe #252 |
| 12 | handoff | learn | bd comment on the epic | have: handoff exemplar; add added/removed and the alignment answer |

**mattpocock to-spec (dk: has worked; 2026-09-30).** 75 lines. Distinctive
moves: synthesize from the conversation, no interview; choose the test seams
first, fewest and highest, and confirm them with the user; no file paths or
code in the spec; publish the spec to the tracker as the work item. Sections:
Problem, Solution, User Stories (long list), Implementation Decisions, Testing
Decisions, Out of Scope, Notes. Counsel: this is the epic body, not the
project spec. dk: the user stories are the part that worked; keep them, long.
Epic body = Problem, Solution, User Stories, Implementation Decisions,
Testing Decisions incl. the seams, Out of Scope. Children carry the AC, one or
more per story. Recipe: grill, then to-spec (synthesize, no interview). The
project spec (one per repo, numbered shall + check) accumulates what merged
epics made true, per the 2026-08-22 OpenSpec decision. dk 09-30: fork and reference. A borrowed
template is copied into the artifact folder and cites its source URL, since our
versions always diverge (decision nug written 09-30; narrows cc4d189d2a6e).

**Requirements checks (dk, 2026-09-30).** Keep the CxOne-derived checklist
(nug 2a9f23baba16) as the per-line test for AC. The canonical NFR list is CxOne
CxCheck_NonFunctionalRequirement (Construx 2002), from dk's Drive; forked to
nugbase sdlc/playbooks/plan/checklist-nfr.md on 09-30, 15 items kept of 19.
Use: one pass per epic in Implementation Decisions; repo-wide answers in the
project spec. Both checklists move into skills/spec/assets/ in the plugin tree.

**dk's Drive process kits (listed 2026-09-30, titles only).** Two complete kits:
CxOne 2.1 (Construx, 2002): standards, checklists (Requirements, NFR,
HighLevelDesign, Testing, Code-General, Code-Modules, QualityPlan,
ProductRelease, ChangeControlPlan), templates (SRS, SDS, TestPlan,
ProjectPlan, ProjectCharterLite, ProjectLog, ProjectHistory), best practices
(MiniatureMilestones, Top10RiskList, EvolutionaryDelivery, Spiral, JAD).
Wiegers-style kit (2006): srs_template, vision_and_scope, use_case_template,
change_control_process, impact_analysis, risk_mgmt_plan, prioritization
worksheets. Spec candidates: CxTemp_SoftwareRequirementsSpecification.doc,
srs_template.doc, vision_and_scope.doc. Rule: fork one per artifact at most,
and only after dk names the one he used.
Read 09-30: both SRS templates are IEEE 830. Wiegers 2002 (license: use,
modify, distribute) is the cleaner ancestor: Purpose/Scope, Overall
Description (perspective, user classes, environment, constraints,
assumptions), features each with REQ-n, external interfaces, NFRs, Appendix C
issues list. Take: REQ-n with priority, user classes as the actors behind user
stories, the issues list as Open Questions. Leave: revision tables, audience
guides, interface sections by kind. Proposed SPEC.md shape unchanged; cite
Wiegers as source.

## Standing rules: verdicts (dk, 2026-10-01)

sdlc loads fourteen rule files: the thirteen in `../sdlc/home/rules` and its
North Star, linked into `~/.claude/rules`. The test, in order, stopping at the
first yes: the model already does it (drop); the tool can make the right thing
the default (script); a file, command or artifact marks the moment (the skill
or hook that loads then); the breach can be found and undone afterwards (wrap
check). What is left is a standing line: something the model cannot work out
and needs before it knows it needs it.

dk's call: trim without mercy. A line starts deleted and comes back only when
its absence causes a failure we see. The exception is a breach that cannot be
undone, which cannot wait to be seen.

Three lines stand, worded as they load:

1. When you mention a task, pull request or note to dk, give its title, not
   only its ID: "the task that cuts the standing rules (sdloop-vsq.8)". dk
   does not remember IDs.
2. Before you tell dk the state of something (a pull request merged, a task
   claimed, what a file says), run the command that shows it and read the
   output. What you saw earlier in the session may have changed.
3. Ask a secrets file only whether a name is set, with a command that cannot
   print the value: `rg -c NAME file`. This one stands until a hook blocks the
   read, then it goes.

| File | Verdict | Why |
|---|---|---|
| north-star.md (sdlc's, loaded in every repo) | drop | The banner shows each repo's own North Star; sdlc's decision rules are the spec's. |
| standard-behavior.md | standing: line 2 | No hook fires when a claim is made, and a confident wrong claim does not look like a failure. The rest: "act when reversible" is the spec's decision rule 2; "capture output once" is a habit to delete and watch; "recall first" is mnemd's. |
| standard-tasks.md | standing: line 1 | It is a fact about dk as a reader and applies to every message. The rest: "done is the acceptance criteria met" is a wrap check (`bd lint`); the `bd comments` and owning-repo lines drop. |
| standard-tools.md | standing: line 3, until its hook | A printed secret cannot be undone. The rest (rg over grep, five evidence calls, pointers for subagents, prompts that hang) are corrections of habit: delete and watch. |
| standard-vocabulary.md | drop | The banner and `AGENTS.md` use the local terms in context, which is enough to learn them. A lint for the banned synonyms comes back if the words drift. |
| standard-git.md | script | Ship and land are engine verbs, one call each. "Merged" is line 2. |
| standard-sdlc.md | drop | The banner names the step; the table was a hand copy of the engine. |
| standard-adr.md | drop | Decisions are nugs; the decision skill says how to write one. |
| standard-plans.md | drop | It never loaded. The epic and its beads are the plan. |
| standard-bd-sync.md | drop | The bead store is JSONL in git; there is no Dolt to sync. |
| standard-identity.md | drop | Empty. |
| standard-nugbase.md | drop | mnemd's to carry, not sdloop's. |
| standard-go-tools.md | drop | snipe's own hook prints it at session start. |
| standard-rules.md | drop | sdloop has no rule files to govern; "fix it at its cause" is the spec's decision rule 4. |
