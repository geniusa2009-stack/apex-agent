# Continuation Plan for the Next Engineering Agent

## Operating principle

Continue from the Phase 3 source snapshot. Preserve working architecture and verified behavior. Do not rebuild modules for stylistic reasons. Prefer a small, tested change that closes a real acceptance gap over adding new infrastructure.

## Stage 0 — Establish source and environment baseline

1. Confirm the current directory is the project root and the archive extraction is complete.
2. Inspect `git status` if a Git repository exists. This archive itself has no `.git` history.
3. Inspect environment and versions: `uname -a`, `go version`, `go env GOOS GOARCH CGO_ENABLED`, `node --version`, `npm --version`, `tsc --version`, `sqlite3 --version`, Chromium/Chrome version.
4. Run:

```bash
go test ./...
go test -race ./...
go vet ./...
CGO_ENABLED=1 go build -trimpath -o /tmp/qureo-engine ./cmd/engine
tsc -p web/tsconfig.json --noEmit
```

5. Do not modify code until baseline failures are understood and recorded.

**Gate:** baseline results and toolchain versions recorded. If a check cannot run due to environment limits, mark it blocked; do not silently skip it.

## Stage 1 — Official Playwright installation and sidecar verification

1. In `browser/`, install exact pinned dependencies using the lockfile if one is added (the current package metadata pins `playwright@1.60.0`, TypeScript 5.8.3 and `@types/node` 22.19.0; no lockfile is included in the Phase 3 snapshot).
2. Prefer adding and reviewing `package-lock.json` after a successful `npm install`; do not unpin packages casually.
3. Run `npm ci` after lockfile creation, `npm run typecheck`, `npm run build`, and `npm test`.
4. Install/verify Chromium using the Playwright-supported install command for the pinned package. Keep Playwright browser cache and user profile out of the repository/archive.
5. Run the CDP launcher on a dedicated, loopback-only user-data directory. Do not automate the user's everyday Chrome profile.
6. Test `connectOverCDP` with the actual Playwright runtime and a local test page. Verify connect, list tabs, disconnect, and confirm user-owned Chromium remains alive.
7. Keep mock sidecar tests separate from the real Playwright/CDP integration test.

**Gate:** real installed Playwright package compiles the sidecar and a live local CDP test passes. Do not mark QUREO collection as validated yet.

## Stage 2 — One real authorized QUREO lesson

1. Ask the user/operator to provide or configure the exact QUREO origin from the signed-in address bar. Set only that exact origin in `QUREO_ALLOWED_ORIGINS`.
2. Set a locally generated high-entropy `BROWSER_SERVICE_TOKEN`; do not transmit it in chat or commit `.env`.
3. Manually authenticate in the dedicated Chromium profile. Do not automate login.
4. Open one lesson the account is authorized to access.
5. Verify the page appears in the allowlisted tabs list and session state is valid.
6. Extract one lesson and inspect:
   - exact title/chapter/source URL,
   - body text and section order,
   - code blocks preserving indentation, line endings and Unicode,
   - source headings/topics,
   - same-origin iframe behavior,
   - redirect and session-expiry handling,
   - extracted content hash and database row.
7. Compare extracted text and code with visible lesson content. Record a redacted QA fixture or checksum only when permitted. Do not package account-specific content unless the user explicitly authorizes it.
8. Repeat collection to confirm no duplicate lesson and verify changed content updates the same canonical source record.
9. Test page navigation, expired session and a locked lesson by confirming refusal; do not try to circumvent those controls.

**Gate:** at least one real accessible lesson fixture is reviewed and source/content integrity is documented.

## Stage 3 — End-to-end collection and recovery

1. Start Go engine and browser sidecar with separate logs.
2. Run `tests/live-e2e.mjs` according to `tests/README.md`.
3. Verify `GET /api/lessons`, `GET /api/search`, exports, graph and coverage.
4. Test pause/resume/cancel.
5. Stop the engine mid-collection. Restart and invoke interrupted-run replay only after opening the same source pages and rechecking allowlist.
6. Verify all original source URLs are matched or resume is refused; no partial replay.
7. Confirm failure rows and counters describe actual failures and cancellation separately.

**Gate:** complete one live authenticated source-to-SQLite E2E run, including a duplicate replay and an interrupted restart.

