---
name: charter
disable-model-invocation: true
description: Grills dk and writes an epic's charter. It states the problem, the outcome and the North Star measure it moves, who and what it affects, its constraints and open questions. Use before an epic is planned.
---

Stored in the vault as a nug of kind `project/charter`, placed in the `charters/` folder of the project it
serves. It is written for dk; the epic bead, written for Claude, carries its
nug id as `charter` metadata. The template is `assets/template.md`; the exemplar is
`references/exemplar.md`.

1. Read the exemplar and the project's North Star (`sdlc` prints its
   headline).
2. Grill dk, one question at a time, in the template's order. With each
   question give the answer you would recommend and why, from the
   conversation, the repo and prior decisions; dk confirms, corrects or
   rejects it. If the repo or the vault can answer a question, look it up
   instead of asking. Follow each answer down until it is settled or named as
   open.
3. Stop when every section has an answer dk confirmed. The grilling ends in
   one of three ways; say which:
   - a charter: go on to step 4;
   - an inquiry, when a question needs research before anyone can plan
     (`/mnemd:inquiry`);
   - nothing, when the work does not serve the North Star.
4. Fill `assets/template.md`. Keep it short enough to read in a minute: the
   why and its bounds, no plan, no acceptance criteria. The measure is quoted
   word for word from the North Star.
5. Show dk the draft; write it once dk approves:

       mnemd capture --kind project/charter --meta "name=Charter: <epic title>" \
         --meta project=<repo> < charter.md

   It prints the nug id.
6. Write the epic with `/sdlc:epic`; it sets the epic's `charter` metadata
   to that id.
