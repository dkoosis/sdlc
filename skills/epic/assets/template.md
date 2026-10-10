*Source: mattpocock/skills `skills/engineering/to-spec/SKILL.md`, its spec template (https://github.com/mattpocock/skills, v1.2.3, MIT), forked 2026-09-30. Changed here: the three headings every unit of work shares come first, under the names in `docs/layout.md`, One shape: Goal (new: the finished state, written working backwards, with the `North Star measure:` line), What (its Solution, ending with a `Not:` line that replaces Out of Scope, and a `Spec:` line, new) and Acceptance Criteria (added; `bd lint` requires it). Its Problem follows as Today. Testing Decisions names the seam; Further Notes is dropped. Copy from the `Brief:` line down; drop each comment as you fill its section.*

Brief: nug <!-- the brief's nug id (/sdlc:brief) -->

## Goal

<!-- The brief's Outcome in two or three sentences: what it looks like when this is done, in the present tense, as the person who benefits sees it. -->

North Star measure: <!-- the one measure this epic moves, quoted from the project's North Star -->

## What

<!-- What will be true when the epic is done, as that person would see it. No file paths. -->

Not: <!-- what a reader might expect this epic to do that it does not, and where that work lives instead -->

Spec: <!-- what SPEC.md gains or changes when this ships: adds …; changes R<n> …; or none. When the epic closes, this line becomes a PR to SPEC.md that waits for dk. -->

## Acceptance Criteria

<!-- What can be checked when every child is closed. Each line names something seen: a file, a command's output, a test. -->

-

## Today

<!-- How things stand now, and what that costs. Short: it is the gap the Goal closes. -->

## User Stories

<!-- A long numbered list covering every part of What. Each child task later cites the story it serves. -->

1. As <actor>, I want <feature>, so that <benefit>.

## Implementation Decisions

<!-- Decisions already made: the parts built or changed, their interfaces, contracts and schemas, and who decided and when. No file paths or code, which go stale; a snippet only when it states a decision more exactly than prose can. One pass over ../spec/assets/checklist-nfr.md: write a line for each item that applies. -->

-

## Testing Decisions

<!-- The seam the tests stand on: an existing one before a new one, the highest one possible, one if it can be one. Then what a good test here checks (behavior seen from outside) and the tests already in the repo that are like it. -->

-
