# Troubleshooting

| Symptom | Cause / fix |
|---|---|
| `/health` → `"status":"degraded"`, `last_write_error: database or disk is full` | The disk is (nearly) full. SQLite cannot write checkpoints. APEX retries with backoff, and tasks resume from their last durable checkpoint once space is free (restart `apexd` to resume immediately). Free space; `disk_free_mb` is shown in `/health`. |
| Answers say "No AI provider is currently available" | No keys in `.env` and Ollama is not running or the model is missing. Run `ollama serve` and `ollama pull qwen2.5-coder:3b`, or add `GROQ_API_KEY` / `GEMINI_API_KEY` / `COHERE_API_KEY`. Check `GET /api/v1/providers` for circuit state and `last_error`. |
| A provider shows `authentication failed` | Bad key → its circuit stays open for 15 minutes. Fix `.env` and restart `apexd`. |
| A provider shows `rate limited` | APEX honours `Retry-After` and falls back to the next provider automatically. |
| Code generation is weak or misreads Arabic | You are probably on the small local model. Configure Gemini/Groq/Cohere (ranked higher for code and Arabic), or set a larger `OLLAMA_MODEL`. Wrong code is never reported as tested: the sandbox result decides. |
| `browser_ok: false` | Start the browser service (`make dev` or the `com.apex.browser` launchd agent). Its logs are in `~/Library/Logs/apex-agent/browser.log`. If Chromium is missing: `cd browser-service && npx playwright install chromium`. |
| `ambiguous` error from the browser | Several visible elements match. Give a role, `exact: true`, a label, or an explicit `nth`. APEX refuses to guess. |
| `approval_required` / task paused "awaiting approval" | The action looks irreversible (delete/pay/send/publish/confirm…), a file would be overwritten, or a state-changing step's outcome is unknown after a crash. Approve or reject in the dashboard or via the API. |
| `credentials_refused` | By design APEX never types passwords or OTPs. Type them yourself in the visible browser window. |
| Research says "bot-check page; not bypassing it" | DuckDuckGo served a challenge. APEX does not bypass it and falls back to Wikipedia. For heavier use, run SearXNG and set `APEX_SEARCH_PROVIDER=searxng`. |
| Go code runs slowly in the sandbox | The first `go run` compiles the standard library into your Go build cache; later runs are faster. |
| Sandbox reports `rlimits-only` | `sandbox-exec` is unavailable (non-macOS) or `APEX_DISABLE_SANDBOX_EXEC=1` is set. Network and filesystem isolation are then **not** enforced. |
| Dashboard shows "Dashboard not built" | `make dashboard`. |
| `415 unsupported_media_type` | Send `Content-Type: application/json`. |
| `403 forbidden_origin` | Add your front-end origin to `APEX_ALLOWED_ORIGINS`. |
| launchd service not running | `launchctl print gui/$(id -u)/com.apex.agent`; logs in `~/Library/Logs/apex-agent/`. Reinstall with `make install-service`. |
| Need to stop everything now | Dashboard **Emergency stop**, or `curl -X POST localhost:7070/api/v1/stop`. |
| Task shows **waiting** on `ollama/<model>` for a long time | The local model is loading or busy; Ollama serves one request at a time on small machines. The call fails as `stalled` after `OLLAMA_FIRST_TOKEN_TIMEOUT` (default 120 s) or `OLLAMA_STALL_TIMEOUT` (30 s without output), then retries or falls back. Check `ollama ps`; use a smaller model or a cloud provider. |
| Task failed with `deadline_exceeded` | It ran past `APEX_TASK_DEADLINE` (default 30 m). Partial results and the failure class are in the task. Raise the deadline for long project tasks. |
| Task failed with `step_stalled` | A step reported no progress for `APEX_STEP_STALL_TIMEOUT`. It was retried within the budget and then failed. See the task's *Errors & recovery*. |
| Tasks paused with `hold: low disk` | Free space fell below `APEX_MIN_FREE_DISK_MB` (default 300). Free space, then tasks resume automatically, or click **Resume all** (`POST /api/v1/resume`). `/health` shows `degraded_reasons: ["low_disk"]` below 512 MB. |
| Task "not resumed: interrupted while running N times" | The task kept crashing the service across restarts, so it was failed instead of resumed again. Resubmit it after checking logs. |
| `421 forbidden_host` | APEX or the browser service was reached through a non-loopback host name (DNS-rebinding protection). Use `127.0.0.1`/`localhost`, or add the name to `APEX_ALLOWED_HOSTS`. |
| `rollback_failed` / `409 conflict` on rollback | `rollback_failed`: the change set id is unknown or its backup was removed (ids come from the task result, `cs_…`). `conflict`: a file was edited after the change was applied; APEX refuses to overwrite your edit and changes nothing. Undo your edit (or restore the file manually from the backup listed in the change set's `manifest.json` under `data/workspace-backups/`). |
