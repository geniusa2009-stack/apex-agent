# APEX architecture

```
              ┌──────────────── Dashboard (React, dashboard/) ───────────────┐
              │   REST /api/v1/*   +   WebSocket /api/v1/events               │
              └───────────────────────────────┬──────────────────────────────┘
                                              │
┌─────────────────────────────── apexd (Go, cmd/apexd) ──────────────────────────────┐
│ api ── agent loop ── planner                                                         │
│          │   OBSERVE → UNDERSTAND → PLAN → SELECT → ACT → VERIFY → REFLECT → STORE   │
│          ▼                                                                           │
│        tools.Registry  (schema-validated, permission levels, timeouts, audit, dedupe)│
│          ├─ browser.*  ──HTTP──► browser-service (TypeScript + Playwright, :7071)    │
│          ├─ code.*     ──exec──► python/apex_exec (sandbox-exec + rlimits)           │
│          ├─ web.*, research.gather ─► research (DuckDuckGo/Wikipedia/SearXNG + fetch)│
│          ├─ llm.*      ──────────► providers.Router (Groq, Gemini, Cohere, Ollama)   │
│          ├─ fs.*       (PathGuard: workspace only)                                   │
│          └─ memory.*, task.*, metrics.get                                            │
│ memory (SQLite: tasks, steps, observations, tool executions, solutions, knowledge,   │
│         sources, metrics, provider health, audit, learning; FTS5 search)             │
│ security (secret redaction in logs, path guard, risk policy) · metrics (p50/p95/p99) │
└──────────────────────────────────────────────────────────────────────────────────────┘
```

Three processes, three languages, each with one job:

| Component | Language | Why |
|---|---|---|
| `apexd` | Go | Orchestration, state machine, API, persistence, concurrency. One static binary. |
| `python/apex_exec` | Python | AST validation and sandboxed execution. Spawned per call: untrusted code never runs inside `apexd`. |
| `browser-service` | TypeScript | Official Playwright API, run directly by Node ≥ 22.18 type stripping (no build step). |

No other infrastructure: no queue, no Redis, no Docker. SQLite in WAL mode is the only state.

## The agent loop (`internal/agent`)

Every stage is a separate function with typed input and output (`types.go`):

| Stage | Function | Output |
|---|---|---|
| OBSERVE | `stageObserve` | `ObserveOutput`: progress, live browser state for browser steps |
| UNDERSTAND | `stageUnderstand` → `planner.Understand` (+ `planner.Refine` if confidence < 0.6) | `planner.Understanding`: intent, natural language (ar/en), programming language, code, URLs, parsed browser actions, constraints |
| PLAN | `stagePlan` → `planner.Build` | `planner.Plan`: strategy, concise decision summary, typed steps with `Verify` postconditions and `From` references to earlier outputs |
| SELECT TOOLS | `stageSelect` | `SelectOutput`: resolved and schema-validated args, action fingerprint, or `Blocked` reason |
| ACT | `stageAct` → `tools.Registry.Execute` | `ActOutput` |
| VERIFY | `stageVerify` | `VerifyOutput`: pass/fail with evidence (exit code + stdout, HTTP status, browser postcondition, …) |
| REFLECT | `stageReflect` / `repairFor` | `ReflectOutput`: `continue`, `retry` (transient errors only, bounded), `repair` (new steps, changed strategy), `skip` (optional steps), `fail`, `await_approval` |
| STORE | `save`, `saveStep`, `storeMemory` | Checkpoint before and after every action; solutions and knowledge at the end |

What gets stored for audit: decisions, plans, tool calls, observations and evidence (`observations` and `tool_executions` tables). No hidden chain-of-thought is stored or requested.

### Not repeating failed actions
Each tool call has a fingerprint: tool plus canonical args. A failed fingerprint is never re-run unless the failure was transient (timeout, browser disconnect) and the retry budget remains. Repairs must change something: new code from `llm.fix`, a different locator strategy, or a stricter output format. If the model returns identical broken code, the run is refused, the refusal is recorded, and the task fails honestly. See `TestIdenticalFailedActionIsNotRepeated`.

### Task states and restart safety
`queued → running → (paused ↔ resuming) → completed | failed | cancelled`.

