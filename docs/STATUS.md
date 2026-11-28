# Status and continuation report

Snapshot: 2026-11-25. Everything listed as working was executed on this machine (Apple Silicon, macOS 26 / Darwin 25.5, Go 1.27.0, Node 22.23.4, Python 3.13.5).

## Milestones
| # | Milestone | State |
|---|---|---|
| 1 | Repository and architecture | Done |
| 2 | Core loop and task state | Done: typed stages, checkpoints, pause/resume/cancel/approve, restart recovery |
| 3 | Providers and fallback | Done: 4 adapters + router; Groq/Gemini/Cohere verified against mocked wire formats only (no keys available) |
| 4 | Programming assistant and sandbox | Done: 9 executable languages + HTML/CSS validation |
| 5 | Browser agent | Done: 27 real-Chromium tests, benchmarks |
| 6 | Research | Done: live research against real web returned official docs with citations |
| 7 | SQLite memory | Done |
| 8 | Dashboard and API | Done; dashboard verified visually in EN and AR (RTL) against the live service |
| 9 | Reliability and launchd | Code and plists done and linted; **launchd agents not installed** (changes your login items; run `make install-service` when you want it) |
| 10 | Integration adapter and final testing | Done |

## Verified live (not mocked)
- **Ollama** (`qwen2.5-coder:3b`):
  - Fibonacci generation → sandbox test passed → stored as a verified solution.
  - Debugging `avg([])` → `ZeroDivisionError` root cause found, fix re-run successfully.
  - Live smoke test passed (`make test-live`).
- **Real web research** ("python asyncio TaskGroup"): 8 results, 3 pages read, answer cites docs.python.org (marked official) with retrieval timestamps.
- **Real Chromium** through the full agent: opened a lab page, clicked a delayed button, verified the DOM change.
- **Restart recovery, live:** a task stranded by a failed checkpoint write resumed from its checkpoint after `apexd` restarted, and completed.
- **Honest failure, live:** for the Arabic request "اكتب دالة بايثون تعكس النص" the small local model first misread the request. After the prompt fix it wrote a correct function but a wrong test expectation. The sandbox caught it, 2 repairs were attempted, and the task was reported as **failed**, not as success.

## Problems found during live runs, and fixed
1. **Disk full** (this Mac had ~1.3 GB free): SQLite returned `SQLITE_FULL` and a task was left `running`. Fixed with bounded write retries, `disk_free_mb` / `last_write_error` in `/health`, and `degraded` status below 512 MB. Resume-from-checkpoint was verified live.
2. **Step renumbering** after repair insertion violated `UNIQUE(task_id, seq)`, and the upsert did not update `seq`. Fixed by migration `002` and the upsert; a regression assertion was added.
3. The page-crash test hook hung on CDP `Page.crash`; it now waits for the crash event.
4. Actions cleared the observation cache, so incremental observation could not diff. Fixed.

## Known limitations (honest)
- **Cloud providers not exercised live:** no Groq/Gemini/Cohere keys were available. Their adapters follow each provider's documented API and are tested against local mock servers. Default model names (`llama-3.3-70b-versatile`, `gemini-2.5-flash`, `command-a-03-2025`) may need updating in `.env`.
- **Local model quality:** `qwen2.5-coder:3b` is small. Arabic understanding and test-expectation accuracy are limited. A cloud provider or a larger Ollama model will improve results; the verification loop prevents false "tested" claims either way.
- **TypeScript:** syntax-only validation (Node type stripping); no type checking (tsc is not bundled into the sandbox).
- **Sandbox:**
  - Memory limit is a polling RSS watchdog (macOS ignores `RLIMIT_AS`), so very fast allocations can briefly exceed it before the kill.
  - `sandbox-exec` is deprecated by Apple but functional on this OS.
  - On non-macOS, only rlimits apply.
- **Incremental observation** skips unchanged pages and returns diffs, but when something changed it re-collects the page (then diffs). It does not extract only the mutated subtree.
- **Browser:**
  - An in-flight Playwright action cannot be aborted mid-way by pause/stop; it completes or hits its timeout. Queued actions do stop.
  - The browser service's idempotency map is in memory. Across a browser-service restart, duplicate protection comes from the Go side (`tool_executions` + unknown-outcome approval).
- **Embeddings:** `embedding_metadata` exists, but similarity search uses FTS5/bm25; embeddings are not yet computed.
- **Research:** DuckDuckGo's HTML endpoint can serve bot checks, which APEX does not bypass (it falls back to Wikipedia). SearXNG is supported for heavier use.
- **Irreversible-action detection** is keyword-based (EN/AR) on visible labels. It errs toward asking, but cannot understand every UI.

## Next steps (suggested order)
1. Add cloud keys and run `make test-live`, then adjust model names if a provider returns `bad_request`.
2. `make install-service` when you want APEX running at login.
3. Compute embeddings via Ollama (`embeddinggemma` is already installed here) into `embedding_metadata` for semantic memory search.
4. LLM-planned browser steps for free-form instructions without quoted targets (currently only quoted `click "X"` / `type "v" into "F"` patterns are parsed deterministically).
5. Subtree-scoped incremental observation using MutationObserver records.

---