## Stage 4 — Official Gemini Go SDK migration

Current state: `internal/ai/provider.go` uses the official Gemini Interactions REST API with raw HTTP. This is deliberate and documented. Do not replace it until the official Go SDK is downloaded and its current API is checked.

1. Read the current official docs and `go doc` for `google.golang.org/genai` and Interactions API support.
2. Confirm whether the selected SDK supports the current Interactions endpoint, schema-constrained outputs, `store:false`, context cancellation, timeouts and model selection. Do not assume the SDK has exact parity.
3. Introduce a narrow provider interface so REST and SDK implementations can coexist during migration if needed.
4. Add structured response schema validation parity tests for summary, concepts, walkthrough, practice and grounded Q&A.
5. Keep API keys in environment variables only. Never print keys or full request headers.
6. Add opt-in live tests gated by explicit environment variables; default `go test ./...` must not call remote services.
7. Run mock parity first, then one remote smoke test using an explicitly configured local key and a known collected lesson.
8. Record provider-reported token usage only when returned by the actual API/SDK. Keep estimates visibly labelled.
9. Preserve REST implementation until SDK passes tests and fallback/rollback is understood.

**Gate:** SDK adapter builds, mock parity passes, live API smoke passes with a user-owned key, and logs redact secrets.

## Stage 5 — AI quality evaluation and learning system validation

1. Build a human-reviewed question/answer/reference dataset from authorized collected lessons.
2. Measure retrieval Hit@1/3/5, MRR/nDCG where appropriate, no-source refusal precision, and source attribution correctness.
3. Compare strict AND, ranked FTS5, and any proposed semantic approach on the same corpus and questions.
4. Add embeddings/vector search only if the measured lift justifies added storage/model/latency complexity.
5. Evaluate answer factuality and citation coverage against human-reviewed source material. Synthetic tests are development signals only.
6. Review graph containment and topic membership. Human-review prerequisite direction and excerpt sufficiency; source text mentioning two concepts is not proof of a prerequisite.
7. Treat mastery as a heuristic until an actual pedagogical evaluation validates it. Consider question difficulty and attempt recency before making strong adaptation claims.

**Gate:** documented quality metrics on a representative authorized curriculum sample, including failure/no-answer cases.

## Stage 6 — Native Apple Silicon macOS

On a real M-series Mac:

1. Run `scripts/setup-macos-arm64.sh` and inspect its checks.
2. Verify `GOOS=darwin`, `GOARCH=arm64`, `CGO_ENABLED=1`, compiler, SQLite headers/library, Go, Node/npm and Chrome.
3. Run `make setup-local-dependencies`, `make verify`, `make smoke`, and browser tests.
4. Run the dedicated Chromium CDP verification and live sidecar test.
5. Exercise backup/restore, migrations, shutdown, resume, and local dashboard.
6. Run Go/database/worker/browser/Gemini benchmarks on that Mac and record exact hardware, OS, Go, Node, browser and model.

**Gate:** native build and runtime test on physical Apple Silicon. A cross-compile is not a runtime test.

## Stage 7 — Release hygiene

- Create a Git checkpoint before a significant change if working in a Git repository.
- Back up the DB before migration.
- Add a migration, tests, and rollback note for schema changes.
- Run Go tests, race, vet, build, dashboard typecheck/build, browser typecheck/tests, smoke, and relevant live-gated tests.
- Generate a file hash manifest and inspect the final archive.
- Exclude `.env`, keys, cookies, browser profiles, databases, `node_modules`, temporary profile artifacts and local binaries.
- Report measured numbers with host/workload/methodology. Never invent missing data.

## Do not do these things

- Do not replace SQLite with a vector database without retrieval evaluation evidence.
- Do not add a queue/broker/distributed workers for a local-first single-user workload without measured need.
- Do not turn on unbounded goroutines or uncontrolled browser/AI concurrency.
- Do not parse undocumented QUREO APIs or guess selectors/origins.
- Do not store raw cookies/passwords/session headers.
- Do not make assessments, locked lesson, or anti-bot restrictions accessible.
- Do not make AI-generated concepts/prerequisites look source-derived.
- Do not infer expected lesson counts without a manifest.
- Do not mark a mock test as a live integration test.
- Do not claim Mac ARM64 compatibility until native validation passes.
