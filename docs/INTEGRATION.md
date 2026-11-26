# Integrating APEX into a host application (e.g. QUREO)

APEX is an independent service. It was built without access to, or changes to, the QUREO repository. A host integrates through the versioned public interfaces only:

1. **REST + WebSocket API v1**: language-agnostic. See [API.md](API.md) and `GET /api/v1/openapi.json`.
2. **Go client** `github.com/apex-agent/apex/pkg/apexclient`: no dependency on APEX internals.
3. **Example adapter** `examples/qureo-adapter`: a generic bridge with no QUREO-specific logic, tested against a real in-process APEX (`go test ./examples/...`).

## Recommended topology
Run APEX next to the host as its own process (launchd on macOS). The host talks to `http://127.0.0.1:7070`. Set `APEX_API_TOKEN` when anything other than the local user can reach the port, and add the host's web origin to `APEX_ALLOWED_ORIGINS` if a browser front-end calls APEX directly.

## Contract the host can rely on
- `POST /api/v1/tasks` → task id. Then watch `GET /api/v1/tasks/{id}` or the `/api/v1/events` WebSocket.
- Final states: `completed | failed | cancelled`. `paused` with `state_reason` starting `awaiting approval:` means the host must ask its user and call `/approve` or `/reject`. `paused` with `hold: …` is a global pause or resource hold (e.g. low disk); it resumes by itself or on `POST /api/v1/resume`.
- **Liveness guarantees**:
  - Every task has a deadline (`deadline_at`, `APEX_TASK_DEADLINE`).
  - Every model-call attempt is bounded (`APEX_LLM_CALL_TIMEOUT`, plus streaming stall detection).
  - A watchdog cancels steps that make no progress (`APEX_STEP_STALL_TIMEOUT`).
  - A task interrupted repeatedly by restarts is failed rather than resumed forever.
  - The host never needs its own infinite wait; still, use a bounded `WaitFor`.
- **Progress UI**: `display_state` (`waiting`/`retrying` refine `running`) and `activity` (`provider`, `model`, `attempt`, `stage`, `tool`, `since`) say exactly what the agent is waiting on. The same data streams as `task.activity` events. Go SDK: `Task.DisplayState`, `Task.Activity`.
- `result` is Markdown. `result_meta.tested == true` **only** when code actually ran in the sandbox and passed. Show untested code as untested.
- `result_meta.sources` carries research citations (`url`, `title`, `official`, `retrieved_at`).
- Errors always use `{"error":{"code","message"}}`.
- Additive changes only within v1. Breaking changes will ship under `/api/v2`.

## Using the example adapter
```go
ad := &qureoadapter.Adapter{
    Client:  apexclient.New("http://127.0.0.1:7070", os.Getenv("APEX_API_TOKEN")),
    Approve: func(ctx context.Context, taskID, reason string) (bool, error) {
        return askUserInHostUI(ctx, reason) // host-owned UI
    },
}
res, err := ad.Ask(ctx, qureoadapter.HostRequest{HostRequestID: hostID, Text: userText})
// res.Answer, res.Tested, res.Sources, res.State
```

## Mapping guidance
| Host concept | APEX |
|---|---|
| user message | `goal` (Arabic or English; `lang` optional) |
| host user/session ids | keep on the host side (`HostRequestID`); APEX does not need personal data |
| "agent is working" UI | `display_state` + `activity` ("waiting on ollama/qwen2.5-coder:3b, attempt 2"), `task.activity`, `task.progress`, `step.updated`, `observation` events |
| code changes in a user's project | authorize the project directory in `APEX_WORKSPACE_PATHS`; the result lists changed files, diffs and a rollback id → `POST /api/v1/workspace/rollback/{id}` (Go: `RollbackWorkspace`). File deletions always come back as an approval request. See [WORKSPACE.md](WORKSPACE.md) |
| "AI unavailable" banner | `GET /health` → `providers_available`; per-provider state in `GET /providers` |
| confirmation dialogs | `task.approval_required` event → `/approve` or `/reject` |
| kill switch | `POST /api/v1/stop`, then `/start` |
| learner progress | host-owned, or `PUT /api/v1/memory/learning` (self-reported only) |

## Integration checklist (QUREO or any host)

1. Run `apexd` as its own process (`make install-service`). Do **not** import `internal/...` packages; use only the HTTP API or `pkg/apexclient`.
2. Set `APEX_API_TOKEN`. Store it in the host's own secret store, never in APEX memory or in task text.
3. Add the host's web origin to `APEX_ALLOWED_ORIGINS` only if a browser front-end talks to APEX directly. If the host's backend proxies requests, nothing is needed. If APEX is reached through a non-loopback host name, add it to `APEX_ALLOWED_HOSTS`.
4. Map the host's confirmation dialog to `task.approval_required` → `/approve` or `/reject`. Never auto-approve.
5. Show `result_meta.tested` honestly: untested code must be labelled untested in the host UI.
6. Handle `failed` with `state_reason` (e.g. `deadline_exceeded`, `provider_timeout`, `step_stalled`) as a normal outcome, with a retry button in the host.
7. Treat everything APEX returns from the web (`sources`, browser evidence) as untrusted third-party content.

Example adapter: `examples/qureo-adapter` (`go test ./examples/...` runs it against a real in-process APEX). OpenAPI: `GET /api/v1/openapi.json`; `TestOpenAPICoversEveryRoute` keeps it in sync with the router.

## Replaceable parts
- **Providers**: implement `providers.Provider` (5 methods) and pass it via `app.Options.Providers`.
- **Search**: implement `research.Searcher`.
- **Browser**: any service implementing the `/v1/*` HTTP contract in [API.md](API.md).
- **Memory**: `memory.Store` is the only persistence boundary.
