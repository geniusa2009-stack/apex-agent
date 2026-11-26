# Security review (Phase 2.1)

Scope: the whole system (API, WebSocket, browser service, sandbox, workspace engineering, memory, logging), not only the code executor. Each row names the control, how it is enforced, and the regression test.

## Issues found and fixed in this review

| # | Issue | Risk | Fix | Test |
|---|---|---|---|---|
| 1 | API and browser service accepted any `Host` header | DNS rebinding: a malicious site resolving to 127.0.0.1 could reach the local service; `GET` requests without an `Origin` header were not blocked | Host allow-list: loopback names only (`APEX_ALLOWED_HOSTS` adds more). Responds 421 | `TestDNSRebindingHostIsRejected` |
| 2 | Secrets pasted into a request were stored verbatim (task goal, checkpoint, observations, tool executions) | Credentials persisted in SQLite | The store applies the log redactor (configured key values plus secret patterns: `sk-…`, `gsk_…`, `AIza…`, Bearer tokens, `password=`/`token=`/`otp=`…) before persisting text | `TestPastedSecretsAreNotPersisted` |
| 3 | SQLite file created as 0644 | Other local users could read task history | DB, WAL and SHM files are chmod 0600 after opening; the data dir is 0700 | `TestDatabaseFileIsPrivate` |
| 4 | WebSocket authorization and CORS preflight had no regression tests | Silent regressions | Tests added (token required when configured; foreign origins rejected even with a token) | `TestWebSocketAuthorization`, `TestCORSPreflightFromForeignOrigin` |
| 5 | Workspace rollback restored backups without checking the current file | A user's edits made after an applied change were silently overwritten by a rollback | Apply records post-apply hashes; rollback verifies every file first and refuses with `409 conflict`, writing nothing | `TestRollbackRefusesToOverwriteLaterUserEdits` |
| 6 | Four liveness settings (`APEX_LLM_CALL_TIMEOUT`, `APEX_STEP_STALL_TIMEOUT`, `APEX_STEP_MAX_RETRIES`, `APEX_BACKOFF_MAX`) were never read from the environment | Operators could not tighten timeouts (built-in defaults applied) | Loaded in `config.Load` | `TestLivenessSettingsLoadFromEnv` |

Found during Phase 2.1 development (fixed earlier in this phase):
- an event-bus send-on-closed-channel race;
- `llm.tests` rejecting `from_memory`, which silently skipped independent tests;
- a model call that could block indefinitely (P0).

## Controls verified

| Area | Control | Evidence |
|---|---|---|
| Local exposure | `apexd` binds `127.0.0.1:7070`, the browser service `127.0.0.1:7071`; Host allow-list | `TestDNSRebindingHostIsRejected` |
| API authorization | Optional bearer token (`APEX_API_TOKEN`), constant-time compare; WS accepts `?token=` | `TestBearerTokenAuth`, `TestWebSocketAuthorization` |
| CSRF / CORS | Origin allow-list (`APEX_ALLOWED_ORIGINS`), JSON-only mutating requests (415 otherwise), unknown JSON fields rejected, 2 MiB body cap | `TestValidationAndErrorEnvelope`, `TestCORSPreflightFromForeignOrigin` |
| WebSocket | `coder/websocket` origin patterns limited to allowed origins | `TestWebSocketAuthorization` |
| Workspace confinement | `PathGuard` resolves symlinks; edits must be relative, contain no `..`, and resolve inside the project; rollback ids are base-named and the manifest root is re-validated | `TestPathGuard`, `TestWorkspaceConflictAndConfinement`, `TestProjectPythonNewFileAndTraversalRejected`, `TestRollbackPathTraversalAndSQLInjection` |
| User modifications | Apply re-hashes every file; a change since the preview aborts the apply. Rollback refuses when a file changed after the apply (no overwrite either way) | `TestWorkspaceConflictAndConfinement`, `TestRollbackRefusesToOverwriteLaterUserEdits` |
| Destructive actions | File deletions, file overwrites (`fs.write`), irreversible browser clicks, saving downloads, and unknown-outcome replays require explicit approval | `TestProjectDeleteNeedsApproval`, `TestIrreversibleClickRequiresApprovalAndRejectSkips`, browser `irreversible clicks require approval`, `downloads are blocked unless explicitly allowed` |
| Credentials in the browser | Filling password/OTP/token fields is refused outright; password values are never observed | browser `refuses to type credentials`, `observation excludes hidden content` |
| Uploads | Paths must resolve inside the workspace (Go side) and inside `BROWSER_UPLOAD_ROOTS` (browser side) | `TestSandboxDoesNotInheritSecretsAndUploadsAreConfined`, browser `uploads only from permitted roots` |
| Sandbox | `sandbox-exec` (no network, writes only to the temp dir, credential stores unreadable), CPU/file/time limits, RSS watchdog, output caps; minimal environment (no API keys inherited); project tests run on a copy of the workspace with a whitelisted program list | Python suite (26 tests), `TestSandboxDoesNotInheritSecretsAndUploadsAreConfined`, `project_run` smoke test |
| Process timeouts | Every model attempt is bounded (streaming stall detection), every tool has a timeout, every task has a deadline, a watchdog cancels stalled steps | `internal/providers/liveness_test.go`, `tests/liveness_test.go` |
| Logging | `RedactingHandler` masks configured keys and secret patterns; `/providers` never returns keys | `TestRedactingLogger`, `TestProvidersEndpointNeverExposesKeys` |
| SQL | All queries parameterised; the only concatenations are fixed table names in `Stats()` and fixed `IN (?,…)` placeholder lists | Code review, `TestRollbackPathTraversalAndSQLInjection` |
| Subprocesses | `exec.Command` with argument vectors only (no shell); fixed argv for git/pgrep; sandbox argv lists | Code review |
| Web content | Treated as untrusted data in prompts (`<untrusted_source>` / `<untrusted_page>`); it can never add tools or steps; the fetcher refuses private addresses | `TestResearchWithCitationsAndInjectionIsData` |
| Browser sessions | Launch mode: a separate context per session. CDP mode intentionally uses the user's default (authenticated) context: cookies and storage are never read or logged | Design (documented) |

## Accepted risks / limitations

- `sandbox-exec` is deprecated by Apple (still functional on this macOS). On other platforms only rlimits apply, so there is no network or filesystem isolation.
- The RSS memory limit is enforced by polling, so a fast allocation can briefly exceed it.
- Secret redaction is pattern-based. A credential with no recognisable shape (e.g. a bare 6-digit OTP without context) cannot be detected.
- When `APEX_API_TOKEN` is unset, any local process of the same user can call the API. Set a token if other local users or software are untrusted.
- In CDP mode the agent acts inside the user's real browser session. Approval gates and credential refusal still apply, but actions affect real accounts.
