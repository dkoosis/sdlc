# Exemplar: an epic, its body and its beads

**Why this one:** two real epics, one move each. The body is sdlc-4na's: the
shape of an epic written for Claude (README, Two readers): Goal with its
`North Star measure:` line, Requirements numbered and worded as SPEC.md will
read, Not, Acceptance Criteria, Givens holding what the repo does not state,
and Implementation Decisions marked as the writer's. Its charter and decision
are bd metadata, so no line in the body steers the engine. Every child task
names one of its requirements in `Meets:`. The breakdown is sd-paf7's: of
sdlc-old's closed epics it is the one whose graph shows every move at once:
spikes fanned into one child, edges left out on purpose, found work marked as
found, the boundary written down. All 18 children shipped.

*Sources: the body is bd epic `sdlc-4na` (dk, 2026-10-13), quoted as of
2026-10-18 with its charter line dropped, since the engine reads the charter from
metadata (R24, sdlc-4na.1), and its Givens trimmed of the two lines that
described that interim. The breakdown is sdlc-old's
`exemplars/plan/reference-exemplar-epic-as-beads.md` (epic `sd-paf7`), its
children, edges and "Not split out" quoted unchanged.*

*Background: Anthropic's AI-Native SDLC Playbook, nug 7744a197cc7b; its Applicability section compares its spec.md and plan.md with the epic and its beads.*

---

## The body: sdlc-4na

**beads are clear to dk by title and buildable by any Claude**

Metadata: `shape` 2, `charter` 64b6e48bae96, `decision` cd3e1d8d4f05.

## Goal

dk knows each bead's purpose from its title; any Claude handed a bead builds the right thing from the bead alone.

North Star measure: changes are high quality and need no follow-up fix.
Target: PRs from new-shape beads: <=10 of 50 get a fix within 14 days (today 20 of 50, bin/sdlc --outcomes).

## Requirements

Each line goes into SPEC.md as written when the epic closes (replaces R19's spec line).

- R20 (adds). A bead's title MUST say what will be true when it is done, in words dk already uses, within the length `skills/task/references/title.md` sets. An epic's title MUST say what dk will be able to do or see.
- R21 (adds). When sdlc wrap runs, it MUST give each bead title written or changed in the session a cold read by the most capable model configured, not the session's own, and print each title the reader flags with its reason. It MUST NOT block writing a bead.
- R22 (adds). A task bead's body MUST be written for Claude: its goal, the requirements it meets by number, what it does not cover, and the facts the repo does not state, as fields and bullets, not paragraphs. Each acceptance clause MUST follow from a requirement it names.
- R23 (changes R19). An epic's body MUST hold its goal, its North Star measure and the SPEC.md requirements it adds or changes, numbered and worded as SPEC.md will read. When the epic closes, those requirements MUST be opened as a PR to SPEC.md.
- R24 (adds). The engine MUST read an epic's charter and decision links from bd fields, never from words in a bead's body or comments, except the handoff, which sdlc wrap writes.
- R25 (changes R15). A PR body MUST be written once, for dk, in plain English, from the bead and the diff: what changed, the requirements it meets, and each acceptance clause ticked with its proof. sdlc ship MUST refuse a body that lacks one of the bead's acceptance clauses; it no longer requires the Goal and What headings.
- R26 (adds). sdlc --outcomes MUST show the follow-up fix rate for PRs built from new-shape beads apart from older ones.

## Not

- Rewriting open epic bodies (sdlc-sow, sdlc-4wx); only their titles change.
- Converting SPEC.md to EARS; its MUST/MAY lines count as written.
- Any write-time gate on bd create.

## Acceptance Criteria

- SPEC.md holds R20–R26 as written in this epic, merged by dk.
- The task, epic and bug recipes and their exemplars write the new shape; the task exemplar's body has no paragraph longer than two sentences.
- sdlc wrap prints each title the cold read flags; a test with a planted part-for-whole title sees it flagged.
- A grep for the charter line and the Spec line over cmd/sdlc/*.go finds nothing outside tests, and the banner still shows an epic's charter.
- sdlc ship accepts a PR body without Goal and What headings and refuses one missing an acceptance clause.
- sdlc --outcomes prints two fix rates: new-shape and older.
- Every open and deferred bead title is within the length `skills/task/references/title.md` sets.

## Givens

- Charter 64b6e48bae96; decision cd3e1d8d4f05 (bead written for Claude, title for dk); narrows ad86f14a8778 (the spec line).
- Text the engine reads today: the Spec line and a last-comment line ending in ? (next.go), handoff:/where:/next: (written by wrap, kept).
- bd 1.3 fields: --metadata, --set-metadata k=v, --spec-id.
- Other repos (itzy, mnemd, ferret) use these skills; recipe changes reach them on the next plugin refresh.
- The cold-read model is set in one place in the engine; dk chose the most capable model for it (2026-10-13).

## Implementation Decisions

Mine, reversible.

- New-shape beads for R26: beads created after the PR that changes the task recipe merges, recorded as bd metadata shape=2 by the recipes.
- The open and deferred beads' titles are rewritten in one task, shown to dk as before/after.
- Terms: cold read (reference/term).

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
