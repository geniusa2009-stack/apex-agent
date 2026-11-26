# APEX — every agent's contribution, reconstructed from the repository

Audited: 2026-11-26. Repository `/Users/ahmedibrahim/Desktop/APEX-Agent`, branches `main`, `phase-2.1`, `qureo-mode`
(25 commits total; `main` and `phase-2.1` are both ancestors of `qureo-mode`).

This document reconstructs who built what, from evidence in the repository rather than from filenames: commit hashes
and dates, `Co-authored-by` trailers, per-commit diffs, the preserved handoff documents and their SHA-256 manifest, the
external project those documents came from, and the working tree including uncommitted work.

Nothing in this audit was edited. The only file written is this report.

_Corrected before commit (Claude, 2026-11-26 17:10): the `apex-ocr` path, the provenance of the first QUREO-mode files,
and the partial status of the committed programming results (§6.1, §10). Every other claim was checked against
`git log`, `git show --stat` and the trailers and left unchanged._

---

## 1. How authorship was established

| Evidence | What it proves | Where it lives |
| --- | --- | --- |
| `Co-authored-by: Claude Opus 5.5 <noreply@anthropic.com>` | The 18 commits from 2026-11-25 22:39 to 2026-11-26 12:20 were produced with Claude as co-author | `git log --format='%(trailers:key=Co-authored-by,valueonly)'` |
| `Co-authored-by: capy-ai[bot] <230910855+capy-ai[bot]@users.noreply.github.com>` | The 7 commits from 2026-11-26 15:25 to 16:52 were produced by Capy (the agent writing this report) | same |
| `docs/codex-handoff/INDEX.md`, `MANIFEST.sha256`, `original/*` | The QUREO instruction set and interaction scripts were written by the original **Codex** bot, preserved verbatim; the index states they are never executed inside APEX | `docs/codex-handoff/` |
| External source tree `~/Documents/Codex/2026-11-25/files-mentioned-by-the-user-qureo/outputs/qureo-intelligence-engine` | Where the Codex bot lived, including its own `START_HERE_CLAUDE.md`, `AGENT_HANDOFF.md`, `validation/`, `internal/`, `browser/`, `scripts/autorun*.mjs` | outside this repository |
| `git log --name-status` per commit | Which files each commit created or changed | `git show --stat <hash>` |
| `STATUS.md`, `docs/eval/*`, live session records (`data/qureo-agent/qureo-session.json`) | Which claims rest on fixtures, on automated tests, or on live platform runs | in-repo |

Limits of this reconstruction, stated plainly:

- Every commit in this repository carries the **human owner's** Git identity as author. Agent authorship is therefore
  established only from co-author trailers and handoff documents, not from the author field.
- Work done by Codex happened **outside** this repository. It enters APEX only as (a) preserved reference documents and
  (b) behaviour re-implemented in APEX's own code by later agents. No Codex-authored source file is compiled into APEX.
- Where a file was touched by more than one agent across commits, §5 lists each contribution separately rather than
  crediting the file to one agent.

---

## 2. The agents

| Agent | Role here | Evidence of authorship | Span |
| --- | --- | --- | --- |
| **Claude (Opus 5.5)** | Built the APEX platform: agent loop, browser service, memory, providers, planner, workspace, API, dashboard, evaluation harnesses, documentation, then the first QUREO control profile | `Co-authored-by` trailer on 18 commits | 2026-11-25 22:39 → 2026-11-26 12:20 |
| **Codex** | Built the separate QUREO "intelligence engine" bot: Go core + Node extraction sidecar + Playwright autorun scripts. Preserved as reference; not executed inside APEX | `docs/codex-handoff/` manifest, external source tree, its own handoff docs | 2026-11-25 (before this repository) |
| **Capy** | Built QUREO mode inside APEX: continuous session runtime, doctrine integration, section policy, solver coverage, example-panel evidence, gates, full browser interaction, assessment work | `Co-authored-by: capy-ai[bot]` on 7 commits | 2026-11-26 15:25 → 16:52 |
| **Human owner** | Directed every milestone, authorised graded assessments (2026-11-26), ran live tests, owns the signed-in QUREO account | Git identity on all commits; instructions in thread records | throughout |

---

## 3. Timeline of commits