- Checkpoint (`tasks.checkpoint`) holds the plan, per-step state, cursor, outputs, failed fingerprints and provider usage. It is written **before** each action and after each decision.
- Graceful shutdown leaves running tasks as `resuming`; they continue on the next start.
- After a crash, a step found `in_progress` is handled as follows:
  - idempotent tool → re-run;
  - non-idempotent tool (e.g. `browser.act`) with a recorded successful execution for its idempotency key → marked done and **not repeated**;
  - otherwise → task pauses with `awaiting approval` ("outcome unknown"). APEX never silently repeats a click or submission.
- Checkpoint writes retry with backoff (transient SQLite errors such as a momentarily full disk).

## Planner (`internal/planner`)
- Deterministic first: an EN/AR keyword table, code-fence and language detection, URL extraction, and quoted-string browser action parsing (`click "X"`, `type "v" into "F"`, `انقر على "…"`).
- LLM refinement only for low-confidence requests. Its JSON output is validated against the closed intent set, and intents whose inputs are missing (e.g. `code_run` without code) are rejected.
- Plans can reference tools only by name. Arguments are validated by the registry. A model can never add a tool, and web content can never add steps: plans are fixed before any research happens.

## Provider router (`internal/providers`)
- Adapters normalise Groq (OpenAI-compatible), Gemini (`generateContent`, key in `x-goog-api-key` header), Cohere v2 `/chat` and Ollama `/api/chat`, including JSON mode for each.
- Ranking per task type: capability score − latency EWMA penalty − consecutive-failure penalty + configured order (+ `prefer`).
- Retries only for retryable classes (timeout/5xx/network/empty), with exponential backoff and jitter (`Backoff`), bounded by `APEX_PROVIDER_MAX_RETRIES`.
- Circuit breaker:
  - 429 → open for `Retry-After` (never hammered);
  - 401/403 → open for 15 minutes;
  - N consecutive failures → open with growing cooldown, then half-open retry.
- Ollama is probed (`/api/tags` + model installed) at start and every 60 s.
- Health history goes to `provider_health`. Keys are never logged or returned (`/providers` shows `configured: true/false` only).
- All providers down → deterministic tools still work (run/validate code, browse, search with extractive summaries, memory), and answers state the limitation.

## Sandbox (`python/apex_exec`)
Per run:
1. New temp dir and a separate process group.
2. `sandbox-exec` profile denies all network and all writes outside the temp dir (plus the Go build cache for Go runs), and denies reads of `~/.ssh`, `~/.aws`, keychains, browser profiles and cookies.
3. rlimits: CPU, file size, open files.
4. Wall-clock timeout with a process-group kill.
5. RSS watchdog. macOS ignores `RLIMIT_AS`, so `ps` is polled and the group killed above the limit.
6. Output capped at 64 KiB per stream; runaway output is killed.

Languages:
- Executed: Python, JavaScript, TypeScript (type stripping), Bash, C, C++ (clang), Go, Dart, SQL (SQLite).
- Validated only: HTML, CSS.

Python validation is `ast.parse` + `compile` (never executes) and flags risky calls/modules. Other languages use their own toolchain in syntax-only mode inside the same sandbox.

## Browser service (`browser-service/src`)
- `runtime.ts`: one persistent Chromium, or CDP attachment. Reusable contexts and pages per session; sequential action queue per session; pause/resume/stop; 5 s health checks.
  - Browser disconnect → relaunch or re-attach (bounded attempts) and restore every session's last URL.
  - Renderer crash → new page and back to the last URL.
- `observe.ts`: visible-only DOM collection — controls with roles and accessible names, labels, placeholders, test ids, forms, errors, loading/success indicators, editors.
  - A mutation counter (init script) lets `mode: incremental` skip unchanged pages (≈0.7 ms) and return a diff otherwise.
  - Optional `ariaSnapshot`.
  - Password values and hidden elements are never collected.
- `resolve.ts`: Playwright Locators only, in priority order: role+name → label → accessible name (any role) → placeholder → text → test-id → CSS.
  - Exactly one visible match is required. Ambiguity → 409 with candidates, unless `nth` is explicit.
  - Delayed elements are awaited by watching DOM mutations, not by sleeping.
- `actions.ts`:
  - Waits are event-driven: expectation (`url_contains`, `text_visible`, `element_visible`, `element_hidden`) or race(navigation, DOM mutation).
  - Fills and checks are verified by read-back.
  - A stale element is re-resolved once.
  - Idempotency keys prevent duplicate submissions.
  - Irreversible-looking clicks need `approved: true`; credential fields are refused outright.
