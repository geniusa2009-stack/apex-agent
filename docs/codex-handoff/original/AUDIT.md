# Phase 3.1 pre-change audit

Reviewed the Phase 3 Go engine, SQLite driver/repository/migrations, collector,
search, AI/context selection, API/security, browser sidecar/extractor/policy,
dashboard source and compiled assets, tests, setup/evaluation/profile scripts,
configuration and handoff documentation before application source changes.
Archive SHA-256 is recorded in input-archive.sha256. Attached handoff documents
are reference material; the user's Phase 3.1 request defines the task.

Baseline on Darwin arm64, Go 1.27.0, Node 22.23.4:
- `go test ./...`: PASS with loopback enabled. Sandbox-only invocation failed
  because httptest could not bind; this is an execution restriction.
- `go vet ./...`: PASS.
- Official pinned npm dependencies installed after retry outside network sandbox.
- Official Playwright typecheck: FAIL, server.ts uses innerText on Element.
- No listening CDP endpoint at 127.0.0.1:9222, no QUREO URL/session supplied,
  no GEMINI_API_KEY in task environment. These are not verified integrations.

Findings:
1. Extractor computes exercises but omits them from returned frame data.
2. Detached clone innerText falls back to textContent, losing paragraph breaks;
   hidden rendered nodes are not reliably excluded. pre/code selection duplicates
   nested blocks, and trim() can remove leading Python indentation.
3. No verified QUREO-specific content readiness, lock detection or navigation
   adapter. Exact-origin access alone is not evidence a page is a lesson.
4. Browser checks availability only before frame reads; navigation during reads
   can mix source identity and contents. Stability timeout currently succeeds.
5. Query/hash stripping protects session tokens but can collapse SPA lesson IDs;
   actual routing must be inspected before collecting multiple such lessons.
6. Collector passes no curriculum order. Lesson rows sort by insertion ID.
   Expected manifest can record order separately; never infer it from tab order.
7. Prerequisite endpoint checks exact text and both labels, but co-occurrence
   does not prove direction. No recorded human-review status. Human review is
   required for every candidate relationship in Phase 3.1 evaluation.
8. Topic/concept deduplication uses slugs, not semantic equivalence; punctuation
   can cause collisions and synonyms can remain duplicates.
9. AI grounded=true means retrieved context was provided, not independently
   verified factuality. References contain lesson identity, not passage evidence.
   Token counts are explicitly estimates; latency includes pacing/retries.
10. Mastery reads practice_attempts only with Beta(1,1) smoothing; outcomes are
    self-reported. Generated questions alone do not establish mastery.
11. Existing retrieval evaluation has five synthetic lessons/four questions;
    existing AI evaluator checks keywords/reference presence, not entailment.
12. Storage profile covers local synthetic workloads, not complete pipeline.
    No real bottleneck can be claimed yet.

Preserve the REST path, collection controls/recovery, exports, source/AI
separation, graph/coverage/progress and bounded concurrency. Add evidence and
regression tests around demonstrated defects. No semantic retrieval tuning is
justified without the requested real corpus and relevance judgments.
