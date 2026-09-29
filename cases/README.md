# cases/ — the specification

Cases are the specification for the routing table (assignment.md §8). Each
case is one JSON file here:

```json
{
  "snapshot": {},
  "expect": "ready_for_evaluation",
  "source": {
    "repo": "github.com/dkoosis/sdloop",
    "ref": "<commit or task id>",
    "note": "what happened and why this is the right next action"
  }
}
```

- `snapshot` decodes strictly into `sdlc.Snapshot`: an unknown fact fails the test.
- `expect` is the action the table must return.
- `source.repo` must be listed under `development` in `sources.json` and never
  under `benchmark_reserved`. The benchmark suite is held out, and a case taken
  from it invalidates the result.

Tests in `internal/sdlc/cases_test.go` enforce, on every `make check`:

1. every case routes to its `expect`;
2. every rule (work and escalation) is required by at least one case;
3. every case's source is a registered development repo.

Rules of the corpus (§8, §20):

- A new rule arrives in the same commit as the case that forced it.
- Delete any rule that no case requires.
- A wrong answer is saved as a case. It does not get its own new rule. Facts or
  rules change only when repeated cases expose the same missing concept.
- Case labels are design assertions, not ground truth. The benchmark decides
  whether they help.
