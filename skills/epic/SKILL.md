---
name: epic
description: Writes an epic bead with its goal and acceptance criteria. Its title names the done state, and it names the North Star measure it moves and what will be true. Use when a goal is too big for one bead.
---

Stored in bd as a bead of type epic, with metadata `charter` (the
charter's nug id) and, when dk recorded one, `decision`; the whole body is its
description, written for Claude (README, Two readers). The template is
`assets/template.md`; the exemplar is `references/exemplar.md`.

1. Read the exemplar: its first half is the body to match. Read the epic's
   charter, the why dk confirmed: `mnemd recall` its nug id, or ask for one.
   With no charter, write it first (charter, through `sdlc:help`); the epic
   does not write the why itself.
2. Synthesize the plan; do not interview. Work from the charter, the
   conversation and the repo.
   A question is dk's only when it turns on his priorities, money, a message
   to a person, or lasting work he did not ask for (a new model, dependency,
   port, service or cost), or when its answer would reverse a decision of
   his or could not be undone. Settle every other one yourself, the
   charter's open questions too: the option you would recommend goes in
   Implementation Decisions with its reason, marked as yours. One that is
   dk's stays out of the body: after step 7, file it as a child question, a
   needs-dk bead (`bd create "<question>" --parent <epic> --labels needs-dk
   --description "<options; I recommend …>"`).
3. Choose the seam the tests will stand on before writing anything else: an
   existing seam before a new one, the highest one possible, one if it can
   be one. It is the first Implementation Decision.
4. Fill `assets/template.md`, every section.
   - Goal is the charter's Outcome in one or two sentences, ending with
     its `North Star measure: …` line, copied.
   - Requirements are what SPEC.md gains or changes when the epic ships,
     numbered after SPEC.md's last and worded as SPEC.md will read: each
     with a `So that:` line naming the North Star measure it moves, then
     its check. Each ends with its source: `(source: dk: <decision id>)`,
     `(source: dk said: "<quote>", <date>)` or `(source: mine)`. Only a
     `dk:` source makes a MUST; the rest is proposed until dk rules, so a
     passing remark does not harden into a rule he then reverses
     (decision 0ae5f010711e; SPEC.md R45). A `dk said:` quote is his
     words, read in his own message or transcript, with the date he wrote
     them. A plan step, a summary or your own earlier text is not dk, even
     when he let it stand: its source is `mine`, and a Given or criterion
     that carries it is marked as your proposal. When the epic closes, an agent
     opens a PR to SPEC.md holding those lines and nothing else, and it
     waits for dk.
   - Acceptance Criteria are plain sentences, one a line, each naming what
     anyone can check when every child is closed, as the task skill says
     (`../task/SKILL.md`, Good acceptance criteria). The why is the Goal's.
   - Givens hold each fact a child's builder would need that the repo
     does not state. An epic that changes a contract (schema, relations,
     SPEC, rules) searches for earlier choices on its topic, one short
     word at a time: `bd search "<word>" --status closed` (titles),
     `bd list --status closed --desc-contains "<word>"` (descriptions),
     `gh pr list --state merged --search "<word>"`, and `mnemd recall
     --kind reference/decision <word>` for the decision nugs that exist.
     It cites `Follows: <id>` or `Reopens: <id>` there, the id a nug's, a
     bead id or a PR number; a Reopens is a needs-dk bead, and the work
     waits for dk's ruling on the substance.
   - Each child task names the requirements it meets, so a part of the
     plan no requirement covers is a missing requirement. Run
     `assets/checklist-nfr.md` once and put each answer that applies in
     Implementation Decisions.
5. Words. The body's terms of art are the words every bead and PR under it
   will reuse, so each is one the nugbase defines. For each, `mnemd recall
   --kind reference/term <word>`: defined, use it in that sense; not
   defined, mint it, the word as its heading, one line saying what it is,
   and an Avoid: line of the phrases it replaces, which `sdlc ship` refuses
   on the lines a branch adds. It goes in the project's terms folder, where
   ship and the pre-push review read it, tagged `proposed`:

       printf '# <word>\n\n<definition>.\n\nAvoid: <phrase>, <phrase>\n' | mnemd capture --kind reference/term --path 'projects/dk/<repo>/terms/<word>.md' --meta project=<repo> --meta tags=<repo> --meta tags=project/<repo> --meta tags=proposed -

   Use the word at once; do not wait for dk. He endorses it in his own time
   by removing the tag, or questions it.

   A word already in SPEC.md or README is a term of art; a word used once in
   passing is not.
6. Title it by `../task/references/title.md`. Run `sdlc title --goal "<the epic's goal>" "…"` and
   fix once what it flags.
7. Create it and lint it:

       bd create --type epic --title "…" \
         --metadata '{"charter":"<nug id>"}' --body-file -
       bd lint <id>

   With a decision dk recorded, add `"decision":"<nug id>"` to the
   metadata. The engine reads the charter from metadata, never from the body.
   Fix what lint names; it requires `## Acceptance Criteria`.
8. Break it down now, in this session: one `/sdlc:task` per part of the
   plan, as the exemplar's second half shows; then run `sdlc`. The
   breakdown is Claude's: an epic found with no beads is broken down
   without asking dk. A body too thin to break down goes back to its
   charter (SPEC.md R3) with one question for dk.
