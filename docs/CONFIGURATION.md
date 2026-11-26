# Configuration reference

All settings are environment variables. `apexd` also reads `.env` in the repository root; variables already set in the environment win. Durations use Go syntax (`90s`, `5m`, `1h`). Source of truth: `internal/config/config.go` (APEX service), `browser-service/src/*.ts` (browser service), `cmd/apexeval` (evaluation only).

## Service

| Variable | Default | Meaning |
|---|---|---|
| `APEX_ADDR` | `127.0.0.1:7070` | Listen address. Keep it on loopback unless you also set `APEX_API_TOKEN`. |
| `APEX_API_TOKEN` | *(unset)* | When set, every API and WebSocket call needs `Authorization: Bearer <token>` (WS: `?token=`). |
| `APEX_ALLOWED_ORIGINS` | `http://127.0.0.1:7070,http://localhost:7070,http://127.0.0.1:5173,http://localhost:5173` | Browser origins allowed to call the API (CORS + WebSocket). |
| `APEX_ALLOWED_HOSTS` | *(loopback only)* | Extra `Host` header values accepted (DNS-rebinding protection; others get 421). |
| `APEX_DATA_DIR` | `./data` | Data directory (0700). |
| `APEX_DB_PATH` | `$APEX_DATA_DIR/apex.db` | SQLite database (0600). |
| `APEX_DASHBOARD_DIR` | `./dashboard/dist` | Built dashboard served at `/`. |
| `APEX_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error`. Logs are redacted. |
| `APEX_WORKERS` | `2` | Tasks executed concurrently. |
| `APEX_CHAT_WAIT` | `120s` | How long `POST /chat` waits before returning 202 with the running task. |

## Liveness and reliability