- `editors.ts`: Monaco, CodeMirror 5/6, textarea, contenteditable. Focus → select-all → clipboard paste (falls back to `insertText`) → read back → compare. `op: submit` only submits verified entries, waits for the result event-driven, and reports visible success/error text.

## Memory (`internal/memory`, `migrations/`)
- Separate tables: tasks, task_steps, observations, tool_executions, solutions (+ solution_sources), knowledge_documents, source_references, embedding_metadata (reserved), performance_metrics, provider_health, learning_progress, audit_log, plus FTS5 `memory_fts` (unicode61, diacritics removed — works for Arabic).
- `SaveSolution` rejects `verified=true` without evidence containing `verified: true`, and unverified solutions can never be `reusable`. The agent only marks a solution verified when the sandbox run succeeded on exactly the stored code (hash match).
- Exact match = same category + normalised input fingerprint. Similar = FTS bm25, exposed with `match_type`.
- An exact verified match is still **re-run in the sandbox** before being presented (revalidation in the current environment).
- Users can inspect, correct (`invalidated`, `notes`, `reusable`) and delete via the API and dashboard.
- `learning_progress` is self-reported and kept separate: automated success is never counted as human mastery.

## Liveness (Phase 2.1)
- **Model calls**:
  - Each router attempt has its own deadline (`min(APEX_LLM_CALL_TIMEOUT, provider timeout)`).
  - Ollama streams, with first-token and inter-token stall timers.
  - An `Observer` callback publishes `calling`/`streaming`/`retry_wait` phases.
- **Steps**:
  - `stageAct` runs each tool under a cancellable step context.
  - A per-task watchdog cancels a step with cause `ErrStalled` when no progress (events/heartbeats) arrives within `APEX_STEP_STALL_TIMEOUT`.
  - The stall is classified `step_stalled` and retried as transient, within the retry budget.
- **Tasks**:
  - `deadline_at` and a heartbeat are written to SQLite.
  - At the deadline a task fails with `deadline_exceeded`.
  - On restart, tasks interrupted more than 3 times are failed ("not resumed") instead of being resurrected forever.
- **Activity**:
  - `Agent.Activity(id)` gives phase, stage, tool, provider, model, attempt and since.
  - The API turns this into `display_state` (`waiting`/`retrying`), and the `task.activity` event streams it.
- **Resources**: low disk holds new work (`hold: low disk`, `APEX_MIN_FREE_DISK_MB`); a global pause or resume uses the same hold mechanism.
- **Tests**: `internal/providers/liveness_test.go` (stall, incomplete stream, Ollama down, never-responding provider with fallback, caller cancellation) and `tests/liveness_test.go` (never-returning call terminates without goroutine leaks while independent tasks continue; watchdog; no resurrection).

## Workspace engineering (`internal/workspace`)
- `Manager` provides:
  - `Inspect` (languages, frameworks, manifests, commands, git status);
  - `Relevant` (file retrieval within a budget);
  - `ParseEdits` (SEARCH/REPLACE format);
  - `Preview` (path validation, exactly-one-match, LCS unified diffs);
  - `Apply` (hash conflict check, backups plus `manifest.json`, atomic writes);
  - `Rollback`.
- Project tests run through `python/apex_exec/project.py` on a sandboxed copy, with whitelisted programs only.
- The repair loop in `agent/loop.go`: preview error → `llm.project_edit` with the edit error. Test failure → `llm.project_edit` with the real test output and the previous diff, then preview → apply → test again.
- Details: [WORKSPACE.md](WORKSPACE.md).

## Security summary
- API: localhost bind, optional bearer token, Origin allow-list, JSON-only mutating requests (CSRF hardening), 2 MiB body cap, unknown JSON fields rejected.
- Logs: `RedactingHandler` masks configured key values and secret-looking patterns.
- Files: `PathGuard` resolves symlinks; only `APEX_WORKSPACE_PATHS` are reachable. Overwrites need approval.
- Web content: wrapped in `<untrusted_source>`, hidden content stripped, never able to trigger tools. Fetcher refuses private/loopback addresses (SSRF).
- Approvals: irreversible browser actions and file overwrites pause the task (`POST /tasks/{id}/approve|reject`).
- Global stop: `POST /api/v1/stop` interrupts and pauses running tasks, blocks new ones, and stops the browser queue.
- Audit: `audit_log` + `tool_executions` + `observations`.
