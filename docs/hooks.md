# Hooks on this machine

Every Claude Code hook enabled on dk's machine, from `~/.claude/settings.json`
and each enabled plugin's `hooks/hooks.json`, with what it costs and what it
caught. dk said yes to each verdict on 2026-10-04.

Counted on 2026-10-03 from 14 days of transcripts (the `hookEvent`
attachments in 953 files). A hook that runs and says nothing is mostly not
logged, so a count is a floor; `≤` is the number of tool calls the matcher
saw. Time is per call, and only for hooks that only read. Hooks on one event
run in parallel, so the cost of a hook is noise and false refusals, not time.

| From | Event, matcher | What it does | Time | Fired; refused or spoke | Verdict |
|---|---|---|---|---|---|
| settings | SessionStart; UserPromptSubmit | `tool-dashboard-gh-refresh.sh` writes the gh counts the status line shows | not measured | not recorded | keep: the status line reads it |
| settings | PreToolUse, all but Read, Grep, Glob | `loto hook pre` takes the lock on an edited path and records the tree's state | 62 ms | 20,430; 0 refusals, about 1,213 drift reports | keep: the only hook that takes the lock |
| settings | PostToolUse and PostToolUseFailure, same matcher | `loto hook post` records the state after | 14 ms | 703; 0 | keep: pairs with pre |
| settings | PostToolUse, Bash | `dispatch-posttool.sh` refreshes the gh counts after a gh command | not measured | ≤17,016; spoke 7, blocked 2 | keep: the status line stays true |
| settings | PostToolUse, Edit or Write | `format-on-edit.sh` runs gofmt, shfmt and shellcheck | not measured | ≤834; 63 shellcheck refusals | keep: 63 faults caught at the edit |
| settings | UserPromptSubmit | `view-prompt-memory.sh` offers mnemd notes that match the prompt; its source is mnemd's `adapters/clients/claude-code/hooks/`, installed by mnemd's `make install`, and mnemd's `make check` grades what it offers (scripts/offer-gate) | 140 ms | 2,973 offers on about 3,978 prompts | keep: it is how a session recalls |
| settings | Stop | `deep-links.py` blocks a reply that names a nug or bead with no link | not measured | 18 blocks | keep |
| settings | SessionEnd | `mnemd-feed-index.sh` reindexes mnemd | not measured | not recorded | keep: off the tool path |
| sdlc | SessionStart | `sdlc --hook` prints the banner | not measured | 74 | keep: it is the report |
| sdlc | PreToolUse, Read, Grep or Bash | `sdlc guard` refuses a command that would print a secrets file | 7 ms | ≤18,064; 3 refusals, 2 of them false | keep: a printed secret cannot be undone. The false match was fixed in PR 71 |
| loto | PreToolUse, Edit, Write, MultiEdit, NotebookEdit or Bash | `gate-file-lock.sh` checks the lock on what a call writes, Bash writes included | 52 ms | ≤17,850; 0 refusals | keep: the only check on a Bash write |
| loto | SessionEnd | `tool-session-end.sh` releases the session's locks | not measured | not recorded | keep |
| boot | SessionStart | `review-queue-alert.sh`, `recent-sessions.sh`, `session-start.sh` (the snipe note) | not measured | 156, 237, 115; each spoke | keep |
| boot | UserPromptSubmit | stamps the prompt with the time | 7 ms | 3,978 | keep |
| boot | UserPromptExpansion, seven commands | `command-flash.sh` shows git, bd and loto state before the command runs | not measured | 109 | keep |
| boot | PreToolUse, Bash | `bd-show-guard.sh` nudges when `bd show` dumps several beads | 16 ms | ≤17,016; 108 nudges before its fix (cc-plugins PR 332) | keep |
| boot | PreToolUse, Grep | `grep-nudge.sh` suggests snipe for a symbol search | 22 ms | 7 Grep calls; 0 nudges | remove: it never spoke. cc-plugins PR 346 |

Already removed, 2026-10-01: `dispatch-pretool.sh` (its table had no
PreToolUse rows) and the read-before-edit plugin (Claude Code refuses an Edit
of an unread file itself).

The two loto hooks do not cover each other. `loto hook pre` acts only on an
edited file's path and never reads a Bash command; `gate-file-lock.sh` also
finds what a Bash command writes (`sed -i`, redirects, `tee`, `cp`, `mv`,
`rm`) and blocks on a peer's claim of a directory.

To count again: list the hooks from the two sources above, then count
`hookEvent` attachments in `~/.claude/projects/*/*.jsonl` by hook name.