| Variable | Default | Meaning |
|---|---|---|
| `APEX_TASK_DEADLINE` | `30m` | Hard deadline per task; on expiry the task fails with `deadline_exceeded`. |
| `APEX_LLM_CALL_TIMEOUT` | `150s` | Upper bound for one model-call attempt (the router uses the smaller of this and the provider's own timeout). |
| `APEX_STEP_STALL_TIMEOUT` | `10m` | Watchdog: a step that reports no progress for this long is cancelled (`step_stalled`) and retried or failed. |
| `APEX_STEP_MAX_RETRIES` | `2` | Retries per step for transient failures. An identical failed action is never repeated. |
| `APEX_BACKOFF_MAX` | `8s` | Maximum jittered backoff between provider retries. |
| `APEX_PROVIDER_MAX_RETRIES` | `2` | Retries per provider before falling back to the next one. |
| `APEX_MIN_FREE_DISK_MB` | `300` | Below this, new work is held (tasks pause with `hold: low disk`) until space is freed or `POST /api/v1/resume` is called. `/health` reports `degraded` with reason `low_disk` below 512 MB. |

## Providers

| Variable | Default | Meaning |
|---|---|---|
| `APEX_PROVIDER_ORDER` | `groq,gemini,cohere,ollama` | Tie-break order. Actual routing ranks by task type, measured success, latency, health, context and cost. |
| `APEX_PROVIDER_TIMEOUT` | `45s` | Timeout for cloud provider calls. |
| `APEX_MAX_COST_CLASS` | `high` | Highest cost class the router may use (`free`, `low`, `medium`, `high`). |
| `GROQ_API_KEY` / `GROQ_MODEL` / `GROQ_BASE_URL` | – / `llama-3.3-70b-versatile` / `https://api.groq.com/openai/v1` | Groq. Enabled only when the key is set. |
| `GEMINI_API_KEY` / `GEMINI_MODEL` / `GEMINI_BASE_URL` | – / `gemini-2.5-flash` / `https://generativelanguage.googleapis.com/v1beta` | Google Gemini. |
| `COHERE_API_KEY` / `COHERE_MODEL` / `COHERE_BASE_URL` | – / `command-a-03-2025` / `https://api.cohere.com/v2` | Cohere. |
| `OLLAMA_ENABLED` | `true` | Set `false` to never use local models. |
| `OLLAMA_BASE_URL` | `http://localhost:11434` | Ollama server. |
| `OLLAMA_MODEL` | `qwen2.5-coder:3b` | Default local model. |
| `OLLAMA_CODE_MODEL` | *(unset)* | Optional separate model for code generation. |
| `OLLAMA_EXTRA_MODELS` | *(unset)* | Comma-separated extra local models registered as `ollama/<model>` and routed like separate providers. |
| `OLLAMA_TIMEOUT` | `180s` | Overall Ollama call timeout. |
| `OLLAMA_FIRST_TOKEN_TIMEOUT` | `120s` | Streaming: fail (`stalled: no first output`) if no token arrives in time (covers model loading). |
| `OLLAMA_STALL_TIMEOUT` | `30s` | Streaming: fail (`stalled: no further output`) if output stops mid-response. |
| `OLLAMA_SEED` | `0` (random) | Fixed sampling seed for reproducible evaluations. |
| `OLLAMA_EMBED_MODEL` | `embeddinggemma-2:270m` | Embedding model for semantic memory; `none` disables embeddings (keyword + FTS retrieval only). |

API keys are never logged, never returned by `/providers`, and never stored in memory.

## Code execution and workspaces

| Variable | Default | Meaning |
|---|---|---|
| `APEX_PYTHON` | `python3` | Python used to run the sandbox (`python/apex_exec`). |
| `APEX_PYTHON_DIR` | `./python` | Location of `apex_exec`. |
| `APEX_EXEC_TIMEOUT` | `10s` | Wall-clock limit for one snippet execution. |
| `APEX_EXEC_MEMORY_MB` | `512` | Memory limit for one execution (rlimit + RSS watchdog). |
| `APEX_DISABLE_SANDBOX_EXEC` | *(unset)* | `1` disables macOS `sandbox-exec` (rlimits only). For diagnosis only. |
| `APEX_WORKSPACE_PATHS` | `$APEX_DATA_DIR/workspace` | Colon-separated directories the agent may read and modify. Every file operation is confined to these (symlinks resolved). |
| `APEX_DISABLE_INDEPENDENT_TESTS` | *(unset)* | `1` disables model-written independent tests (used for benchmark group A). |

## Browser service (`browser-service`)

| Variable | Default | Meaning |
|---|---|---|
| `APEX_BROWSER_URL` (apexd) | `http://127.0.0.1:7071` | Where apexd finds the browser service. |
| `BROWSER_HOST` / `BROWSER_PORT` | `127.0.0.1` / `7071` | Listen address (loopback names only are accepted in `Host`). |
| `BROWSER_HEADLESS` | `false` | Headless Chromium. |
| `BROWSER_CDP_URL` | *(unset)* | Attach to an existing Chrome via CDP instead of launching (acts inside the user's session; cookies are never read). |
| `BROWSER_UPLOAD_ROOTS` | *(unset: uploads disabled)* | Colon-separated directories files may be uploaded from. |
| `BROWSER_ARTIFACTS` | `./browser-service/artifacts` | Screenshots, allowed downloads and persisted state (`state/`: lease, action log, navigation state). A relative path is resolved against the repository root. |
| `BROWSER_LEASE_TTL_MS` | `120000` | How long the controller lease lasts without use. Every authorised request renews it. |
| `BROWSER_ALLOW_SHARED_CDP` | *(unset)* | `1` lets a second browser service attach to the same Chrome. Not recommended: two controllers race on the same tabs. |
| `APEX_INSTANCE` | `apexd:<pid>` | The owner name APEX uses for the controller lease. |
| `BROWSER_ADOPT_TAB_PATTERN` | `^https://me-tp\.qureo\.education/` | CDP mode: regular expression for a tab to adopt when the session has no remembered tab. |
| `BROWSER_BLOCKED_DOMAINS` | *(unset)* | Comma-separated domains the browser must not open. |
| `BROWSER_ALLOW_LOCALHOST` | `true` | `false` forbids navigating to loopback addresses. |
| `BROWSER_HEALTH_INTERVAL_MS` | `5000` | Browser health-check interval (crash detection). |
| `BROWSER_TIMEOUT_NAVIGATE_MS`, `…_ACTION_MS`, `…_EXPECT_MS`, `…_OBSERVE_MS`, `…_RESOLVE_MS`, `…_SETTLE_MS` | see `src/runtime.ts` | Per-stage timeouts. |
| `BROWSER_TEST_HOOKS` | *(unset)* | `1` enables the `crash` control op. Benchmarks only; never enable in normal use. |

## Research

| Variable | Default | Meaning |
|---|---|---|
| `APEX_SEARCH_PROVIDER` | `duckduckgo` | `duckduckgo` or `searxng`. |
| `APEX_SEARXNG_URL` | *(unset)* | SearXNG instance when `searxng` is selected. |

## Evaluation only (`go run ./cmd/apexeval …`)

| Variable | Meaning |
|---|---|
| `APEX_EVAL_DEADLINE` | Whole-suite deadline (default 150m programming, 120m browser). Every evaluation has one. |
| `APEX_EVAL_LABEL` | Programming group label, e.g. `A-no-independent-tests`, `B-independent-tests`. |
| `APEX_EVAL_ONLY` | Comma-separated task ids to run a subset (browser). |
| `APEX_EVAL_OUT` | Output basename under `docs/eval/` (browser). |
| `APEX_EVAL_OLLAMA_MODELS` | Extra local models included in the provider comparison. |
| `APEX_EMBED_MODEL` | Embedding model for the memory evaluation (default `embeddinggemma-2:270m`). |
