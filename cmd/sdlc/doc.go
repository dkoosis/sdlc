// How a PR's review level is rated.
//
// The function rate gives each PR a level (high, medium, low or none) and a
// reason; rated writes them as the commit status "sdlc/review". For a high or
// medium PR, reviewer picks a bot already asked, else one under its quota's
// pace, and for a high PR with none, any bot not benched; a low PR keeps its
// pre-push review, and a none PR needs only green CI. The level
// reads four inputs: the rule lines changed in SPEC.md and AGENTS.md (function
// rules; Check lines, examples and the preamble do not count); whether a
// dk-only path is touched (dkReviews: CLAUDE.md, .claude/, hooks/, bin/sdlc,
// Makefile, .golangci.yml, .github/, and docs/module-map.yaml unless the
// change only adds leaf entries); snipe's 0-1 risk score (function score), nil
// when the change cannot be scored; and the code lines added plus removed
// (codeLines), with whether any test file loses lines (cutsTests).
//
// The first step that matches decides:
//
// 1. Changed rules, or a dk-only path, rate high.
//
// 2. No code lines and no deleted test lines rate none.
//
// 3. Changed code with no score rates medium.
//
// 4. A score of at least 0.50 (constant high) rates high.
//
// 5. A score of at least 0.25 (constant medium) rates medium.
//
// 6. Under 25 code lines (constant small) and no deleted test lines rate none.
//
// 7. Anything else rates low.
//
// Deleting test lines never rates none.

package main
