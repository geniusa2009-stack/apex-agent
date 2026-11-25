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
