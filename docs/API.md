# APEX REST API v1

Base URL: `http://127.0.0.1:7070/api/v1`. The machine-readable spec is served at `GET /api/v1/openapi.json` (OpenAPI 3.1).

**Conventions**
- Request bodies are JSON (`Content-Type: application/json` is required for non-GET requests with a body; other types get `415`). Unknown fields are rejected (`400`).
- Auth: if `APEX_API_TOKEN` is set, send `Authorization: Bearer <token>` (WebSocket: `?token=`).
- CORS: only origins in `APEX_ALLOWED_ORIGINS`; other browser origins get `403`.
- Every error uses one envelope:
  ```json
  {"error": {"code": "validation_failed", "message": "message (or goal) is required"}}
  ```
  Codes: `invalid_request` (400), `unauthorized` (401), `forbidden_origin` (403), `not_found` (404), `invalid_transition` (409), `unsupported_media_type` (415), `forbidden_host` (421, `Host` not loopback/allowed), `validation_failed` / `unverified` / `rollback_failed` (422), `db_error` / `internal` (500).

## Tasks

### `POST /chat`
Submit a message and wait for the result (up to `timeout_s`, default `APEX_CHAT_WAIT`).
```json
{"message": "اكتب دالة بايثون تتحقق من أن الرقم أولي", "lang": "auto", "timeout_s": 120, "wait": true}
```
- `200`: the task finished (or paused for approval). Body = task with `steps` and `observations`.
- `202`: still running; poll `GET /tasks/{id}`.
- `wait: false` returns `202` immediately.

### `POST /tasks`
Asynchronous variant: `{"goal": "...", "lang": "en"}` → `201` with the task.

### `GET /tasks?state=running,paused&limit=50`
Newest first. Unknown states → `422`.

### `GET /tasks/{id}`
Returns the task plus `steps[]` (tool, purpose, status, attempts, verification, error) and `observations[]` (stage, kind, summary).

Task fields:
- `state`: `queued|running|paused|resuming|completed|failed|cancelled`
- `display_state`: `state` refined for UIs. `waiting` means blocked on a model call, or queued; `retrying` means backing off before a retry. Returned by both `GET /tasks` and `GET /tasks/{id}`.
- `activity` (while running): `{phase: running|waiting|retrying, stage, tool, provider, model, attempt, detail, since}`, e.g. waiting on `ollama/qwen2.5-coder:3b`, attempt 2, stage `act`, tool `llm.code`.
- `heartbeat_at`, `deadline_at`: liveness. A running task updates `heartbeat_at`; at `deadline_at` it fails with `deadline_exceeded`.
- `state_reason`: for paused tasks it starts with `awaiting approval: `, `hold: ` (global pause or low disk) or `paused by user`.
- `result`: markdown answer
- `result_meta`: `tested`, `verification`, `sources`, `llm` (provider/model/latency per step), `repairs`, `failures`, `duration_ms`
- `checkpoint`: full resumable state

### Control
| Endpoint | Effect | Errors |
|---|---|---|
| `POST /tasks/{id}/pause` | Pause at the next safe step boundary (in-flight actions finish) | 409 if terminal/already paused |
| `POST /tasks/{id}/resume` | Resume a paused task from its checkpoint | 409 if not paused |
| `POST /tasks/{id}/cancel` | Cancel (interrupts in-flight work) | 409 if terminal |
| `POST /tasks/{id}/approve` | Approve the step awaiting approval and resume | 409 if nothing awaits approval |
| `POST /tasks/{id}/reject` | Reject it: the step is skipped and the task reports it | 409 |
| `POST /stop` | **Global emergency stop**: interrupt + pause running tasks, block new ones, stop browser actions | — |
| `POST /start` | Release the global stop and re-queue waiting tasks | — |
| `POST /pause` | **Global pause** (hold): running tasks pause at the next safe boundary with `hold: …`; new tasks wait | — |
| `POST /resume` | Release a global pause or a resource hold (e.g. low disk) | — |
| `POST /workspace/rollback/{id}` | Restore the files changed by an applied workspace change set (`cs_…`) | 409 `conflict` (a file was edited after the apply; nothing written), 422 `rollback_failed` |
| `POST /providers/{name}/enable`, `/disable` | Include or exclude a provider from routing | 404 unknown provider |
| `POST /browser/disconnect`, `/reconnect` | Detach from / re-attach to the browser (CDP mode leaves your browser running) | — |

