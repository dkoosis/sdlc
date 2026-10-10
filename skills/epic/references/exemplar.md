# Exemplar: an epic, its body and its beads

**Why this one:** two real epics, one move each. The body is sdlc-vsq's: the
one shape (README, One shape): Goal with its `North Star measure:` line, What
ending in `Not:` and `Spec:`, and Acceptance Criteria, the three headings a task and a PR
also have; then Today, a long list of User Stories, Implementation Decisions,
and Testing Decisions naming the seam. The breakdown is sd-paf7's: of sdlc-old's
closed epics it is the one whose graph shows every move at once: spikes fanned
into one child, edges left out on purpose, found work marked as found, the
boundary written down. All 18 children shipped.

*Sources: the body is bd epic `sdlc-vsq`, quoted with today's names (dk, 2026-10-01: this system is `sdlc` and the one it replaces is `sdlc-old`); sdlc-old's epic
exemplar had no North Star measure and an older body shape, so its body is
dropped. Its `Spec:` line was added here on 2026-10-04, when dk decided each epic states its spec change. The breakdown is sdlc-old's `exemplars/plan/reference-exemplar-epic-as-beads.md`
(epic `sd-paf7`), its children, edges and "Not split out" quoted unchanged.*

*Background: Anthropic's AI-Native SDLC Playbook, nug 7744a197cc7b; its Applicability section compares its spec.md and plan.md with the epic and its beads.*

---

## The body: sdlc-vsq

**sdlc is the plugin that replaces sdlc: one engine and twelve skills, each the recipe and exemplar for one artifact**

## Goal

A session opens on sdlc's banner and starts the right work. When it has to write an epic, a task or a PR, the recipe and a good example sit beside it, so dk never explains the direction or the shape again, and he can still hold the whole system in mind.

North Star measure: dk can hold the whole system in mind; a session starts the right work without dk restating direction.

## What

sdlc becomes the plugin that replaces sdlc-old. The tree is the index: `skills/<artifact>/` holds `SKILL.md` (how to produce it), `references/exemplar.md` (what good looks like), and any forked template or checklist citing its source. Twelve skills, one per artifact, flat, as Claude Code loads them (`/sdlc:<artifact>`). The six stages live in the engine, the banner and the README, not in folder names. ship and land are verbs of the engine, not skills. One engine, one hook. sdlc-old is a quarry: intent transfers through a requirement and a test, code only where a function already does exactly that. Nothing enters without a home a cold reader can name.

Not: snipe's scorer (sn-qtjl) or lock soundness on disconnect (loto), which sdlc depends on and does not build; the backlog sweep that builds ready beads while dk is away, a later epic over `next`; retiring sdlc-old's repo, the step after this epic.

Spec: adds SPEC.md itself, the numbered requirements that replace `assignment.md`.

## Acceptance Criteria

- `skills/` has twelve skill folders, one level deep; each has `SKILL.md` and `references/exemplar.md`; a test asserts it and `claude plugin validate` passes.
- `SPEC.md` exists in numbered form and `assignment.md` is gone.
- `wrap` runs the gate and writes a handoff the next banner reads.
- sdlc ships and lands a PR of its own through its own `ship` and `land`.
- The standing rules loaded by a session are three files or fewer.
- Nothing from sdlc-old entered without a row in docs/sdlc-old-inventory.md marked keep or intent.

## Today

sdlc-old has the flesh: landing, shipping, review, wrap, exemplars, and dk's years of process opinion. It has almost no bones, 24K lines nobody can follow, five copies of its state table, and rules that dilute each other to zero. sdlc has the bones: a 935-line engine that reads facts and names one step. It has no flesh: no artifact has an exemplar or a recipe, and a session cannot ship, land, or wrap from it.

## User Stories

1. As dk, I want to open `skills/` and see the twelve things sdlc knows how to write, so that I know what the plugin does without reading a skill.
2. As dk, I want to type `/sdlc:epic` and have the session produce an epic body in the agreed shape, so that I never explain the shape again.
3. As a session, I want every artifact I am asked to produce to have an exemplar beside its recipe, so that I copy a good one instead of guessing.
4. As a session, I want `wrap` to run the end-of-session gate (bd lint, added and removed, failed tools, the alignment question) and write the handoff, so that the next session reads where things stand.
5. As dk, I want the standing rules cut to what must hold mid-turn, so that a session is not sclerotic and a rule that fires is read.
6. As dk, I want borrowed templates forked into the artifact folder with their source cited, so that our version can diverge without losing where it came from.
7. As dk, I want `SPEC.md` to be sdlc's own spec in numbered form, so that the spec recipe is proven on the first day.
8. As a session, I want the banner's next step to name the artifact and its skill, so that the step and the recipe are one click apart.
9. As dk, I want sdlc-old to stay readable and frozen until sdlc can ship and land its own PRs, so that no intent is lost in the move.
10. As dk, I want the plugin to install by being enabled, with hooks and bin picked up by the loader, so that there is no installer to maintain.

## Implementation Decisions

