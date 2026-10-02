*Source: mattpocock/skills `skills/engineering/to-spec/SKILL.md`, its spec template (https://github.com/mattpocock/skills, v1.2.3, MIT), forked 2026-09-30. Changed here: the four headings every unit of work shares come first, under the names in `docs/layout.md`, One shape (its Problem is Why, its Solution is What, its Out of Scope is Not); What ends with a `North Star measure:` line; Testing Decisions names the seam; Further Notes is dropped; and Acceptance Criteria is added, which `bd lint` requires of an epic. Copy from the first heading down; drop each comment as you fill its section.*

## Why

<!-- The problem, as the person who has it would say it. What is true today, and what it costs. -->

## What

<!-- What will be true when the epic is done, as that person would see it. No file paths. -->

North Star measure: <!-- the one measure this epic moves, quoted from the project's North Star -->

## Not

<!-- What a reader might expect this epic to do that it does not, and where that work lives instead. -->

-

## Acceptance Criteria

<!-- What can be checked when every child is closed. Each line names something seen: a file, a command's output, a test. -->

-

## User Stories

<!-- A long numbered list covering every part of What. Each child task later cites the story it serves. -->

1. As <actor>, I want <feature>, so that <benefit>.

## Implementation Decisions

<!-- Decisions already made: the parts built or changed, their interfaces, contracts and schemas, and who decided and when. No file paths or code, which go stale; a snippet only when it states a decision more exactly than prose can. One pass over ../spec/assets/checklist-nfr.md: write a line for each item that applies. -->

-

## Testing Decisions

<!-- The seam the tests stand on: an existing one before a new one, the highest one possible, one if it can be one. Then what a good test here checks (behavior seen from outside) and the tests already in the repo that are like it. -->

-
