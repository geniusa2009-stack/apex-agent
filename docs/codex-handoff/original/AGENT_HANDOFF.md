# QUREO Intelligence Engine — Agent Handoff

**Snapshot:** Phase 3 source handoff  
**Prepared:** 2026-11-25  
**Purpose:** Give a new engineering agent the complete current source tree, architecture map, database reference, development history, validation evidence, known limitations, and a safe continuation plan.

## Read this first

1. Read this file completely.
2. Read `docs/ARCHITECTURE.md`, `docs/MODULE_MAP.md`, `docs/DATABASE_REFERENCE.md`, `docs/DEVELOPMENT_HISTORY.md`, and `docs/CONTINUATION_PLAN.md`.
3. Read `docs/PHASE2-INTEGRATION-REPORT.md` and `docs/PHASE3-INTELLIGENCE-REPORT.md` before changing integrations or intelligence behavior.
4. Run the baseline commands in `docs/VALIDATION_MATRIX.md` from this project root.
5. Do not treat package declarations, mocks, synthetic fixtures, or previous reports as proof of a live external integration.

## Current product state

QUREO Intelligence Engine is a local-first curriculum collection and study application with:

- A Go 1.23 core service and loopback-only HTTP API.
- SQLite persistence, sequential SQL migrations, WAL mode, and FTS5 external-content indexing.
- A bounded collector worker pool with cancellation, pause/resume, request pacing, adaptive concurrency, and interrupted-run replay.
- A TypeScript Node browser sidecar whose intended production browser runtime is official Playwright 1.60.0 attached to a user-started Chromium instance through loopback CDP.
- A Gemini provider abstraction currently implemented through Google's Interactions REST API (not yet migrated to the official Go SDK).
- Ranked FTS5 retrieval, source passage selection, a source-provenance knowledge graph, explicit curriculum manifests, practice attempt history, mastery estimates, and revision recommendations.
- A TypeScript dashboard with checked-in compiled static assets under `web/dist`.

The existing Phase 1–3 source and reports are included. Preserve them; this is a continuation task, not a greenfield rewrite.

## Verified local baseline in the handoff environment

The source was extracted from the Phase 3 archive and the following commands completed successfully during handoff preparation:

```bash
go test ./...
go vet ./...
CGO_ENABLED=1 go build -trimpath -o /tmp/qureo-engine-handoff-check ./cmd/engine
go test -race ./...
tsc -p web/tsconfig.json --noEmit
tsc -p web/tsconfig.json --outDir /tmp/qureo-web-handoff-dist
```

The browser package is pinned in `browser/package.json`, but it was **not installed or validated against the actual Playwright runtime** in the recorded environment. Do not infer otherwise from the source or the TypeScript dashboard build.

## External integration status

| Integration | Current implementation | Verified state |
|---|---|---|
| Chromium executable | Dedicated user-data-directory launcher and CDP verifier | Chromium startup / loopback endpoint was verified in the earlier Linux container run; not a Playwright attachment test |
| Playwright | TypeScript sidecar source uses Playwright APIs and pins `playwright@1.60.0` | Official package installation and live `connectOverCDP` have not been verified; registry DNS blocked the previous run |
| QUREO | Exact-origin allowlist and manual-authenticated browser workflow | No real QUREO origin/session/page fixture was supplied or tested |
| Gemini | Go provider uses Interactions REST API; configurable model, JSON schema, retry, pacing, caching, context retrieval | Mock tests pass; no live API request was performed because no key was configured |
| Official Gemini Go SDK | Not integrated | Pending `google.golang.org/genai` availability and compatibility verification |
| Apple Silicon | Setup/checklist script is present | No native macOS ARM64 test was performed |

## Process and module ownership

```text
User / local dashboard
        |
        v
Go HTTP API + local token security
        |-----------------------------|
        v                             v
Collector Manager                 AI Provider
        |                             |
        v                             v
Browser HTTP Client              Ranked retrieval + context selector
        |                             |
        v                             v
Node / Playwright sidecar        Gemini Interactions REST API
        |                             |
        v                             v
User-owned Chromium tabs         SQLite AI artifact cache
        |
        v
DOM extraction (accessible same-origin content only)
        |
        v
Go worker pool -> content normalization/hash -> SQLite repository
                                      |
             -------------------------+-------------------------
             |                        |                         |
             v                        v                         v
       Lesson/Chapter            Knowledge graph            FTS5 index
             |                        |                         |
             v                        v                         v
       Practice attempts       Provenance/evidence        Ranked retrieval
             |                        |                         |
             +------------------------+-------------------------+
                                      |
                                      v
                              Dashboard / exports
```

