# Hooks

**R60.** Before each tool call, `sdlc --hook delegate` (a PreToolUse hook in `hooks/hooks.json`) MUST tell a lead session on Fable that has made eight or more tool calls since dk's last prompt, none of them an Agent call, once a turn: "You run on Fable, the costliest model, and made 8 tool calls this turn without an Agent call. If more than two calls remain, hand them to a background agent: Sonnet for mechanical work, opus for prose, design and nug edits." with its count of calls in place of 8 (source: dk, 2026-11-18: "don't burn Fable tokens for routine work"; sdlc-6q05):

It MUST also tell such a lead, once its tool results since dk's last prompt total 40,000 bytes or more with no Agent call: "Tool results this turn have put 52 KB into your context with no Agent call. Hand the remaining reading to one background Sonnet agent and ask for a report of 30 lines or fewer." with its kilobytes in place of 52 (source: dk, 2026-12-04: "you will NOT drown in reads in order to get oriented"; sdlc-cdfz). A turn gets one of the two lines at most, whichever comes first.

- The lead's model is that of its last assistant entry. A turn starts at dk's prompt; a task-notification, another session's message or a compaction's summary does not start one. A subagent's entries, its results and a call a subagent makes, count for nothing. A result's bytes are the text of the `tool_result` blocks in the lead's own user entries.
- It never blocks a call: on a missing or unreadable transcript, a bad line or any error it prints nothing and exits 0.

So that: "cost": routine chores run on Sonnet or opus, not on Fable, where the prose rule alone did not hold; and a few bulky reads, under eight calls, do not fill the lead's context.

**R75.** Each time a turn ends, `sdlc --hook wip` (a Stop hook in `hooks/hooks.json`, 5-second timeout) MUST save the uncommitted files of the worktree it runs in, untracked ones too, to `refs/wip/<branch>`, when that worktree is in `.claude/worktrees/` of its main checkout and on a branch (source: Claude recommended "Work in progress cannot be lost"; dk approved filing it, 2026-11-28; sdlc-6z12.4):

- It works locally, with no network, and pushes `refs/wip` nowhere. It saves the index too, so a staged version that differs from the worktree's is kept. A save whose files and index match the last save adds none; a new one has the last as a parent, and a save made meanwhile is never overwritten.
- It leaves the worktree's files and index as it found them. A save that fails (a nested repo, an unmerged index, a ref it cannot update, a folder that is no repo) changes nothing. It prints nothing and exits 0.
- A save does not keep a worktree, or a `*-wt*` clone, from `sdlc health`'s clutter check: only files not on GitHub do.

So that: "dk's attention": a session that dies loses nothing, and no one rebuilds lost work.
