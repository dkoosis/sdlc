# cases/

Cases are the specification for the routing table (assignment.md §8). Each
JSON file holds one case:

```json
{
  "snapshot": {},
  "expect": "ready_for_evaluation",
  "source": {"repo": "github.com/dkoosis/sdloop", "ref": "<commit or task>", "note": "what happened"}
}
```

`internal/sdlc/cases_test.go` checks that every case routes to `expect`,
that every rule is required by some case, and that every `source.repo` is
listed in `sources.json`. Only development repos go in `sources.json`; the
benchmark suite is held out. dk owns that list.

A new rule lands in the same commit as the case that forced it. A wrong answer
becomes a case, not a rule.
