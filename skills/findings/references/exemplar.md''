# Exemplar — a PR whose findings were each answered: snipe #252

*Copied from sdlc-old `exemplars/test/reference-exemplar-answered-findings.md`, frontmatter dropped.*

**Why this one:** of the reviewed PRs merged across sdlc-old, snipe, mnemd, itzy, loto and fo, it is the smallest complete set: four findings from a reviewer who is not the author, four replies in the finding's own thread, and every reply takes one of the three answers. Three are fixed, each with a commit and a test that fails without the change. One is a true finding filed as a bead, with the reason it is out of this PR's scope. None is argued away or ignored.

*Source: snipe PR #252, `feat(embed): fold package narrative and callers into embedded symbol text (sn-6wv)`, merged 2026-09-21; review by `chatgpt-codex-connector`, replies by the author in each inline thread. Harvested 2026-09-21 (sd-knjr.11). Findings trimmed to their first paragraph and badge markup dropped; replies unchanged. For the third answer, wrong: reason, see sdlc-old #692 in nugbase `projects/dk/sdlc/playbooks/test/guide-answered-findings.md`.*

---

### Finding 1 — P1, `cmd/index.go`: trigger a rebuild for the new embedding-text generation

> When upgrading an existing index whose source and build inputs are unchanged, `trySkipIndex` returns before this code, while `ComputeFingerprint` explicitly excludes the snipe version and this change adds no embedding-input generation marker. As a result, `snipe index` reports the index as current and preserves the old name/signature/doc-only vectors, so existing users do not receive the advertised package/caller enrichment unless they discover and run `--force`; add a one-time invalidation/backfill mechanism for this payload change.

**Reply — fixed:**

> **Accepted.** Confirmed in the code: `computeCombinedHash` excludes the snipe version and nothing marked the shape of the embedding text, so `trySkipIndex` would call an upgraded index current and keep the old signature-only vectors. Fixed in 89736b4: `embedInputGen` ("2") now joins the combined hash, so every existing index rebuilds and re-embeds once. `TestCombinedHashInvalidatesPreEmbedInputGenIndexes` fails without the change.

### Finding 2 — P2, `cmd/embedtext.go:45`: refresh callee embeddings after incremental graph changes

> When an ordinary incremental update adds, removes, or renames a caller, `runIncrementalIndex` updates the call graph and returns before embedding generation, while embeddings for unchanged callee files remain preserved. For example, adding `runHeal -> Save` in another file leaves `Save` embedded with its previous `called by` context indefinitely; this new cross-symbol dependency requires re-embedding affected callees (and similarly package members when their narrative changes) or forcing a full embedding rebuild.

**Reply — filed:**

> **Accepted as a true finding; declined for this PR.** Verified: `generateEmbeddings` and `startBatchEmbeddings` are called only from the full-index path (cmd/index.go:347, :356). `runIncrementalIndex` never embeds anything, so a new symbol gets no vector at all and an edited one keeps its old vector. That gap predates this PR, which widens what goes stale (caller context) without creating the mechanism. Fixing it means deciding when and how much an incremental update may embed (cost and latency), which is a separate design call. Tracked as sn-1ewy with acceptance criteria covering this exact case. The P1 fix above means upgraded indexes still get one full re-embed.

### Finding 3 — P2, `cmd/index.go`: skip building context when embeddings are disabled

> During every full reindex with `--embed-mode=off` or without embedding credentials, `resolveEmbedMode` selects the disabled case, but this line still builds symbol lookup maps, per-callee deduplication maps, caller slices, and sorted caller lists over the entire call graph before discarding them.

**Reply — fixed:**

> **Accepted.** `buildEmbedContext` ran before the mode switch, so `--embed-mode=off` and no-credentials runs paid for the lookup maps and caller lists and then threw them away. Fixed in 89736b4: the context is built inside the batch and realtime cases only. I also renamed the realtime count variable that shadowed `ec`.

### Finding 4 — P2, `cmd/embedtext.go:35`: exclude test-only package docs from embedding narratives

> When a production package has no package comment but a same-package `_test.go` file does, indexing with `Tests: true` causes `ExtractPackageDocs` to return that test comment, and this loop folds it into every production symbol's embedding.

**Reply — fixed:**

> **Accepted.** Reproduced: with `Tests: true`, `extractPackageDoc` took the first non-empty file comment from any file, including `_test.go`, so a test comment became every production symbol's package narrative. Fixed in 89736b4: `_test.go` files are skipped. `TestExtractPackageDocs_SkipsTestFiles` covers a test-only comment (ignored), a non-test comment beating a test comment, and `doc.go` still winning; it fails without the change.
