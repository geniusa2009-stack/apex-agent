# Prompt for the Next QUREO Engineering Agent

You are inheriting the existing QUREO Intelligence Engine Phase 3 codebase. Treat this archive as a continuation project, not a blank-slate implementation.

## Mission

Complete the real external integrations and production validation while preserving the working Go core, SQLite/FTS5 database, dashboard, collector, knowledge graph and tests.

## Mandatory first steps

1. Read `AGENT_HANDOFF.md` and the linked documents under `docs/`.
2. Inspect the actual repository, Go/Node/npm/TypeScript/SQLite/Chromium versions, OS/architecture, current Git status (if available), and environment. Never assume a prior agent's environment.
3. Run the baseline commands in `docs/VALIDATION_MATRIX.md` before edits.
4. Inspect current code and official provider/browser documentation before modifying integrations. Do not assume APIs, selectors, QUREO origin or SDK features.
5. Make a backup before any schema or data migration.

## Preserve these invariants

- Go is the owner of persistent state, scheduling, search, API/security, AI orchestration and lifecycle.
- Node/Playwright is a narrow browser sidecar. Chromium is user-owned and started with a dedicated profile; user signs in manually.
- Only exact, explicitly allowlisted origins and visibly accessible pages may be collected.
- Never bypass login, locked lessons, assessments, anti-bot rules or paywalls.
- Never collect/store passwords, cookies, or authorization headers.
- Keep source-derived and AI-derived knowledge distinct.
- Ground answers and citations only in SQLite-stored lesson passages and source references.
- Do not infer missing curriculum lessons without an explicit expected-lesson manifest.
- Keep worker counts bounded, add backpressure, and respect cancellation/rate limits.
- Preserve migrations as append-only; do not edit a migration that might have shipped.
- Keep mock, synthetic, local-process and live-external tests clearly separate.

## Priority order

1. Install pinned Playwright and compile/test the sidecar using official package types; prove a real CDP attach/detach against dedicated Chromium.
2. With an exact user-authorized QUREO origin and manual sign-in, extract one accessible lesson; review body and Python code formatting; test duplicate updates, redirects, session expiry, iframe boundaries, failures and interrupted replay.
3. Complete one real authenticated source-to-SQLite-to-search dashboard E2E run.
4. Migrate or add an adapter for the official `google.golang.org/genai` Go SDK only after checking the current official API. Preserve REST fallback until structured output, `store:false`, context cancellation, retries and caching parity pass.
5. Run real Gemini summary/concepts/walkthrough/practice/Q&A tests with a locally configured key. Keep live tests opt-in and redact credentials. Record exact provider usage only if actually returned.
6. Evaluate retrieval, graph and learning behavior against a human-reviewed authorized QUREO question set. Add vector search only if the same-data benchmark shows meaningful benefit.
7. Run native M-series macOS build/runtime and all integration tests. Do not claim ARM64 support until passed on physical hardware.

## Engineering rules

- Work incrementally; compile/test each component after changes.
- Prefer a narrow patch over module replacement.
- Before editing, identify callers and public API contracts; after editing, add regression tests.
- Do not introduce a new database, message broker, framework or AI dependency without a measurable requirement.
- Use structured logs but never log secrets, tokens, cookies or full sensitive page content.
- Benchmark before and after optimization with the same fixture, command and hardware.
- Report negative results and blockers as clearly as successes.
- Do not fabricate successful external tests or benchmark numbers.

## Final deliverables expected from your continuation

- Source changes with tests and migrations.
- Real Playwright installation/build/CDP attachment evidence.
- A reviewed real authorized lesson extraction fixture or safe checksum-based evidence.
- Real end-to-end collection/search/dashboard report.
- Official Gemini Go SDK integration evidence and opt-in live tests.
- Native Apple Silicon validation if a real target Mac is available.
- Updated measured benchmarks, limitations, rollback plan and documentation.

Begin by executing the audit and baseline. Do not ask the user to repeat facts already documented in this handoff. Ask only for missing external prerequisites that cannot be safely inferred, such as the exact authorized QUREO origin or permission to use a specific accessible lesson.
