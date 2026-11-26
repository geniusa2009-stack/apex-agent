# Evaluation methodology

All suites live in `cmd/apexeval` and write raw JSON plus a Markdown report here. Rules applied to every suite:

- **Real components.** Each suite runs the real agent loop, sandbox, browser service and Chromium. A mocked provider is never used as evidence of model quality. Providers without credentials are reported as *live testing unavailable*.
- **Every run has a deadline** (`APEX_EVAL_DEADLINE`), and every task has its own wait limit and task deadline. Results are saved after every task, so an interrupted run keeps its partial results. A timeout is recorded as a timeout, not dropped.
- **Grading never uses the system's own judgement.** Hidden tests and expected answers were written by hand and validated against hand-written references. Browser outcomes are checked from the final answer and/or server-side lab state.
- **Failures are reported as-is.** Fixes made after looking at a test set are reported as post-hoc and kept separate from the held-out numbers.
- **Isolation.** Each run uses a fresh temporary database. Memory reuse is disabled (`EmbedModel=none`) for the programming and browser suites, so earlier tasks cannot leak answers into later ones.
- **Reproducibility.** `OLLAMA_SEED` fixes sampling; the model name and seed are written into every JSON file. Local-model latency depends on machine load. Runs that share Ollama with another suite say so.

## Suites

| Suite | Command | Output | What it measures |
|---|---|---|---|
| Programming | `APEX_EVAL_LABEL=B-independent-tests go run ./cmd/apexeval programming` (group A: add `APEX_DISABLE_INDEPENDENT_TESTS=1 APEX_EVAL_LABEL=A-no-independent-tests`), then `go run ./cmd/apexeval programming-report` | `programming-*.json`, `PROGRAMMING.md` | 30 tasks across Python, JS, TS, Go, C, C++, Dart, SQL, Bash; categories simple/algorithm/edge cases/debugging/refactoring/performance/multi-function/data structures/error handling; requests in English, MSA, Egyptian and mixed Arabic. Measures hidden-test pass (first and final version), repair success, false repairs, false "tested ✅" claims, validity of independent tests (checked against the reference solution), model calls, tokens, latency p50/p95, timeouts and failure classes. |
| Harness check | `go run ./cmd/apexeval programming-validate` | stdout | Each hidden test passes on its hand-written reference. Must be 30/30 before a programming run counts. |
| Browser | `go run ./cmd/apexeval browser` (`APEX_EVAL_ONLY=id,…` for a subset) | `BROWSER.json`, `BROWSER.md` | 35 live autonomous tasks on local lab sites, in three groups: familiar, new and held-out. Measures completion, correctness, unnecessary actions, LLM escalations, recovered failures, timeouts and time p50/p95, with full trajectories. Approval-gated tasks are answered approve or reject as the task specifies; an unexpected approval request is always rejected. |
| Memory | `go run ./cmd/apexeval memory-test` (dev set: `memory`) | `MEMORY.md`, `MEMORY-dev.md` | 200 held-out queries: P@1/3, R@1/3/5, MRR, correct/wrong/missed reuse, conflict detection, calibration (ECE), latency, per retrieval method. |
| Providers | `APEX_EVAL_OLLAMA_MODELS=llama3:latest,… go run ./cmd/apexeval providers` | `PROVIDERS.md` | The same 11 cases (JSON classification, Arabic restatement, code with hidden tests) on every configured provider/model: success, latency, failures. |
| Browser latency | `cd browser-service && npm run bench` | `../BENCHMARKS.md` | p50/p95/p99 per browser operation against the local lab. |

## Browser benchmark sites

| Group | Sites | Why |
|---|---|---|
| familiar | `lab/sites.ts`, `lab/server.ts` (DocuLib docs, GadgetHub shop, menus/tabs, canvas, confirm dialogs, forms, a large page, Arabic page, login, irreversible action) | The autopilot heuristics were developed against these, so the results are optimistic. |
| new | `lab/sites2.ts`: Arabic RTL invoice portal, admin users table with detail pages, settings/theme with a save API, Orbit SDK docs with an env-var table, 3-page paginated catalog, 3-step onboarding wizard, delayed report generation, a flaky status page (alternating 502), crash recovery | Written for Phase 2.1 and not used to tune the autopilot. |
| heldout | `lab/heldout.ts` (TaskTrackr board → column → card) | Written after the autopilot was frozen. Results are reported without changing the autopilot. |

## Programming groups

- **A**: generate → run the program's own self-checks → repair from real errors.
- **B**: additionally, the model writes independent tests from the request and the function signatures only (never the implementation body); they are appended and run.

Both groups use the same tasks, model, seed and deadlines.
