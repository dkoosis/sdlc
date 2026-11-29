# The map

**R1.** An epic MUST be in one of six stages, in this order:

```
Discover → Plan → Build → Test → Ship → Learn
```

So that: "dk's attention": one fixed map tells a session where each epic stands and which step moves it on.

**R2.** An epic MUST sit at the last stage in this table whose last column holds; the engine reads those facts and no others:

| Stage | Done when… | The epic is in it while |
|---|---|---|
| Discover | we know *why* | the epic has no goal |
| Plan | we know *what* and *how* | the goal is written; the epic has no beads |
| Build | it *works* | the epic has an open bead that is not deferred, with no open PR, or GitHub can't say where its open beads stand |
| Test | someone else *agrees* | the epic has open beads, each in an open PR, and one of those PRs is not ready to merge |
| Ship | it's *live* | the epic has open beads, each in an open PR ready to merge: not a draft, no conflict with main, CI green, no changes requested, no review due, not left for dk and not behind main |
| Learn | the next session can *carry on* | the epic has beads, and every one is closed or every open one is deferred |

So that: "dk's attention": the stage is read from facts the engine can see, so no one has to say it.

**R3.** An epic MAY move back a stage as well as forward: planning can send it back to discovery. The stage is read from the artifacts (R2) each time the report runs, and the engine MUST NOT store it anywhere: a stored copy and the facts disagree, and the map lies.

So that: "dk's attention": a stage read fresh each time cannot disagree with the facts and send a session to the wrong work.

Check: `TestNext` moves an epic back to build when its bead's PR is gone; `bd set-state` appears nowhere in `cmd/sdlc/`.

**R4.** The banner shows the stage the facts support and names work as the next step, never a stage to set. Where a step commits something hard to undo, dk MUST be asked first (decision rule 2).

So that: "dk's attention": the banner names work to do, and only a step hard to undo waits on dk.
