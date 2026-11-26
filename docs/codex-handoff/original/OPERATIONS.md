# Operations and troubleshooting

## macOS Apple Silicon checklist

1. Install Xcode Command Line Tools: `xcode-select --install`.
2. Install Go 1.23+, Node.js 22+, npm, and Chrome.
3. Run `make setup-macos-arm64`; it rejects Intel/Rosetta hosts and prints the dependency/verification result. This script is a repeatable checklist, not evidence that this repository has already passed on macOS.
4. Confirm `go env GOOS GOARCH CGO_ENABLED` reports `darwin`, `arm64`, and `1`.
5. Confirm the compiler and SQLite headers/library are available. The Go storage driver calls the system `libsqlite3` through CGO.
6. Run `make configure`, set the exact QUREO origin and Gemini key (if enabled), then run `make verify` and `make check-integrations`.
7. Run `make verify-chromium-cdp`, then `make launch-authorized-chromium`. Sign in manually and open one accessible lesson.
8. Start the engine with `make dev`; inspect the local dashboard, refresh browser tabs and select the intended page.
9. Run the live E2E harness as described in `docs/PHASE2-INTEGRATION-REPORT.md`. Collect one lesson and verify the extracted title, chapter, URL, body, topics and code before scaling up.
10. Test pause/resume/cancel and **Resume interrupted**, restart the engine, export a small curriculum, and create a backup.

## Dedicated Chrome profile

```bash
open -na "Google Chrome" --args \
  --remote-debugging-port=9222 \
  --user-data-dir="$HOME/.qureo-chromium-profile"
```

Keep that process open while collecting. Do not expose CDP on `0.0.0.0`. Do not point this service at your daily Chrome profile.

## Browser service diagnostics

- `PLAYWRIGHT_CDP_ENDPOINT` must be a loopback HTTP endpoint, typically `http://127.0.0.1:9222`.
- The service must report `connected=true` and a positive `allowedOriginCount`.
- `QUREO_ALLOWED_ORIGINS` is an exact comma-separated origin allowlist with no path or wildcard.
- `COLLECTOR_MIN_INTERVAL` applies a shared pacing delay to lesson extraction starts; keep it conservative and honor any stricter platform guidance.
- `AI_MIN_INTERVAL` paces Gemini request starts across all workers and retries. This is a local ceiling, not a guarantee that the configured Google account quota will be respected; check the model-specific quota in the Google account.
- If no tabs appear, verify the signed-in page's address bar origin exactly matches one allowlist entry.
- If a page appears but extraction is empty, the current DOM may render lesson text outside standard `main`, `article`, or `[role=main]` containers, or inside a cross-origin iframe. Inspect the page's accessible DOM manually and update the generic extractor only when the permitted structure is understood. Never add a locked-content workaround.
- If sign-in expires, sign in manually in Chrome and retry.

## Gemini diagnostics

- Leave `GEMINI_API_KEY` blank for a local-only mode.
- Verify model availability and API enablement with the Google AI account used for the key.
- 429/selected 5xx/transport failures are retried with bounded backoff. Invalid credentials, permissions, or schema responses are surfaced as errors and are not retried indefinitely.
- `AI_MAX_CONCURRENCY` bounds simultaneous operations; `AI_MIN_INTERVAL` adds shared start-to-start pacing for calls and retry attempts. These settings do not replace the quota policy in your own Google AI project.
- The provider in the current release uses the documented REST API. The official Go SDK adapter remains outstanding; see `docs/PHASE2-INTEGRATION-REPORT.md`.
- Model availability, request quotas, and regional/account access can change; consult the official [Gemini Interactions documentation](https://ai.google.dev/gemini-api/docs/interactions).

## Database and backup

- DB path: `${QUREO_DATA_DIR}/qureo.db`.
- WAL and SHM sidecars are expected while the engine is running.
- Use `./bin/qureo-engine backup` for a consistent snapshot. Avoid copying only `qureo.db` while the engine is actively writing.
- Backups are stored under `${QUREO_DATA_DIR}/backups/` by default. Keep a separate off-device copy according to your data protection policy.

## Common failures

| Symptom | Check |
|---|---|
| No browser tabs | Sidecar process, CDP endpoint, dedicated Chrome profile, and exact origin allowlist |
| Browser service unauthorized | `BROWSER_SERVICE_TOKEN` must match in both processes and contain 32+ characters |
| Empty extraction | Open a lesson visibly; wait for DOM rendering; confirm content is in an accessible same-origin DOM |
| Search finds nothing | The lesson must be collected first; FTS does not search the live QUREO site |
| Gemini disabled | Set `GEMINI_API_KEY`; restart both local services if `.env` changed |
| SQLite build error | Enable CGO and install the platform C compiler/SQLite headers |
| Dashboard assets missing | Run `make web-build` or `make build` |

## Upgrade / rollback discipline

1. Back up the local database.
2. Record the current source revision and Go/Node versions.
3. Run migrations/tests before collecting more content.
4. Verify a backup can be reopened and searched.
5. Keep prior app binaries and backup snapshots until smoke testing is complete.
