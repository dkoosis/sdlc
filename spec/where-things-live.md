# Where things live

**R12.** The report MUST show as a banner, in the house palette:

- It MUST show at session start, after `/clear` and on demand.
- The whole report, on demand and in the session's context, counts the epic's beads as merged, in review and to build; the banner dk sees at session start does not (R51).
- At session start, the session's context MUST get the report and nothing else, except as R55 and the next four rules say.
- At the vault root, the ★ is `dk: daily brief`, linked to today's journal page, no ▶ step shows, and the context MUST also get the daily brief instruction.
- At the vault root and in the home dir, the context MUST also get each subject's Next line, one line apiece: the folder under `projects/` or `areas/`, the page's nug id, the Next's date and its first sentence, newest first, at most 14 under one heading that says how many of how many show. A face page, a page under `archive/` or `inquiries/`, a page with no Next and one `mnemd page-lines` cannot read in time is left out. The home dir's banner shows nothing, and with no Next listed the hook prints nothing there.
- The page's notes the context gets (R55) are its Read first links, each as a path or URL Claude can open, and its Owed by dk line, from `mnemd page-lines`; a page with neither adds nothing. dk's banner does not get them: the page holds them for him.
- In a folder bd does not track (R54), the banner MUST hold only its page's ★, its recap or Standing line (R51), its Next line (R52) and the Todo line, from `mnemd page-lines`, and the context those and the page's notes; nothing when it has no page.
- In a repo and in a folder bd does not track alike, under the ▶ lines, the banner MUST show `Todo: N`, linked to the RTM address on the page's Tasks line: N is the `owedCount` from `mnemd page-lines`, tasks tagged waiting left out. With no open task, or a count over 36 h old or missing, the line is left out, and when the page has a Tasks line the context says why.
- On the same line, after ` · `, the banner MUST show today's meeting for the subject's client, `14:00 Check-in with Acme`: the first line of the Schedule on today's journal page that holds, whole and in order, a name the page gives its client: its folder under `projects/`, the page's RTM tag, or a person its People line links to, by the name the link shows or the name of the person's nug. Part of a name, another subject's person, a person's name in lower case ("Jane" in "a plain jane salad"), or a person's name beside a word with a capital ("Jane" in "Jane Smith" or "Mary Jane"; the title's first word aside) is not a match. A Prep line, an italic line or a done one (✓) is not a meeting. With no such line or no journal page, the meeting is left out, and the line too when there is no Todo count.
- The banner dk sees MUST NOT name a bot's bench, or the leftover branches and worktrees besides main and the session's own: the session's context MUST get each, on every session start while it holds, and the agent handles it.
- The banner and the session's context MUST NOT list a rule line, and a PR MUST NOT become an item of its own in dk's review queue. Once a week at most, a session start MUST start, in the background, one digest of the PRs merged to main since the last digest that change a rule line in `SPEC.md` or `AGENTS.md`, in every repo a session has started in (`rules.seen` in sdlc's state directory). A model reads them, drops each change dk would not notice in his sessions, and writes for each of the rest one plain sentence of what he will see differently and why, with no rule number, bead id, file name or coined term, linked to its PR. The digest is one item in dk's review queue (`logs/review` in the vault, filed with `mnemd-refine ask`); it asks nothing of each change, which is merged, and says: "If any of these is wrong, say so in a session and an agent will undo it." With no change kept, it files nothing. Each run of the digest first deletes each digest question dk has answered (`mnemd-refine answers --filer sdlc --clear`); one he has not touched stays. A declined one asks for an undo: its title and his reason are recorded before it is deleted, and the next session start's banner shows him both, once. A digest that fails, or takes over 15 minutes, files nothing and marks nothing seen; the next session start names the failure in the session's context and tries again. A repo whose rule PRs it cannot read, while it reads another, is skipped and left unmarked, so it does not hold back the others; the session's context names it until next week's digest reads it (`REVIEWERS.md`, Rating, says why dk reads rules after the merge).

So that: "dk's attention": every session starts with the report and nothing else, and dk learns, in a minute a week, what changed in how Claude works for him, in words he reads cold, and is never asked about a change he would not notice.

Check: `TestBanner`, `TestScenarioAnsweredQuestionIsNoWork`, `TestScenarioBannerRules`, `TestReviewQueueContract`, `TestScenarioBannerAsideForAgent`, `TestHookSplitsReport`, `TestHookWithoutBeads`, `TestScenarioBannerFromPage`, `TestPageLinesContract`, `TestScenarioVaultOpensOnDailyBrief` and `TestScenarioStartListsNext`; `hooks/hooks.json` runs it at SessionStart; `bin/sdlc` prints it on demand.

**R13.** The North Star MUST be found through mnemd by kind and project: the nug of kind `project/north-star` whose `project` is the repo's name. The banner MUST show the ★ R53 picks: the nug's headline, linked to the nug in Obsidian, or the star `mnemd page-lines` reads from the folder's page, linked to the page; without either, `north star missing!`. Under a nug's headline it MUST show, in plain weight inside the same marked block, the paragraph between the ★ line and the next heading, when there is one. A repo with no nug still gets the step that drafts one, whatever its page shows.

So that: "dk's attention": every session starts aimed at the same goal, read from the vault, in every folder, and a folder with no goal shows the gap.

Check: `TestBanner`, with mnemd faked; `TestScenarioBanner` and `TestScenarioBannerFromPage`; the first line of `bin/sdlc`.

**R51.** At session start the banner dk sees MUST say, in this order: what the work is for, the ★ (R53); where the last session left it, the recap, or the subject page's Standing line when there is none, its first sentence with its date, as "Standing (MM-DD): …", in a repo and in a folder with no beads alike; and the next step on one line, as what sdlc saw and what follows from it: the stage, the facts the rule matched, an arrow and the step (R52). Then one line, holding only the parts that hold, joined by " · ": "Todo: N", read from RTM filtered to the subject in a repo and a nugbase folder alike, a link to those tasks, and the subject's meeting today from today's journal page (R12 says how each is read). It MUST NOT show the epic's counts, a list of PRs or beads, or the branch line. The vault root keeps its daily brief (R12) (source: dk: be146010a858).

So that: "dk's attention": dk reads the banner, which he did not while it listed the facts.

**R52.** The report MUST print each step on one line, `▶ <stage> · <facts>  →  <step>`: the stage it serves, the facts of the work that the rule matched, worded as what is so and not as a reason, then the step. No separate why line. In a repo the banner's ▶ lines MUST be the steps the report proposes, word for word. In a folder with no beads the facts MUST name the subject's page and the date of its Next line, and the step is that line; the engine MUST NOT read a stage from a page (R3, R24) (source: dk: be146010a858; the one-line form: dk approved it as the banner's words; the page's line and its date: mine).

So that: "dk's attention": every session opens on a step dk can check against the state he believes the work is in, and a step read from a page is not taken for one read from facts.

**R53.** The ★ MUST be the headline of the subject's North Star nug when it has one (R13), else the line that starts with `★ ` directly under the title of the subject's page, else the page's Goal bullet. In a folder bd does not track the banner reads its page alone, and at the vault root the ★ is the daily brief (R12) (source: dk: be146010a858).

So that: "dk's attention": every session starts aimed at one goal, written once.

**R54.** The banner MUST show in every subject's folder: in a nugbase folder its page is the nearest `_index.md` at or above the session's folder, and in a repo it is the twin folder's. A repo bd does not track still gets the banner when it has a page (source: dk: be146010a858).

So that: "dk's attention": work with no code opens the same way.

**R55.** At session start the session's context MUST get the report (R12), and the subject page's read-first links and who owes what (source: mine).

So that: "dk's attention": Claude names what dk does not see and reads first what the page says to.
