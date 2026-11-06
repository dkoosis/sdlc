*Source: the body of sdlc epic sdlc-4na (dk, 2026-10-18; decision cd3e1d8d4f05: the body is for Claude, the title for dk). Before it, mattpocock/skills `skills/engineering/to-spec/SKILL.md`, its spec template (https://github.com/mattpocock/skills, v1.2.3, MIT), forked 2026-09-30; its Problem, User Stories and Testing Decisions are dropped here: the Requirements say what, and the seam is an Implementation Decision. The charter and the decision are bd metadata, not lines in the body. Copy from the first heading down; drop each comment as you fill its section.*

## Goal

<!-- The charter's Outcome in one or two sentences: what dk can do or see when this is done, in the present tense. -->

North Star measure: <!-- the one measure this epic moves, quoted from the project's North Star -->
Target: <!-- the measure's value when the epic is done, against today's, and the command that reads it; drop the line while the measure is not instrumented -->

## Requirements

<!-- What SPEC.md gains or changes when this ships: each numbered after SPEC.md's last, worded as SPEC.md will read, with a So that: line naming the North Star measure it moves and its check; (adds) for a new rule, (changes R<n>) for one it rewrites. When the epic closes, an agent opens a PR to SPEC.md holding these lines and nothing else, and it waits for dk. -->

- R<n> (adds). … MUST …
- R<n> (changes R<m>). … MUST …

## Not

<!-- What a reader might expect this epic to do that it does not, and where that work lives instead. -->

-

## Acceptance Criteria

<!-- What can be checked when every child is closed. Each line names something seen: a file, a command's output, a test; and ends in a short "so that …" naming the North Star measure it moves. bd lint requires this heading. -->

-

## Givens

<!-- Each fact a child's builder would need that the repo does not state: the charter's and the decision's nug ids, what dk decided and when, what the engine reads today, which other repos use the result. -->

-

## Implementation Decisions

<!-- Choices made here that are easy to change, marked as yours: the seam the tests stand on (an existing one before a new one, the highest one possible), the parts built or changed, the terms minted. One pass over checklist-nfr.md, beside this file: a line for each item that applies. A choice hard to undo or spending money is a child question, not a line here. -->

-