- Layout per agentskills.io and code.claude.com plugin docs: `skills/<name>/SKILL.md` one level deep, name equals folder, `references/` and `assets/` inside each skill (docs/layout.md). Tested 2026-09-30: a skill nested two deep does not load.
- The engine, the plugin and the marketplace are named `sdlc`, so skills are typed `/sdlc:epic`, `/sdlc:task`, `/sdlc:wrap`; the repo it replaces is `sdlc-old` (dk, 2026-10-01).
- The twelve artifacts and their exemplar status: docs/sdlc-old-inventory.md §The artifacts.
- Epic body = this shape (mattpocock to-spec, forked, user stories kept). Task = title, Goal, What, Acceptance Criteria, optional Givens; `bd lint` enforces. Bug adds Steps to Reproduce.
- The skill that ends a session keeps the name `wrap`; `boot` is the name for a skill that starts one (dk, 09-30).
- Router: snipe level 0-3, reviewer table with benched-until, path override to dk (decision nug 2ab51d14ad8e). Land: CI green, findings answered, level permits, loud stop on anything unreadable.
- Concurrency stays loto; ship's worktree is created and removed in one call.
- Bead store is git-tracked JSONL; no Dolt sync.
- sdlc-old's engine verbs are not moved as files. Each organ is rebuilt from its requirement; the order is land, then ship and review, then wrap, then discover.

## Testing Decisions

- The seam is the tree and the skill listing: a test walks `skills/` and asserts every artifact folder has `SKILL.md` and `references/exemplar.md`, and every `name` equals its folder.
- `claude plugin validate` passes on the plugin.
- The engine's existing tests stay; each transplanted organ arrives with a requirement in SPEC.md and a test that names the artifact and the observer.
- The loop closes on itself: sdlc ships and lands the PR that carries each organ.

---

## The breakdown: sd-paf7, "Beads direction has one home, and bd's own capabilities replace what we hand-built"

**Children — 18** (✦ = found during the work, filed after the first hour):

| id | type | job |
|---|---|---|
| `sd-paf7.1` | task | spell the body format the way `bd lint` reads it; retire claim-gate leg 4 |
| `sd-paf7.2` | task | one home for beads direction; every other file becomes a pointer |
| `sd-paf7.3` | task | `bd memories` keeps bd-operating traps only; the rest moves to the kg |
| `sd-paf7.4` | task | fix two stale artifacts that describe a bd that no longer exists |
| `sd-paf7.5` | spike | does `bd rules audit` replace `check-rules.sh`? DROP |
| `sd-paf7.6` | spike | does `bd gate` replace the `human` label and PR waiting? DROP |
| `sd-paf7.7` | spike | does `bd swarm` replace hand-decomposition? DROP |
| `sd-paf7.8` | task | second consolidation pass: spend the spike findings |
| `sd-paf7.9` | task | wire four bd views where they answer a question we already ask |
| `sd-paf7.10` | spike | does `bd repo` hydration replace the `repo:` label? DROP |
| `sd-paf7.11` | spike | do wisps and `set-state` replace `sdlc:pin` and state labels? capture DROP, state PARTIAL |
| `sd-paf7.12` | task ✦ | the `human` label sat on zero open beads: make it live or kill it |
| `sd-paf7.13` | task ✦ | compute waves with `bd swarm status` before dispatch |
| `sd-paf7.14` | bug ✦ | the close gate could not see a spike's findings section |
| `sd-paf7.15` | bug ✦ | `ship.sh` missed itzy's shared checkout and moved HEAD there |
| `sd-paf7.16` | chore ✦ | `standard-sdlc.md` named a retired heading and a deleted gate leg |
| `sd-paf7.17` | bug ✦ | landing-check called a lane-committed shared checkout dirty |
| `sd-paf7.18` | task ✦ | a shared checkout ships by `loto lane` with explicit paths |

**Edges — 9, every blocking edge in the epic:**

- `sd-paf7.8` → `sd-paf7.5` — the second pass retires or keeps what this spike judged, so it waits for the verdict
- `sd-paf7.8` → `sd-paf7.6` — same fan-in: nothing is retired on an unanswered question
- `sd-paf7.8` → `sd-paf7.7` — same fan-in, the third of the three spikes the first draft named
- `sd-paf7.18` → `sd-paf7.15` — the lane route can only be sanctioned once `ship.sh` detects a shared checkout at all
- `sd-paf7.6` → `sd-4for` — a real `bead`-type gate the spike created, because an untested gate type is not evidence
- `sd-paf7.6` → `sd-5xx7` — a real `gh:pr` gate on PR 260, closed by merge to prove that direction
- `sd-paf7.6` → `sd-t7nl` — a second `gh:pr` gate on PR 259, for the other direction
- `sd-paf7.6` → `sd-x3uk` — a real `timer` gate
- `sd-paf7.6` → `sd-g6xm` — a real `gh:run` gate on a CI run

Waves (`bd swarm validate sd-paf7`): wave 1 = 16 children, wave 2 = `sd-paf7.8`
and `sd-paf7.18`. The five outside blockers are named as warnings.

**Not split out, and why:**

- **No retirement bead for a DROP.** Four spikes came back DROP; each verdict
  became one row in `home/rules/standard-tasks.md` §bd's own verbs (via
  `sd-paf7.8`), not a bead to migrate anything. There was nothing to migrate.
- **No migration of `human` to `set-state`.** The PARTIAL verdict adopted
  `set-state` for new dimensions only; moving `human` would have broken three
  presence-reads. The boundary is the finding.
- **`sdlc:status --all` finding zero projects** was discovered here and filed
  outside the epic as `sd-8656`. It was a status-sweep defect, not beads direction.
- **The two late spikes carry no edge to `sd-paf7.8`.** `sd-paf7.10` and
  `sd-paf7.11` were added after the fan-in was wired. Their verdicts were
  spent anyway, but the graph does not say so. That is the gap a rendering exposes.
