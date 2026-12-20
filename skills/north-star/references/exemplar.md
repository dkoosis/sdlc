# Exemplar: a North Star (sdlc)

**Why this one:** a one-line headline, one paragraph that says what the
headline's words mean, and six measures that each have a definition, a unit
and a direction. Nothing else: no rules, no description of the project.
Decision rules live in the repo's spec, never here.

*Source: sdlc's own North Star (nug 35adaf9beb4b), statement v3, approved 2026-12-20; its measures took DORA's definitions in sdlc-iu1g.*

---

# SDLC — North Star

★ **sdlc turns dk's intent into fine tools: software whose user, person or agent, surely and easily reaches the result they came for.**

Excellence — ἀρετή — is the standard: precise in behavior, graceful in use, clear in construction, documented for each reader who comes to it, dependable over time. Keep complexity and process proportionate to the task; the standard of craftsmanship does not scale down. Spend your care where the user meets the tool: errors that say what went wrong and what to do, commands that make sense as a set, output ordered so that what matters is seen first. Bring your 職人気質.

### Measures of success

| Measure | Definition | Goal |
|---|---|---|
| deployment frequency | PRs merged to main per week (DORA; a merge is our deploy); a guardrail, not a goal: it flags only a sharp week-over-week change or merged PRs piling on one file | flat |
| lead time for changes | median hours from a PR's first commit to its merge (DORA) | ↓ |
| dk's attention | dk minutes per closed bead (from Claude's reply to dk's next, at most 10 minutes each; the mean, with its p90 and the week's three costliest beads), and replies that only confirmed the recommendation | ↓ |
| cost | list-price dollars per closed bead (tokens at API list rates, not the subscription bill; tracks effort and costly against cheap model use) | ↓ |
| rework | share of the last 50 merged PRs needing a fix within 30 days (DORA's deployment rework rate) | ↓ |
| size | engine lines, SPEC words and skills | ↓ or flat |