# Phase 2 status (2026-11-26) — continuation report

## Done (committed, tests passing: Go with -race, 26 Python, 43 Playwright)
- **Browser intelligence**:
  - Refs, region/table-row targeting, page type/state, dialogs, tables and menus.
  - Tabs, history, native dialogs, gated uploads/downloads, select/read text, targeted extraction.
  - OCR (macOS Vision) visual fallback, disconnect/reconnect, relevance-ranked compact observation, locator cache.
  - Autonomous planner (`browser.autopilot`, `internal/agent/autopilot.go`): deterministic levels 1–4 before any model call, approval-gated irreversible steps, evidence-based completion.
  - Real-browser integration tests: `tests/autopilot_integration_test.go`.
- **Programming**:
  - Egyptian/MSA normalization (`internal/planner/normalize.go`); 44/44 regression cases pass.
  - Assertion introspection in the sandbox; independent spec-derived tests (`llm.tests`); code-vs-test diagnosis in `llm.fix`.
- **Semantic memory** (`internal/semantic`, migration 003):
  - Hybrid retrieval, trust levels, difference check.
  - `docs/eval/MEMORY.md`: hybrid 100% top-1, 16/16 correct reuse, 0 wrong reuse. Tuned on that same 26-query set.
- **Router**: model metadata, context/cost limits, measured success per task type, difficulty, enable/disable, no fan-out of invalid requests, probes, `OLLAMA_EXTRA_MODELS`.
- **Long-running**:
  - Deadlines, heartbeats, failure classes and recovery policy (`internal/agent/failures.go`).
  - Disk hold with auto-resume, global pause/resume, bounded queue.
  - Chaos test `tests/longrun_test.go`: 8/8 scenarios pass.
- **API/dashboard**: `/insights`, `/resources`, `/pause`, `/resume`, provider enable/disable, browser disconnect/reconnect, semantic memory search; new dashboard panels.

## Not finished
1. **Live programming benchmark** (`go run ./cmd/apexeval programming`; set `APEX_EVAL_LABEL`, and `APEX_DISABLE_INDEPENDENT_TESTS=1` for the baseline run):
   - It stalled on task 2: an Ollama HTTP call stayed pending while Ollama showed idle. The goroutine dump is at `internal/providers` postJSON → Ollama.
   - Next: add a per-attempt `CallTimeout` (e.g. 150s) in the app's `RouterOptions`, then rerun both labels and `apexeval programming-report`.
2. **Provider comparison**: not run yet. Command: `APEX_EVAL_OLLAMA_MODELS=llama3:latest,dolphin-mistral:latest go run ./cmd/apexeval providers`.
3. **Live autopilot with Ollama**: integration tests use no LLM or a mock LLM; no live run yet.
4. **Docs**:
   - ARCHITECTURE/API/README do not describe Phase-2 features yet.
   - The OpenAPI spec lacks the new endpoints.
   - `make bench` after-numbers are in `docs/BENCHMARKS.md`; the baseline is in `docs/BENCHMARKS_BEFORE_PHASE2.md`. Complex-page observation went from 2.9 to 5.75 ms (richer output), and resolve stage improvements are in the server-side tables.
5. **Not implemented**: multi-file workspace editing/test running (`code.project`) and vision-LLM screenshot analysis.

## Supervised live checkpoint — 2026-11-28 (source versus sample output)

- Runtime uses `/private/tmp/apex-test-account-review` on `fix/test-account-review`, with the Desktop project's existing configuration/browser service. Protected Desktop working-tree changes and Downloads backup were not overwritten. Integrate this branch only after reviewing overlaps with that work.
- Observed failure: a random-program practice was answered with a constant copied from its illustrative output. Fixed explicit visible-reference extraction, source-requirement checks, and candidate priority before memory/model reuse. Correctness is never inferred from an identical random sample.
- A second observed defect removed reference lines merely because the starter contained them. Preserve those reference lines before the actual editor area. A complete visible reference now routes differing template blanks through full solve → sandbox → editor read-back → run → platform verification.
- Supported stochastic contracts: random(), randint(), uniform() numeric properties; the narrow, explicitly displayed random-condition/two-string-branch form. Required starter imports are preserved. Unsupported reference grammars remain unsupported; do not claim universal generalization or statistical proof from three samples.
- Only verified, non-assessment completion stores the general programming principle and official Python provenance in knowledge memory. This is an enforced programming principle, not an executable UI skill or model retraining. Assessment answer memory restrictions remain active.
- Executed checks: `go test ./internal/qureo ./internal/agent ./internal/tools` and race variants passed; real sandbox tests include Arabic/English references, changed random APIs, two branch alternatives, unsafe near-matches, fixed-output rejection, and verification-gated knowledge persistence.
- Live evidence: the incorrect random source was repaired and accepted; the following two-blank random-branch practice was accepted; APEX reused its approved completion-dialog skill and opened chapter 12 lesson 5 (`lecture/511012050`). Entire course completion is NOT claimed.
- Continue by inspecting `GET /api/v1/qureo/session` and observing the live page. Keep one APEX browser controller, inspect failures before retrying, do not reset progress, and never treat a `completed` session state alone as evidence that all course work is finished.