| # | Commit | Date (UTC+2) | Agent | Subject |
| --- | --- | --- | --- | --- |
| 1 | `5149900` | 11-25 22:39 | Claude | Milestone 1–4 (partial): repo skeleton, schema, memory store, providers, Python sandbox |
| 2 | `f6927d3` | 11-25 22:58 | Claude | Milestones 2–7: agent loop, planner, providers, sandbox bridge, research, memory, API + Go tests |
| 3 | `021d877` | 11-25 23:14 | Claude | Milestone 5: Playwright browser service, editor adapters, recovery, test lab, benchmarks |
| 4 | `bd620a1` | 11-25 23:33 | Claude | Milestones 8–10: dashboard, launchd, client SDK, integration adapter, live fixes, docs |
| 5 | `964eb0c` | 11-26 00:10 | Claude | Phase 2: browser intelligence — refs, regions/rows, page understanding, tabs, history, dialogs, upload/download, OCR fallback, reconnect |
| 6 | `80a4d0e` | 11-26 00:19 | Claude | Phase 2: autonomous browser planner (observe-decide-act-verify, L1–L5, approvals, evidence) + integration tests |
| 7 | `860ecf0` | 11-26 00:26 | Claude | Phase 2: programming intelligence — Egyptian/MSA normalisation, 44-case regression suite, assertion introspection, spec-derived tests |
| 8 | `bc8c798` | 11-26 00:38 | Claude | Phase 2: semantic memory, learning records, intelligent router, long-running reliability, chaos tests |
| 9 | `152f022` | 11-26 00:43 | Claude | Phase 2: dashboard controls/panels, eval harnesses, continuation report |
| 10 | `a6426af` | 11-26 07:12 | Claude | P0: bounded model calls, stall watchdog, restart guard, liveness tests |
| 11 | `f0fd77f` | 11-26 07:22 | Claude | P1 harness (30 tasks, 9 languages) + P3 workspace engineering (edits, diffs, rollback, repair) |
| 12 | `a88d6e9` | 11-26 07:26 | Claude | P5: 200-query held-out memory evaluation + difference-check fixes |
| 13 | `abeea54` | 11-26 07:30 | Claude | P7: security review — Host allow-list, secret redaction, file permissions, WS/CORS tests |
| 14 | `be17bf6` | 11-26 07:44 | Claude | P2 harness: live browser benchmark (35 tasks) + autopilot false-success fix |
| 15 | `e7027d1` | 11-26 07:51 | Claude | P6 dashboard: waiting/retrying state, workspace diffs + rollback |
| 16 | `8a28572` | 11-26 07:58 | Claude | P8 docs + fixes (liveness env loading, rollback conflict, SDK activity) |
| 17 | `e03637c` | 11-26 07:59 | Claude | P4 harness: provider comparison with deadline, keyless providers labelled |
| 18 | `7736c58` | 11-26 12:20 | Claude | Checkpoint before QUREO mode: QUREO control profile, evidence tools, Qwen/SambaNova providers (work in progress as found) |
| 19 | `50c40ec` | 11-26 15:25 | Capy | QUREO: continuous session runtime, integrated Codex doctrine, category coverage |
| 20 | `6107876` | 11-26 15:38 | Capy | QUREO: read the example panel as its own evidence, follow a variable's later update |
| 21 | `bcef1a5` | 11-26 15:42 | Capy | QUREO: name the lesson's own comprehension check and stop there |
| 22 | `358659d` | 11-26 16:08 | Capy | QUREO: full browser interaction — preparation, click fallbacks, link discovery, activity feed |
| 23 | `35cb8d3` | 11-26 16:09 | Capy | QUREO: prove choice selection through the platform's own label |
| 24 | `9f9e176` | 11-26 16:23 | Capy | QUREO: complete checkbox gates from structure, walk lesson cards |
| 25 | `aceee0a` | 11-26 16:52 | Capy | QUREO: work graded assessments on the learner's authorisation |

Uncommitted at audit time: one modification in `internal/agent/qureo_loop.go` (see §7).

---

## 4. Codex — the original QUREO intelligence engine

**Where it lives.** Outside this repository, at
`~/Documents/Codex/2026-11-25/files-mentioned-by-the-user-qureo/outputs/qureo-intelligence-engine`. Its instruction and
interaction files were copied verbatim into `docs/codex-handoff/original/`, with SHA-256 in
`docs/codex-handoff/MANIFEST.sha256`.

