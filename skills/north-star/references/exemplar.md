# Exemplar: a North Star (sdlc)

**Why this one:** a one-line headline, one paragraph that says what the
headline's words mean, and five measures and two limits that each have a
definition, a unit and a direction. Nothing else: no rules, no description of the project.
Decision rules live in the repo's spec, never here.

*Source: sdlc's own North Star (nug 35adaf9beb4b): five measures and two limits; its lead time and cost take DORA's definitions.*

---

# SDLC — North Star

★ **sdlc turns dk's intent into fine tools: software whose user, person or agent, surely and easily reaches the result they came for.**

Excellence — ἀρετή — is the standard: precise in behavior, graceful in use, clear in construction, documented for each reader who comes to it, dependable over time. Keep complexity and process proportionate to the task; the standard of craftsmanship does not scale down. Spend your care where the user meets the tool: errors that say what went wrong and what to do, commands that make sense as a set, output ordered so that what matters is seen first. Bring your 職人気質.

### Measures of success

| Measure | Definition | Goal |
|---|---|---|
| lands as meant | share of the last 50 merged PRs that needed no fix within 30 days and no correction from dk after the merge (%) | ↑ |
| lands without rescue | share of the beads a sweep started in the last 30 days that reached merge with no manual restart (%) | ↑ |
| dk's attention | dk minutes per closed bead (from Claude's reply to dk's next, at most 10 minutes each; the mean, with its p90 and the week's three costliest beads), and replies that only confirmed the recommendation | ↓ |
| bloat | of the code lines a week's merged PRs added, the share the simplify step cut before the push (%) | ↓ |
| documents hold | references in the repo's documents to a path, command, flag or rule that no longer exists (count) | 0 |
| lead time for changes | median hours from a PR's first commit to its merge (DORA); a limit: it can stop work and cannot justify it | no worse |
| cost | list-price dollars per closed bead (tokens at API list rates, not the subscription bill); a limit: it can stop work and cannot justify it | no worse |
