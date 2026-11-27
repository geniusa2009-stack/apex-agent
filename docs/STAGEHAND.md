# Experimental Stagehand navigation advisor

APEX keeps its existing Playwright controller. Stagehand 4.5.0 is pinned in the browser-service manifest and lockfile.
It is disabled by default and has not replaced the existing navigation engine.

## Architecture

The service collects permitted user-facing controls and constructs an inert HTML mirror in an isolated, temporary
Chromium profile. Stagehand `observe()` selects a control in that mirror using local Ollama. It never attaches to the
user's CDP session, executes `act()` on the live website, receives input values/cookies, or sees live HTML and URL queries.
APEX resolves the selected ref against the real page, records its exact accessible identity, and returns a short-lived
proposal. Execution goes through APEX's sequential queue and controller lease, rechecks page identity and policy,
consumes the proposal before one click, and independently checks the caller's intended destination/visible feedback.

Changes during inference invalidate the proposal. Ambiguous model suggestions do not trigger a click. Missing or late
feedback is `unknown`, not failure or permission to click again. Unexpected destinations are `unexpected_transition`.
Sign-in, assessment, account, sign-out, destructive and reset controls remain excluded. Existing URL restrictions apply.
An intended URL must match exactly; final readiness and absence of login/error/assessment state are also checked. For
stronger content verification callers can require both `expected_url` and newly visible `expected_text`.

A bounded worker owns the mirror's browser. Cancellation terminates the worker and only Chrome processes whose command
line identifies the newly created mirror profile. The profile is removed only after process inspection confirms it is
unused. If inspection is unavailable it is retained. No authenticated profile is closed or deleted.

## Enable explicitly

Use Node 22 (the machine's default Node 26 currently has a missing simdjson library):

```sh
cd ~/Desktop/APEX-Agent/browser-service
export PATH="/opt/homebrew/opt/node@22/bin:$PATH"
npm ci --ignore-scripts --no-audit --no-fund
export APEX_STAGEHAND_ENABLED=1
export APEX_STAGEHAND_MODEL=qwen2.5-coder:3b
export OLLAMA_BASE_URL=http://127.0.0.1:11434
```

For automatic use by `browser.autopilot`, also set `APEX_NAV_ADVISOR=stagehand` in the Go process environment.
Deterministic selection stays first; the advisor is used only when existing deterministic/visual selection found no
confident action. This initial automatic integration supports same-host links present in the autopilot's observation.
It cannot mark the objective completed. The existing agent must still collect evidence for the overall task.
The QUREO continuous worker has not been rewritten; its existing behavior is preserved.

Do not run a second runtime against the same signed-in browser. Do not use `qureo-supervise.sh` for this experiment:
its existing restart behavior can restart explicitly stopped sessions; that unrelated file was preserved untouched.

## Tool contract

Through `POST /api/v1/browser/tool`:

```json
{"tool":"browser.advisor","args":{"op":"suggest","objective":"Open the installation guide","timeout_ms":60000}}
```

A unique grounded answer returns `{outcome:"proposed", token, element, metrics}` without clicking.
The token expires in 60 seconds and is bound to the session and observed page. To execute:

```json
{"tool":"browser.advisor","idempotency_key":"unique-navigation-1","args":{"op":"execute","token":"returned-token","expected_url":"https://example.org/install","expected_text":"Installation","timeout_ms":5000}}
```

Use a fresh idempotency key for each new intended operation, reuse the same key only when retrieving that operation's
result. After an unknown outcome inspect the page; never generate a fresh click merely because the HTTP reply was late.
`op:status` reports configuration only, not provider operational health. Tokens are in-memory and intentionally become
unusable after a browser-service restart. Emergency stop remains enforced. HTTP disconnect/cancellation propagates to the inference worker; cancelled queued executions do not send a later click. Timeouts: worker default 60s, maximum 90s;
postcondition wait maximum 15s; Go tool maximum 100s. No cloud credentials or Browserbase subscription are required by
this adapter. The local Ollama endpoint is loopback-only.

## Reproduce

```sh
cd ~/Desktop/APEX-Agent/browser-service
PATH="/opt/homebrew/opt/node@22/bin:$PATH" npm run typecheck
PATH="/opt/homebrew/opt/node@22/bin:$PATH" node --test test/stagehand.test.ts
PATH="/opt/homebrew/opt/node@22/bin:$PATH" npm run bench:stagehand
```

The regression tests use real Chromium with deterministic **mock selectors**. The benchmark uses real Stagehand,
Chromium and local Ollama, with independent hand-authored expected destinations and a 240s overall budget checked
between cases. Each inference has a 65s hard worker deadline. Raw results are in `docs/eval/stagehand-live.json`.
The deterministic baseline is given the target's exact accessible name; Stagehand receives a natural-language goal.
These are not equivalent reasoning workloads and do not establish a relative intelligence or speed improvement.

## Current limitations

This is an initial text/role/context advisor, not a full visual replacement. Mirroring discards layout, canvas,
iframe structure and rich editor internals. At most 80 permitted controls are sent, selected from the first 250
observed controls. Autonomous fallback currently supports navigation links only; operator calls may click other safe
controls with an explicit postcondition. It does not generate programming solutions, retrain a model, or upgrade the
existing Learning Studio memory. Local qwen2.5-coder:3b may be inadequate for difficult pages. Three live examples
cannot establish general reliability, p95/p99 latency or superiority on QUREO. Live QUREO was not operated in this trial.