**What Codex built** (evidenced by that tree's own handoff documents and file inventory):

| Area | Files (external tree) | What it does |
| --- | --- | --- |
| Go core | `cmd/engine/main.go`, `cmd/evaluate/main.go`, `internal/{ai,api,browser,collector,config,metrics,search,security,storage,worker}` | Lesson collection, grounding over stored curriculum, HTTP API, evaluation CLI |
| Extraction sidecar | `browser/src/{server.ts,extractor.ts,url-policy.ts}`, tests, `browser/dist/*` | Read-only Playwright service: lists pages, extracts stabilised lesson text, enforces an origin allow-list |
| Interaction scripts | `scripts/autorun.mjs`, `autorun-exercises.mjs`, `autorun-review.mjs`, `autorun-code-plan.mjs`, `autorun-local-model.mjs`, `autorun-policy.mjs`, `autorun-navigation.mjs`, `autorun-support-branch.mjs`, `autorun-web-reference.mjs` | The actual bot: drives Playwright directly over CDP, detects unanswered exercises, fills code, presses run, answers choice questions, ticks lesson-summary checkboxes, clicks "فهمت", navigates lessons and the mid-course review |
| Validation & docs | `validation/*`, `docs/{PHASE2-INTEGRATION-REPORT,PHASE3-INTELLIGENCE-REPORT,VALIDATION_MATRIX,DEVELOPMENT_HISTORY}.md`, `START_HERE_CLAUDE.md`, `AGENT_HANDOFF.md`, `HANDOFF_AR.md`, `NEXT_AGENT_PROMPT.md` | Acceptance gates, audit findings, behavioural contract |

**What was carried into APEX.** Five files of policy + four interaction scripts, as *reference only*:

- `docs/codex-handoff/original/START_HERE_CLAUDE.md`, `AGENT_HANDOFF.md`, `NEXT_AGENT_PROMPT.md`, `HANDOFF_AR.md`,
  `OPERATIONS.md`, `CONTINUATION_PLAN.md`, `AUDIT.md`
- `docs/codex-handoff/original/autorun-policy.mjs`, `autorun-exercises.mjs`, `autorun-code-plan.mjs`,
  `autorun-local-model.mjs`
- `docs/codex-handoff/INDEX.md` (which file governs what, and the conflicts resolved), `MANIFEST.sha256`

**What was re-implemented rather than copied** (by Capy, commit `50c40ec` and later): the doctrine in
`internal/qureo/doctrine.go` (15 rules, each with origin), section policy, expected-output rules, and — from
`358659d` — the *techniques* of the autorun scripts (page preparation by scrolling, activating a covered control,
following the page's own links, reading a quiz through its radios), all inside APEX's single browser service.

**Status.** Complete as a separate project; archived here. **Not executed** inside APEX: `docs/codex-handoff/INDEX.md`
states the scripts are policy reference, never run, because APEX is the only browser controller. **Tests:** the
external project carries its own suites (`browser/src/*.test.ts`, Go tests under `internal/`), none of which run in
this repository. **Known limits recorded by Codex itself:** lesson-completion confirmation was automated and explicitly
not counted as human mastery; ambiguous questions were left for a human rather than guessed.

---

## 5. Claude — the APEX platform (18 commits)

Grouped by feature. Each entry lists commits, files, what changed, the components that carry it, tests, status, and the
kind of evidence behind it.

### 5.1 Foundation: schema, memory store, providers, sandbox — `5149900`

- **Created:** `go.mod`, `go.sum`, `internal/config/config.go`, `internal/events/bus.go`, `internal/memory/store.go`,
  `internal/metrics/metrics.go`, `internal/providers/{provider,adapters,router,mock}.go`,
  `internal/security/security.go`, `migrations/001_init.sql`, `migrations/embed.go`,
  `python/apex_exec/{__init__,cli,runner,sandbox,validate}.py`, `python/tests/test_exec.py`
- **Changed:** nothing (initial commit)
- **Components:** SQLite schema + `memory.Store`, provider abstraction with routing/backoff, Python sandbox bridge
  (`runner.py` execution, `sandbox.py` limits, `validate.py` AST checks), security policy
- **Tests:** `python/tests/test_exec.py`; Go tests arrive in the next commits
- **Status:** complete for its scope. **Evidence:** automated tests (no live model calls).

### 5.2 Agent loop, planner, API, research — `f6927d3`

- **Created:** `cmd/apexd/main.go`, `internal/agent/{agent,llmtools,loop,types}.go`, `internal/api/{api,openapi}.go`,
  `internal/app/app.go`, `internal/browser/client.go`, `internal/execution/sandbox.go`, `internal/planner/{plan,understand}.go`,
  `internal/research/research.go`, `internal/tools/{builtin,registry}.go`, `tests/{agent_e2e,api,helpers}_test.go`,
  `internal/{memory/store_test,planner/planner_test,providers/providers_test,security/security_test}.go`
- **Changed:** `internal/config/config.go`, `internal/memory/store.go`, `internal/metrics/metrics.go`,
  `internal/providers/{adapters,mock,provider,router}.go`, `internal/security/security.go`, `.gitignore`, `go.mod/sum`
- **Components:** observe→plan→act→verify loop (`agent/loop.go`), tool registry with permissions (`tools/registry.go`),
  planner/understand (goal parsing), REST API with OpenAPI, provider router
- **Tests:** `tests/agent_e2e_test.go`, `tests/api_test.go`, `internal/planner/planner_test.go`,
  `internal/providers/providers_test.go` — **mock providers**, no live model
- **Status:** complete.

### 5.3 Browser service (Playwright) — `021d877`

- **Created:** `browser-service/{package.json,package-lock.json,tsconfig.json}`, `browser-service/src/{actions,editors,observe,resolve,runtime,server,util}.ts`,
  `browser-service/lab/server.ts`, `browser-service/test/{browser.test.ts,bench.ts}`, `docs/BENCHMARKS.md`
- **Components:** persistent browser runtime with sessions/tabs, resolution strategies for targets, observation of
  page state, editor adapters (Monaco/CodeMirror/ACE/textarea/contenteditable), recovery
- **Tests:** `browser-service/test/browser.test.ts` (real Playwright against a local lab), `bench.ts`
- **Status:** complete. **Evidence:** automated tests against a deterministic local lab, not the live site.

### 5.4 Dashboard, launchd, SDK, integration adapter — `bd620a1`

- **Created:** `dashboard/*` (Vite React app: `App.tsx`, `api.ts`, `i18n.ts`, `panels.tsx`, `md.tsx`, `styles.css`),
  `configs/*.plist.tmpl`, `Makefile`, `.env.example`, `README.md`, `pkg/apexclient/client.go`,
  `examples/qureo-adapter/{adapter.go,adapter_test.go}`, `scripts/{dev,install-launchd,uninstall-launchd,setup-macos,smoke-live}.sh`,
  `tests/live/live_test.go`, `migrations/002_steps_seq_nonunique.sql`, `docs/{API,ARCHITECTURE,INTEGRATION,STATUS,TROUBLESHOOTING}.md`
- **Changed:** `internal/{agent/llmtools,agent/loop,api/api,memory/store}.go`, `tests/agent_e2e_test.go`
- **Components:** dashboard panels, client SDK, launchd units, QUREO adapter example
- **Tests:** `examples/qureo-adapter/adapter_test.go`, `tests/live/live_test.go` (live, opt-in), dashboard typecheck/build
- **Status:** complete.

### 5.5 Browser intelligence: refs, regions, dialogs, OCR — `964eb0c`

- **Created:** `browser-service/src/visual.ts`, `browser-service/visual/ocr.swift`,
  `browser-service/test/intelligence.test.ts`, `browser-service/lab/sites.ts`, `docs/BENCHMARKS_BEFORE_PHASE2.md`
- **Changed:** `browser-service/src/{actions,observe,resolve,runtime,server}.ts`, `browser-service/lab/server.ts`,
  `browser-service/test/bench.ts`, `docs/BENCHMARKS.md`
- **Components:** element refs, region/row extraction, page-type understanding, tabs/history, dialog policy,
  upload/download, OCR fallback for canvas-only buttons, disconnect/reconnect
- **Tests:** `test/intelligence.test.ts`
- **Status:** complete.

### 5.6 Autonomous browser planner — `80a4d0e`

- **Created:** `internal/agent/autopilot.go`, `tests/autopilot_integration_test.go`
- **Changed:** `internal/agent/{llmtools,loop,types}.go`, `internal/planner/{plan,understand}.go`, `internal/tools/builtin.go`,
  `browser-service/src/actions.ts`, `browser-service/src/resolve.ts`, `browser-service/lab/server.ts`, `tests/helpers_test.go`
- **Components:** `ParseObjective`, L1–L5 action selection, approval gates, evidence capture
- **Tests:** `tests/autopilot_integration_test.go` (real browser, lab pages)
- **Status:** complete; later corrected in `be17bf6` for false success on state-changing goals.

### 5.7 Programming intelligence — `860ecf0`

- **Created:** `internal/planner/normalize.go`, `internal/planner/arabic_regression_test.go`,
  `python/apex_exec/assert_bootstrap.py`
- **Changed:** `internal/agent/{llmtools,loop}.go`, `internal/planner/{plan,understand,planner_test}.go`,
  `internal/tools/builtin.go`, `python/apex_exec/runner.py`, `tests/agent_e2e_test.go`
- **Components:** Egyptian/MSA normalisation, assertion introspection, spec-derived independent tests, code-vs-test
  diagnosis
- **Tests:** `internal/planner/arabic_regression_test.go` (44 cases)
- **Status:** complete.

### 5.8 Semantic memory, learning, reliability — `bc8c798`

- **Created:** `internal/semantic/semantic.go`, `internal/memory/learning.go`, `internal/agent/failures.go`,
  `internal/providers/router2_test.go`, `migrations/003_learning.sql`, `tests/longrun_test.go`,
  `cmd/apexeval/{main,memory}.go`, `docs/eval/MEMORY.{json,md}`
- **Changed:** `internal/agent/{agent,autopilot,llmtools,loop,types}.go`, `internal/api/api.go`, `internal/app/app.go`,
  `internal/config/config.go`, `internal/memory/store.go`, `internal/planner/normalize.go`,
  `internal/providers/{adapters,provider,router}.go`, `tests/helpers_test.go`
- **Components:** `semantic.Retriever` (hybrid retrieval, trust levels, `Differences`), learning records/insights,
  router ranking, failure classes, disk hold, global pause
- **Tests:** `tests/longrun_test.go`, `internal/providers/router2_test.go` (chaos), memory eval harness
- **Status:** complete. **Evidence:** automated + evaluation harness; embeddings via local Ollama when available.

### 5.9 Phase 2 close-out: dashboard, eval harnesses — `152f022`

- **Created:** `cmd/apexeval/{programming,providers}.go`
- **Changed:** `cmd/apexeval/{main,memory}.go`, `dashboard/src/{App.tsx,api.ts,i18n.ts,panels.tsx}`,
  `docs/STATUS.md`, `internal/app/app.go`, `internal/events/bus.go`, `internal/planner/plan.go`,
  `internal/providers/mock.go`, `tests/longrun_test.go`
- **Status:** complete.

### 5.10 P0 — bounded model calls, watchdog, liveness — `a6426af`

- **Created:** `internal/providers/liveness_test.go`, `tests/liveness_test.go`
- **Changed:** `internal/agent/{agent,failures,llmtools,loop}.go`, `internal/api/api.go`, `internal/app/app.go`,
  `internal/config/config.go`, `internal/providers/{adapters,provider,providers_test,router}.go`, `tests/helpers_test.go`
- **Components:** streaming stall detection, per-attempt deadlines, task activity/display state, restart guard
- **Tests:** liveness suites (above)
- **Status:** complete. Later fixed: liveness env vars were never loaded (`8a28572`).

### 5.11 P1/P3 — evaluation harness and workspace engineering — `f0fd77f`

- **Created:** `cmd/apexeval/progdata.go`, `internal/workspace/workspace.go`, `python/apex_exec/project.py`,
  `tests/workspace_test.go`
- **Changed:** `cmd/apexeval/{main,programming}.go`, `internal/agent/{llmtools,loop,types}.go`, `internal/api/api.go`,
  `internal/app/app.go`, `internal/config/config.go`, `internal/execution/sandbox.go`, `internal/planner/{plan,understand}.go`,
  `internal/providers/adapters.go`, `internal/tools/builtin.go`, `python/apex_exec/{cli,sandbox}.py`
- **Components:** `workspace.Manager` (`Inspect`, `Relevant`, `ParseEdits`, `Preview`, `Apply`, `Rollback`), 30-task
  programming benchmark with hidden tests
- **Tests:** `tests/workspace_test.go`, programming eval harness
- **Status:** complete. Later hardened: rollback refuses to overwrite edits made after apply (`8a28572`).

### 5.12 P5 — memory evaluation — `a88d6e9`

- **Created:** `cmd/apexeval/{memdata,memory2}.go`, `docs/eval/MEMORY-dev.{json,md}`
- **Changed:** `cmd/apexeval/main.go`, `docs/eval/MEMORY.{json,md}`, `internal/planner/normalize.go`,
  `internal/semantic/semantic.go`
- **Status:** complete; 200-query held-out evaluation with P@k/R@k/MRR reported.

### 5.13 P7 — security review — `abeea54`

- **Created:** `docs/SECURITY.md`, `tests/security_test.go`
- **Changed:** `browser-service/src/server.ts` (Host allow-list), `internal/api/api.go`, `internal/app/app.go`,
  `internal/memory/store.go` (redaction before persistence, file permissions), `tests/helpers_test.go`
- **Tests:** `tests/security_test.go` (DNS-rebinding, WS/CORS regressions)
- **Status:** complete.

### 5.14 P2/P6/P8/P4 — browser benchmark, dashboard states, docs — `be17bf6`, `e7027d1`, `8a28572`, `e03637c`

- **Created:** `cmd/apexeval/browser.go`, `browser-service/lab/{sites2.ts,heldout.ts}`, `docs/{BROWSER,CONFIGURATION,MEMORY,PROVIDERS,WORKSPACE}.md`,
  `docs/eval/{BROWSER-smoke.json,BROWSER-smoke.md,README.md}`, `internal/config/config_test.go`, `tests/sdk_activity_test.go`
- **Changed:** `browser-service/lab/server.ts`, `browser-service/src/server.ts`, `cmd/apexeval/{main,programming,providers}.go`,
  `internal/agent/autopilot.go`, `internal/api/{api.go,openapi.go}`, `internal/workspace/workspace.go`,
  `pkg/apexclient/client.go`, `dashboard/src/{App.tsx,api.ts,i18n.ts,panels.tsx,styles.css}`,
  `tests/{api_test,autopilot_integration_test,workspace_test}.go`, `docs/*.md`, `README.md`
- **Tests:** benchmark harness (35 browser tasks), `internal/api/openapi.go` route-coverage test
- **Status:** complete. **Evidence:** harness results recorded under `docs/eval/`.

### 5.15 Checkpoint before QUREO mode — `7736c58`

- **Created:** `.env.qureo.example`, `docs/QUREO_CONTROL.md`, `internal/qureo/{client.go,client_test.go}`,
  `scripts/{dev-qureo-agent.sh,link-qureo-engine.sh}`
- **Changed:** `.gitignore`, `README.md`, `browser-service/src/runtime.ts`, `internal/agent/llmtools.go`,
  `internal/app/app.go`, `internal/config/{config.go,config_test.go}`, `internal/planner/{plan.go,planner_test.go,understand.go}`,
  `internal/providers/{adapters,provider,providers_test}.go`, `internal/tools/builtin.go`
- **Components:** `qureo.Client` (engine HTTP client: search curriculum, record attempts), QUREO control profile with
  Qwen/SambaNova provider additions, dedicated dev script
- **Tests:** `internal/qureo/client_test.go`, config/provider/planner additions
- **Status:** committed explicitly as **work in progress as found** — the commit message says so.

---

## 6. Capy — QUREO mode inside APEX (7 commits)

### 6.1 Continuous session runtime, doctrine integration, category coverage — `50c40ec`

**Created**
- `AGENTS.md` — project working rules for QUREO mode
- `STATUS.md` — state, evidence split, coverage matrix, limits
- `docs/QUREO_DOCTRINE.md` — human-readable doctrine (now 16 rules)
- `docs/codex-handoff/{INDEX.md,MANIFEST.sha256,original/*}` — Codex material preserved verbatim
- `browser-service/lab/exercises.ts` — deterministic exercise lab pages
- `browser-service/src/section.ts` — section-scoped reading/clicking
- `browser-service/test/navigation.test.ts`
- `internal/agent/qureo.go` — QUREO planner/tool surface and progress view
- `internal/agent/qureo_solve.go` — solver orchestration (reuse, deterministic, grounded model)
- `internal/agent/qureo_loop.go` — the continuous session runtime
- `internal/agent/{qureo_prompt_test.go,qureo_test.go}`
- `internal/qureo/doctrine.go`, `exercise.go`, `solve.go`, `session.go` — doctrine, page-exercise model, solver,
  session state
- `internal/qureo/{doctrine,exercise,solve,session,coverage}_test.go`
- `internal/tools/qureo_mode.go` — QUREO tools (`read_exercise`, `validate`, `fill_editor`, `run`, `verify`,
  `record_attempt`, `reveal_example`, `fill_blanks`); `internal/tools/qureo_mode_test.go`
- `browser-service/browser-service/artifacts/qureo-agent/bin/apex-ocr` (compiled binary used by the visual fallback). Note the
  doubled `browser-service/` prefix: it comes from the relative `BROWSER_ARTIFACTS` path in `.env.qureo.example` being
  resolved from inside `browser-service/`, so this build artifact sits outside the ignored `browser-service/artifacts/`
  directory and was committed by accident.

**Provenance of the first QUREO-mode files.** `browser-service/lab/exercises.ts`, `internal/agent/qureo.go`,
`internal/planner/qureo.go`, `internal/qureo/exercise.go` and `internal/tools/qureo_mode.go` were first written by
Claude on 2026-11-26 between about 12:20 and 12:30 (after checkpoint `7736c58`, never committed by Claude). Claude
stopped when Capy began editing the same files concurrently. Capy then rewrote and extended them, and they entered
history in this commit. Their committed form is Capy's; the initial structure (trigger, Reading → Solving → Validating
→ Editor → Running → Verifying stages, the course lab, verdict classification) originated with Claude.

**Also committed here:** `docs/eval/programming-A-no-independent-tests.json` and
`docs/eval/programming-B-independent-tests.json`. These are **partial** results of an interrupted Phase 2.1 run
(group A 27/30 tasks, group B 18/30), previously left untracked on purpose; they are not a complete benchmark.

**Changed**
- `browser-service/src/{actions,editors,observe,server,util}.ts` — section scoping, editor support, ACE handling
- `browser-service/test/browser.test.ts`
- `dashboard/src/{App.tsx,api.ts,i18n.ts,panels.tsx,styles.css}` — continuous-session panel
- `internal/agent/{agent,llmtools,loop}.go` — registration of QUREO surface
- `internal/api/api.go` — `POST /api/v1/qureo/session/start|stop`, `GET /api/v1/qureo/session`, `GET /api/v1/qureo/doctrine`
- `internal/qureo/*` and `internal/tools/builtin.go` — tool wiring
- `docs/eval/programming-*.json` — evaluation records added

**Components:** `Agent.StartQureoSession/StopQureoSession/QureoSessionView`, `qureoSolveOne` pipeline, `qureoAdvance`,
doctrine `ClassifySection`, `qureo.Deterministic`, `qureo.Classify`, session `Outcome`/`Retries`/`Completed`.

**Tests:** `internal/qureo/*_test.go`, `internal/agent/qureo_test.go`, `tests/qureo_session_test.go` (scripted platform),
`browser-service/test/browser.test.ts`.

**Status:** complete for its scope. **Evidence:** automated tests against a scripted platform + **live** runs on the
signed-in site (recorded in `STATUS.md`): a comment-plus-print exercise and a text-with-arithmetic print exercise solved
with `platform_output_matches_expected`.

### 6.2 Example panel as evidence; variable update — `6107876`

- **Created:** nothing
- **Changed:** `internal/qureo/{exercise.go,solve.go,exercise_test.go}`, `internal/agent/qureo_loop.go`,
  `browser-service/src/section.ts`, `browser-service/lab/exercises.ts`, `browser-service/test/browser.test.ts`, `STATUS.md`
- **Change:** a section read reports `example_text` from the exercise's own "مثال: النتيجة" container (previously the
  panel's value was welded to the hint list that follows it); `qureo.ExpectedOutputs` unions statement-requested prints
  with input-free example outputs and drives both verification and the already-completed check; `arAddToVarRe` makes the
  variable solver apply "أسند إلى X قيمة X مضافا إليها N".
- **Components:** `ExpectedOutputs`, `ConsoleShowsExpected`, `MatchExpectedOutput`, `ruleVariable`, `sectionExampleText`
- **Tests:** `TestConsoleShowsExpectedUsesRevealedExampleOutput`, `TestDeterministicUpdatesAVariableAcrossSteps`,
  `TestQureoSessionRecognizesAnExerciseItsPanelAlreadyCompletes`,
  `TestQureoSessionSolvesAComputedValueAgainstTheRevealedPanel`, browser-service panel test
- **Status:** complete. **Evidence:** automated tests + live panel text observed on the real page.

### 6.3 Learner's comprehension check — `bcef1a5`

- **Changed:** `internal/qureo/{doctrine.go,doctrine_test.go}`, `internal/agent/qureo_loop.go`,
  `tests/qureo_session_test.go`, `STATUS.md`
- **Change:** `LearnerGateReason` names the key-points/"فهمت" screen; a session that cannot advance reports it.
- **Tests:** `TestLearnerGateReasonNamesTheComprehensionCheck`,
  `TestQureoSessionStopsAtTheLearnersComprehensionCheck` (asserts the gate is never clicked)
- **Status:** complete — later superseded by the owner's explicit authorisation (§6.7).

### 6.4 Full browser interaction — `358659d`

- **Created:** `browser-service/src/prepare.ts`, `browser-service/src/links.ts`
- **Changed:** `browser-service/src/{actions,runtime,server}.ts`, `browser-service/lab/exercises.ts`,
  `browser-service/test/browser.test.ts`, `dashboard/src/{api.ts,i18n.ts,panels.tsx}`, `internal/agent/{agent.go,qureo_loop.go}`,
  `internal/api/{api.go,openapi.go}`, `internal/qureo/{doctrine.go,doctrine_test.go}`, `internal/tools/builtin.go`,
  `tests/qureo_session_test.go`, `STATUS.md`
- **Change:** `browser.prepare` walks a lazily mounted page; click fallbacks (`dom-click`, `label-click`) refuse disabled
  or invisible targets and report the strategy that landed; `browser.links` exposes the page's own links; the session
  prepares/re-reads up to three times, advances by following a discovered href, and reports lock/gate/test reasons;
  `GET /api/v1/browser/activity` + dashboard panel show real interactions.
- **Components:** `prepare.ts#prepare`, `links.ts#links`, `actions.ts#alternateClick`, `rt.record`, `qureoOpenFirstUsableLesson`,
  `qureoWaitForNavigation`, `Agent.BrowserActivity`
- **Tests:** browser-service tests (lazy prepare, overlay click, disabled control refused, link discovery, activity),
  `TestQureoSessionMountsALazilyRenderedLesson`, `TestOpenAPICoversEveryRoute`
- **Status:** complete. **Evidence:** automated tests + **live** demonstration (free editor typed, run pressed, platform
  echoed `sum 1..5 = 15`; navigation clicks `/section/106` → `/chapter/511004` → `/chapter/511005`).

### 6.5 Choice selection through the label — `35cb8d3`

- **Changed:** `browser-service/lab/exercises.ts`, `browser-service/test/browser.test.ts`, `STATUS.md`
- **Status:** complete (test lands on the page's own reported selection).

### 6.6 Checkbox gates and lesson cards — `9f9e176`

- **Created:** `browser-service/src/gate.ts`
- **Changed:** `browser-service/src/server.ts`, `browser-service/lab/exercises.ts`, `browser-service/test/browser.test.ts`,
  `internal/agent/qureo_loop.go`, `internal/qureo/{doctrine.go,doctrine_test.go}`, `internal/tools/builtin.go`, `STATUS.md`
- **Change:** `browser.gate` finds an unchecked box with a visible label sharing a container with a disabled button,
  ticks it through a real click, verifies the state, presses the button it unblocks; a platform-disabled box is reported,
  never forced. `qureoOpenFirstUsableLesson` walks lesson cards with memory to avoid loops; `qureo.IsAssessmentLabel`
  excludes graded tests.
- **Tests:** two browser-service gate tests, `TestIsAssessmentLabelLeavesTestsAlone`
- **Status:** complete. **Evidence:** automated tests + **live** finding that the lecture's checkbox is platform-disabled.

### 6.7 Graded assessments on the owner's authorisation — `aceee0a`

- **Created:** `browser-service/src/quiz.ts`
- **Changed:** `browser-service/src/server.ts`, `internal/agent/qureo_loop.go`, `internal/qureo/{doctrine.go,solve.go,solve_test.go}`,
  `internal/tools/builtin.go`, `STATUS.md`
- **Change:** doctrine rule `assessment-authorized` (origin: learner directive 2026-11-26); `browser.quiz` reads a test
  screen (numbered question, options with labels and selection state, the control that advances) and selects an option
  through its own label, verifying the selection; `qureoTakeAssessment` opens/starts a test, answers choice questions via
  `qureo.solve`, and answers code questions through read → solve → validate → enter → run → verify; outcomes recorded as
  `ASSESSMENT_WORKED` with "not human mastery"; `printProgramChoice`/`printVariableChoice` extend the deterministic
  choice solver.
- **Tests:** `TestDeterministicChoiceFromVisibleMaterial`; no session-level test for the assessment loop yet
- **Status:** **partially complete.** Live: question 1 answered and verified, platform advanced to question 2. The code
  question at question 2 is **not** completed — the handler's "inside a test" test omitted the numbered question, so the
  screen fell through to the exercise path. The fix is in the working tree, uncommitted (§7).

---

## 7. Uncommitted work at audit time

`internal/agent/qureo_loop.go` (+15/−4), not committed:

1. `qureoTakeAssessment`: `inside` now also counts a numbered question
   (`qureo.NumberedQuestionQuestion(state["question"])`), so a code question with no options is recognised as part of a
   test. This is the defect described in §6.7.
2. The session's assessment branch, when the handler returns false, waits 1.2 s and continues instead of falling through
   to the exercise path on the same screen; the question read retries five times at 900 ms before the screen is called
   empty.

Compiles; unit suites green. **Not verified live** — the verification run was interrupted by the owner.

---

## 8. Consolidated file index — which agents touched what

| File | Agents | Contribution |
| --- | --- | --- |
| `AGENTS.md` | Capy | QUREO-mode project rules |
| `STATUS.md` | Capy | Milestone state, evidence split, coverage matrix, limits (updated in every Capy commit) |
| `README.md`, `Makefile`, `.env.example` | Claude | Project entry, build, configuration |
| `.env.qureo.example` | Claude | QUREO control profile env |
| `docs/QUREO_CONTROL.md` | Claude | First QUREO profile |
| `docs/QUREO_DOCTRINE.md` | Capy | Unified doctrine (Codex rules + origins) |
| `docs/codex-handoff/**` | Codex (content), Capy (preservation) | Original instruction set + manifest + index |
| `docs/{API,ARCHITECTURE,BROWSER,CONFIGURATION,INTEGRATION,MEMORY,PROVIDERS,SECURITY,TROUBLESHOOTING,WORKSPACE,BENCHMARKS*}.md` | Claude | Platform documentation |
| `docs/eval/**` | Claude (harnesses), Capy (programming eval records) | Evaluation outputs |
| `cmd/apexd/main.go` | Claude | Server entry |
| `cmd/apexeval/**` | Claude | Evaluation harness (memory, programming, providers, browser) |
| `internal/agent/agent.go` | Claude, Capy | Agent core; Capy added `BrowserActivity` and QUREO loop wiring |
| `internal/agent/loop.go`, `llmtools.go`, `types.go`, `failures.go` | Claude | Task loop, LLM tools, types, failure classes |
| `internal/agent/autopilot.go` | Claude | Browser autopilot (observe→decide→act→verify) |
| `internal/agent/qureo.go`, `qureo_solve.go`, `qureo_loop.go`, `qureo_prompt_test.go`, `qureo_test.go` | Capy | QUREO planner surface, solver orchestration, continuous session runtime |
| `internal/api/api.go`, `openapi.go` | Claude, Capy | REST API; Capy added QUREO session routes, browser activity, doctrine |
| `internal/app/app.go` | Claude | Wiring |
| `internal/browser/client.go` | Claude | Browser service HTTP client |
| `internal/config/config.go` | Claude | Configuration |
| `internal/events/bus.go` | Claude | Event bus |
| `internal/execution/sandbox.go` | Claude | Sandbox bridge |
| `internal/memory/{store,learning}.go` | Claude | Memory store, learning records |
| `internal/metrics/metrics.go` | Claude | Metrics |
| `internal/planner/{plan,understand,normalize}.go` | Claude | Planning, goal understanding, Arabic normalisation |
| `internal/providers/**` | Claude | Providers, router, adapters, mock (incl. Qwen/SambaNova) |
| `internal/research/research.go` | Claude | Research tool |
| `internal/security/security.go` | Claude | Permissions/policy |
| `internal/workspace/workspace.go` | Claude | Workspace edits, diffs, rollback |
| `internal/semantic/semantic.go` | Claude | Semantic retrieval |
| `internal/qureo/client.go` | Claude | QUREO engine client |
| `internal/qureo/{doctrine,exercise,solve,session}.go` | Capy | Doctrine, page-exercise model + classification, solver, session state |
| `internal/tools/builtin.go` | Claude, Capy | Browser/platform tools; Capy added `browser.prepare`, `browser.links`, `browser.gate`, `browser.quiz` |
| `internal/tools/qureo_mode.go` | Capy | QUREO tools (read, validate, fill, run, verify, record, reveal example, fill blanks) |
| `internal/tools/registry.go` | Claude | Tool registry |
| `browser-service/src/{actions,observe,resolve,runtime,server,util,editors}.ts` | Claude (base), Capy (section scoping, click fallbacks, activity, `example_text`, routes) | Browser service |
| `browser-service/src/{prepare,links,gate,quiz}.ts` | Capy | Page preparation, link discovery, checkbox gates, assessment reading |
| `browser-service/src/visual.ts`, `visual/ocr.swift` | Claude | OCR fallback |
| `browser-service/lab/**` | Claude (base sites), Capy (`exercises.ts` course lab) | Deterministic lab pages |
| `browser-service/test/{browser,intelligence,navigation}.test.ts` | Claude (base), Capy (navigation + QUREO cases) | Tests |
| `dashboard/src/**` | Claude (base, states), Capy (session panel, browser-actions panel) | Dashboard |
| `pkg/apexclient/client.go` | Claude | Go SDK |
| `examples/qureo-adapter/**` | Claude | Integration example |
| `migrations/*.sql` | Claude | Schema |
| `python/apex_exec/**` | Claude | Sandbox, validation, project tooling |
| `scripts/dev-qureo-agent.sh`, `scripts/link-qureo-engine.sh` | Claude | QUREO dev stack |
| `scripts/{dev,install-launchd,uninstall-launchd,setup-macos,smoke-live}.sh` | Claude | Operations |
| `tests/**` | Claude (most), Capy (`qureo_session_test.go` additions, gate/lazy/assessment cases) | Integration tests |

---

## 9. How the pieces fit

```
owner ──► dashboard (Claude, Capy panels)
             │ REST (/api/v1/*)
             ▼
        internal/api ──► internal/app ──► internal/agent
                                            ├─ loop.go / autopilot.go (Claude): general tasks
                                            └─ qureo.go / qureo_loop.go (Capy): QUREO sessions
                                                   │ tools
                                                   ▼
                     internal/tools (registry, browser.*, qureo.*)
                        │                     │                    │
                        ▼                     ▼                    ▼
             browser-service (Claude base,   internal/qureo      qureo engine client
             Capy: prepare/links/gate/quiz)  (Capy: doctrine,    (Claude): curriculum
                        │                    solver, session)    evidence + attempts
                        ▼
             Playwright over CDP ──► one signed-in Chromium tab (the only controller)
```

Evidence discipline that spans both agents: platform output matching is labelled
`platform_output_matches_expected`, distinct from a platform verdict; automated completion is recorded apart from human
mastery; `qureo.IsAssessmentLabel`/`ASSESSMENT_WORKED` keep graded work labelled as AI-completed.

---

## 10. Known bugs, limitations, remaining work

| Area | State | Detail |
| --- | --- | --- |
| Assessment code questions | **Unfinished** | The handler now recognises a numbered question as part of a test (uncommitted fix); live confirmation of a code question inside the test is still missing. Questions 2–8 of the mid-course test are open. |
| Assessment answer correctness | Limited evidence | Choice answers come from `qureo.solve`: deterministic when the visible material settles it, model otherwise. Only question 1 has been accepted by the platform so far. |
| Live category coverage | Blocked by platform | Multiple-choice, read-only-example and expected-error categories have no live example; chapter 5's lessons are locked until the mid-course test is passed. |
| Reachable page | Exhausted | All three exercises on `chapter/511004/lecture/511004010` are read-only (platform-locked); the lecture's summary checkbox is platform-disabled, so it cannot be ticked by anyone. |
| Model fallback speed | Open | The local model path can take a minute per candidate; no timeout tuning yet for assessment loops. |
| Codex scripts | Archived, not executed | By design: APEX is the single controller. Their techniques are re-implemented, not imported. |
| `docs/eval/*` | Historical | Recorded at the time of each harness run; not regenerated since. `programming-A/B-*.json` are partial (interrupted at 27/30 and 18/30); `PROGRAMMING.md` was never regenerated from them. |

---

## Appendix A — test inventory

Go: `internal/agent/qureo_test.go`, `qureo_prompt_test.go`; `internal/config/config_test.go`;
`internal/memory/store_test.go`; `internal/planner/{planner,arabic_regression,qureo}_test.go`;
`internal/providers/{providers,liveness,router2}_test.go`; `internal/qureo/{client,coverage,doctrine,exercise,session,solve}_test.go`;
`internal/security/security_test.go`; `internal/tools/qureo_mode_test.go`;
`tests/{agent_e2e,api,autopilot_integration,helpers,liveness,longrun,qureo_flow,qureo_session,sdk_activity,security,workspace}_test.go`;
`examples/qureo-adapter/adapter_test.go`; `tests/live/live_test.go` (opt-in live).

TypeScript: `browser-service/test/{browser,intelligence,navigation}.test.ts`, `browser-service/test/bench.ts`.
Python: `python/tests/test_exec.py`.

Reproduce: `go test ./...`; `cd browser-service && node --test --test-concurrency=1 --test-timeout=60000 test/browser.test.ts`;
`npx tsc --noEmit` in `browser-service` and `dashboard`; `npm run build` in `dashboard` (requires `node@22`).

## Appendix B — evidence of live (not mocked) execution

From `STATUS.md` and session records (`data/qureo-agent/qureo-session.json`):

- Comment-plus-print exercise and text-with-arithmetic print exercise solved with `platform_output_matches_expected`.
- One session recorded all three exercises of the reading page from the platform's own result area (`ALREADY_COMPLETED`),
  0 attempts.
- Free editor: code typed through the editor's own value, run pressed, platform echoed `sum 1..5 = 15`.
- Navigation: clicks on "بدء التعلم" and "5 جملة if" moved the app `/section/106` → `/chapter/511004` → `/chapter/511005`.
- Comprehension check: reported as blocked with its exact wording; the checkbox then observed to be platform-disabled.
- Mid-course test: question 1 answered through its own label, selection verified, platform advanced to question 2.

Everything else in this repository is proven by automated tests against deterministic local labs or a scripted platform,
or by evaluation harnesses whose outputs are stored under `docs/eval/`.
