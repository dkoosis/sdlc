# sdlc evals

Cases for `claude plugin eval . --ablation none` from the repo root. Each
`route-<skill>` case gives a prompt in dk's words that one unlisted sdlc skill
should handle, and checks that sdlc:help routes it there (cc-plugins ccp-78v8.8).
The `leaf` grader matches the skill's name at the start of the reply; `fired`
checks that a skill loaded. spec and simplify have no case: spec has not run in
60 days, and `sdlc ship` runs simplify itself.