## Status
- `GET /health`: `status` (`ok`/`degraded`), `degraded_reasons` (`database_unreachable`, `low_disk`), `hold`, `database` (`ok`, `disk_free_mb`, `last_write_error`), `browser`, `browser_ok`, `providers_available`, `global_stop`, `running_tasks`, `memory` counts, `sandbox` (mode + installed runtimes).
- `GET /providers`: per provider `configured`, `available`, `model`, circuit state/reason, latency EWMA, success/failure counts, last error class, `capabilities`; plus recent `history`. Never includes keys.
- `GET /metrics`: `core` (stages, tools, providers, API, tasks) and `browser` (navigate, observe, resolve, actions, wait, verify, editor, recovery). Each has `count`, `p50_ms`, `p95_ms`, `p99_ms`, `max_ms`, `sufficient_samples` (≥ 20).
- `GET /resources`: disk free (and the hold threshold), database size, process memory, goroutines, CPU, queue length, browser processes.
- `GET /insights`: failure classes and recovery outcomes, provider success rate by task type.
- `GET /tools`: registry with `input_schema`, `permission`, `timeout`, `idempotent`.
- `GET /browser`: browser service status (current URL/title/action/locator strategy/wait condition, recoveries).
- `GET /learning` (`?memory=1` for the full skill memory), `POST /learning {op, …}`: Learning Studio. Supervisor operations on demonstrations and skills (see BROWSER.md, "Learning by demonstration"). Audited, with approvals enforced.
- `POST /browser/tool`: operator access to the browser through APEX (which holds the controller lease). Body `{tool, args, idempotency_key?}`. Allowed: `browser.nav`, `browser.navigate`, `browser.observe`, `browser.history`, `browser.tabs`, `browser.links`, `browser.extract`, `browser.screenshot`, `browser.visual`, and `browser.editor` with `op` `detect`/`read`. Quiz/gate tools and editor writes return `403`. Actions that need approval return `409 approval_required` and are never approved here. A repeated `idempotency_key` returns the recorded result.
- `GET /browser/navigation`: adaptive navigation engine state: `page`, `page_kind`, `container`, `scroll` (`top`, `height`, `client`), `strategy`, `target`, `failed_interactions`, `recovery`, `outcome`, `last_transition` (`from`, `to`, `how`, `verified`), `task_state`, recent `history` of attempts.
- `GET /tool-executions?task_id=&limit=`: audit of tool calls (inputs redacted for credential-like keys).
- `GET /audit?limit=`: user/agent/system actions.

## Memory
| Endpoint | Notes |
|---|---|
| `GET /memory/search?q=&limit=` | FTS over solutions and research knowledge (Arabic supported). Hits include `solution` with `match_type`. |
| `GET /memory/solutions?limit=` | Recent solutions with `verified`, `reusable`, `evidence`, `context`, `provider`, `model`, `confidence`. |
| `GET /memory/solutions/{id}` | One solution with `sources`. |
| `PATCH /memory/solutions/{id}` | `{"notes": "...", "invalidated": true, "reusable": false}`. Marking an **unverified** solution reusable → `422 unverified`. |
| `DELETE /memory/solutions/{id}` | Permanent. |
| `GET/DELETE /memory/knowledge/{id}` | Research summaries with sources and retrieval timestamps. |
| `GET/PUT /memory/learning` | Self-reported learning progress `{topic, level: unknown|beginner|intermediate|advanced, notes}`, kept separate from task automation results. |

## WebSocket `GET /events`
Streams JSON events; the last 200 are replayed on connect:

```json
{"type": "step.updated", "task_id": "t_…", "data": {"seq": 2, "tool": "code.run", "status": "succeeded"}, "at": "…"}
```

| Type | Meaning |
|---|---|
| `task.created` | A task was submitted |
| `task.state` | State change, with `state`, `reason`, and `result` when final |
| `task.progress` | Cursor/total/summary and browser snapshot |
| `task.activity` | What a running task is doing or waiting on (see `activity` above) |
| `task.approval_required` | A step needs approval: `step`, `tool`, `reason`, `args` |
| `step.updated` | A plan step changed status |
| `observation` | A stage/kind/summary record was stored |
| `tool.started`, `tool.finished` | Tool call boundaries (`ok`, `duration_ms`, `error`) |
| `memory.stored` | A solution or knowledge document was saved |
| `global.stop`, `global.start` | Emergency stop engaged/released |

## Browser service API (internal, `127.0.0.1:7071`)
Used by `apexd`. Requests carrying a browser `Origin` header are rejected.

| Endpoint | Body |
|---|---|
| `POST /v1/navigate` | `{url, session?, wait_until?: commit\|domcontentloaded\|load\|networkidle, timeout_ms?, force?}` |
| `POST /v1/observe` | `{session?, mode?: full\|incremental, max_text?, include_aria?}` |
| `POST /v1/act` | `{action, target?: {role,name,label,placeholder,text,test_id,css,exact,nth}, value?, expect?: {url_contains,text_visible,element_visible,element_hidden}, approved?, idempotency_key?, timeout_ms?}` |
| `POST /v1/editor` | `{op: detect\|read\|set\|submit, code?, editor?: {type,index}, replace?, submit_target?, result_expect?}`. A non-empty editor is replaced only with `replace: true` (else `409 replace_not_authorized`); results carry `previous_content` and `stable`. |
| `POST /v1/screenshot` | `{full_page?}` → `{path}` |
| `POST /v1/control` | `{op: pause\|resume\|stop\|recover\|disconnect\|reconnect}` (`crash` exists only with `BROWSER_TEST_HOOKS=1`, for benchmarks) |
| `POST /v1/extract` | `{within?: heading, contains?: text}`: visible text of a section, or around a term |
| `POST /v1/visual` | `{op: ocr}`: on-device OCR boxes of the current viewport (macOS) |
| `POST /v1/tabs`, `POST /v1/history` | Tab list/switch/close; back/forward |
| `GET /v1/lease`, `POST /v1/lease` | Controller lease. `{op: acquire, owner, ttl_ms?}` → `{token, owner, expires_at}`; `{op: release, token}`; `{op: status}`. While a lease is held, state-changing requests need header `x-apex-lease: <token>`; others get `423 controller_locked`. Reads (`observe`, `nav` inspect/state, `editor` detect/read, health, metrics) and an emergency `stop`/`pause` stay open. `GET /v1/health` includes `control` (lease, process lock, foreign CDP clients, persisted actions). |
| `POST /v1/nav` | Adaptive navigation engine. `{op: inspect\|reach\|interact\|advance\|state\|describe, target?: {text,role,name,css,pattern,near,exact}, action?: click\|check\|uncheck\|select\|expand\|tab\|fill, value?, timeout_ms?, visual?, approved?}`. `pattern` is a regular expression over button/link names; `near` is a CSS selector of an anchor, and among same-named controls the one closest to it wins (e.g. the Run of a given exercise). `describe` is read-only diagnostics: tag, attributes, ancestors, inputs and a markup excerpt of each match. → `outcome` (`reached`, `no_action_needed`, `completed`, `failed`, `blocked`, `not_found`, `ambiguous`, `unknown`), `attempts`, `diagnoses`, `transition`, `state` |
| `GET /v1/health`, `GET /v1/metrics` | — |

Error codes: `not_found` 404, `ambiguous` 409 (with `details.candidates`), `approval_required` 409, `credentials_refused` 403, `stale_element` 409, `timeout` 504, `browser_disconnected` / `page_crashed` 503, `stopped` 423, `invalid_url` 422.
