---
name: triage
disable-model-invocation: true
description: Settles one thing that waits on dk, or briefs him on it. A PR, a bead or a mnemd proposal that is not dk's to decide is acted on; the rest get a sitrep that ends in a recommendation. Use when dk presses ◎ in glance, or names a PR, a bead or a proposal and asks what to do with it.
---

`/sdlc:triage <ref>`: a PR number (`231` or `#231`), a bead id
(`sdlc-146`) or a mnemd proposal (`proposal 359`: the `proposal` field of
its nug under the vault's `_review/`).

1. Read it: `gh pr view <n> --comments` and what `sdlc` says the PR waits
   for; `bd show <id>`, its parent and its comments; for a proposal,
   `grep -l "^proposal: '<n>'" ~/nugbases/dk/_review/*.md` and the nug.
2. Ask each source, in this order, and stop at the first that settles it:
   - the North Star: the ★ line `sdlc` prints, and the nug
     `mnemd recall --kind project/north-star <repo>`;
   - the epic's goal: `sdlc` names the epic; `bd show <epic>` has its
     `Goal:` and the measure it moves;
   - dk's values and decisions: `mnemd recall <the question's words>`,
     `mnemd recall --kind reference/decision <words>`, closed beads
     (`bd search "<word>" --status closed` for titles, `bd list --status
     closed --desc-contains "<word>"` for descriptions), merged PRs
     (`gh pr list --state merged --search "<word>"`), and what dk said in
     the bead's comments or the PR's threads.

   A source settles it when the answer follows from it with no guess. When
   none does, you settle it, with the option you would recommend and your
   reason, unless it is dk's. A question is dk's only when it turns on his
   priorities, money, a message to a person, or lasting work he did not ask
   for (a new model, dependency, port, service or cost), or when its answer
   would reverse a decision of his or could not be undone. A proposal that deletes or rewrites something
   dk wrote, or reverses a decision of his, is never settled: it gets the
   sitrep.
3. Settled: act, then say in one line what was done and which source
   settled it, quoting its words, or your reason when none did.
   - a PR: answer what it asks dk, in its thread or in the body, then
     `sdlc merge <n>`. Merge takes it only when green and answered, and
     says otherwise why.
   - a bead: `bd close <id> --reason "<the answer and its source>"`, or
     `bd comments add <id> "<the answer>"` and `bd label remove <id>
     needs-dk`, so the work it held can go on. Decision 5351a9fab8af
     settles a deferred bead with no date or owner: close it, naming where
     its content now lives, or date it with a why.
   - a proposal: nothing acts on one. `mnemd-refine review` walks every
     pending proposal at a terminal and `--accept-all` takes them all;
     dk's tick on `accept` in the nug accepts, deleting the note declines,
     and the next garden pass reads either. So a proposal gets the sitrep.

   Before you act on, or recommend, stopping, cutting or removing
   something, or closing it as not worth it, test the cut. Give a fresh
   agent only the claim and where its evidence lives (the bead, the log,
   the test's own figures), not your reasoning, and tell it to refute the
   claim from that source. It returns one line, which goes in the bead's
   description: `Skeptic: stood | fell, <what it read>, confidence <n>%`.
   A cut that fell is not made or recommended. One that stood at about 75%
   on evidence the skeptic checked, make and report in one line; below
   that, say what you would need to know, and find it. Example: a sitrep
   would have cut the garden phases, since they failed most nights. The
   skeptic read `garden.jsonl` and found one cause, an expired login, so
   the cut fell:
   `Skeptic: fell, read garden.jsonl: every failure is one expired login, confidence 90%`.
4. Not settled: a sitrep of at most ~10 lines: what it is and what it
   waits on; what each source says, or that it is silent; the options and
   their tradeoffs; last, a recommendation. dk answers in chat; carry his
   answer out as in step 3. For a proposal, his yes is
   `mnemd correct --if-hash <h> --meta accept=true <id>` and his no is
   `mnemd delete <id>`.
