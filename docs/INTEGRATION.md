# Integrating APEX into a host application (e.g. QUREO)

APEX is an independent service. It was built without access to, or changes to, the QUREO repository. A host integrates through the versioned public interfaces only:

1. **REST + WebSocket API v1**: language-agnostic. See [API.md](API.md) and `GET /api/v1/openapi.json`.
2. **Go client** `github.com/apex-agent/apex/pkg/apexclient`: no dependency on APEX internals.
3. **Example adapter** `examples/qureo-adapter`: a generic bridge with no QUREO-specific logic, tested against a real in-process APEX (`go test ./examples/...`).

## Recommended topology
Run APEX next to the host as its own process (launchd on macOS). The host talks to `http://127.0.0.1:7070`. Set `APEX_API_TOKEN` when anything other than the local user can reach the port, and add the host's web origin to `APEX_ALLOWED_ORIGINS` if a browser front-end calls APEX directly.

## Contract the host can rely on
- `POST /api/v1/tasks` → task id. Then watch `GET /api/v1/tasks/{id}` or the `/api/v1/events` WebSocket.
- Final states: `completed | failed | cancelled`. `paused` with `state_reason` starting `awaiting approval:` means the host must ask its user and call `/approve` or `/reject`.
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
| "agent is working" UI | `task.progress`, `step.updated`, `observation` events |
| confirmation dialogs | `task.approval_required` event → `/approve` or `/reject` |
| kill switch | `POST /api/v1/stop`, then `/start` |
| learner progress | host-owned, or `PUT /api/v1/memory/learning` (self-reported only) |

## Replaceable parts
- **Providers**: implement `providers.Provider` (5 methods) and pass it via `app.Options.Providers`.
- **Search**: implement `research.Searcher`.
- **Browser**: any service implementing the `/v1/*` HTTP contract in [API.md](API.md).
- **Memory**: `memory.Store` is the only persistence boundary.
