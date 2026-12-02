# Exemplar: a North Star (sdlc)

**Why this one:** one sentence of purpose and six measures that each have a
definition, a unit and a direction. Nothing else: no rules, no description of the project.
Decision rules live in the repo's spec, never here.

*Source: sdlc's own North Star, v2, approved 2026-11-03; its measures took DORA's definitions in sdlc-iu1g.*

---

# SDLC — North Star

★ **SDLC keeps every session and agent pointed at dk's goal: it knows where the work stands and proposes the next step toward done, so agents turn dk's intent into working software he can still hold in mind, with the least of his attention and the fewest tokens.**

### Measures of success

| Measure | Definition | Goal |
|---|---|---|
| deployment frequency | PRs merged to main per week (DORA; a merge is our deploy); a guardrail, flagging only a sharp weekly change or merges piling on one file | flat |
| lead time for changes | median hours from a PR's first commit to its merge (DORA) | ↓ |
| dk's attention | dk minutes per closed bead (from Claude's reply to dk's next, at most 10 minutes each), and replies that only confirmed the recommendation | ↓ |
| cost | list-price dollars per closed bead (tokens at API list rates, not the subscription bill) | ↓ |
| rework | share of the last 50 merged PRs needing a fix within 30 days (DORA's deployment rework rate) | ↓ |
| capability value | each capability shows what it delivered in its last 30 days, or is paused or cut | ↑ |