The Go process owns durable state, API authorization, scheduling, data integrity, search, AI calls, metrics, and shutdown. The Node sidecar owns browser automation only. The browser sidecar must not persist credentials or session cookies. The user signs in manually in a dedicated browser profile.

## Hard safety and integrity rules

- Never collect passwords, cookies, authorization headers, or browser profile secrets.
- Never bypass sign-in, access controls, locked lessons, paid content, assessment restrictions, or anti-bot controls.
- Only collect visibly accessible content in tabs whose exact origin is explicitly allowlisted.
- Never expand the allowlist based on guesses. Obtain the actual origin from the user-authorized browser address bar.
- Do not save query strings/fragments that might contain one-time tokens; retain the sanitized canonical source URL as implemented.
- Source-derived material must remain distinguishable from AI-generated artifacts and concepts.
- Every grounded AI reference must come from the database; never accept model-invented URLs or lesson IDs as citations.
- Prerequisite direction is not established by merely co-occurring concepts. Keep the evidence excerpt and human-review requirement.
- A curriculum is incomplete only relative to an explicit, authoritative expected-lesson manifest.
- Do not describe mock Gemini or synthetic curriculum tests as live production integration tests.
- Never claim Apple Silicon support until native ARM64 build and runtime tests pass on an M-series Mac.
- Never run a destructive migration, replace a data directory, or overwrite user files without explicit approval and a verified backup.

## Main source locations

- Go entrypoint: `cmd/engine/main.go`
- Configuration: `internal/config/config.go`
- API and routes: `internal/api/server.go`
- Local auth/token: `internal/security/local.go`
- Browser sidecar client: `internal/browser/client.go`
- Collector orchestration: `internal/collector/manager.go`
- AI provider and retrieval orchestration: `internal/ai/provider.go`
- Passage selection: `internal/ai/contextselect.go`
- SQLite repository: `internal/storage/repository.go`
- Graph, coverage, mastery, ranked retrieval: `internal/storage/intelligence.go`
- SQL migrations: `internal/storage/migrations/`
- SQLite CGO driver: `internal/storage/sqlite_cgo.go`
- Bounded workers: `internal/worker/`
- Browser sidecar: `browser/src/`
- Dashboard source: `web/src/`; static runtime bundle: `web/dist/`
- E2E harness: `tests/live-e2e.mjs`
- Local setup, profiling, benchmark, and diagnostic scripts: `scripts/`

## Next highest-priority tasks

1. Install the pinned Playwright package from npm on a network-enabled authorized machine; run sidecar typecheck/build/tests using real package types; start dedicated Chromium and exercise the actual CDP connection.
2. Obtain the exact authorized QUREO origin and manually sign in. Collect one openly accessible lesson and inspect title, chapter, source topics, body text, code indentation/newlines, same-origin frames, redirects, and session expiry.
3. Run the live E2E harness with an accessible lesson; inspect source hashes and database rows; verify replay idempotency and failure reports.
4. Integrate `google.golang.org/genai` in a branch after checking the currently documented official SDK API. Keep the existing REST provider as a fallback until parity tests pass.
5. With a locally configured key, test all four tasks (summary, concepts, walkthrough, practice) and grounded Q&A. Persist provider usage metadata if the SDK/API returns it. Keep live tests opt-in and separate from mocks.
6. Validate the knowledge graph and prerequisite edges with a human-reviewed real curriculum sample. Do not infer prerequisite direction automatically.
7. Run full browser, DB, retrieval, and remote Gemini benchmarks against the real fixture and report machine/model/network details.
8. Run the native setup and all tests on an M-series Mac before stating ARM64 compatibility.

See `docs/CONTINUATION_PLAN.md` for acceptance gates, safe sequencing, and specific commands.
