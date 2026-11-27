# APEX Agent

A local, autonomous personal AI agent for macOS. It understands Arabic and English, writes code and **actually tests it** in an isolated sandbox, researches topics with cited sources, operates a real browser through Playwright, verifies outcomes instead of assuming them, and learns from verified results in persistent SQLite memory.

Independent project: it does not depend on, or modify, QUREO. See [docs/INTEGRATION.md](docs/INTEGRATION.md) for how a host app can embed it.

```
Dashboard (React) ─┐
                   ├─ apexd (Go): agent loop · planner · provider router · tools · SQLite memory · REST/WS API
Host app / curl ───┘      ├─ browser-service (TypeScript + Playwright): persistent Chromium operator
                          └─ python/apex_exec (Python): AST validation + sandboxed execution
```

## Quick start (Apple Silicon macOS)
```bash
make setup     # installs deps, Chromium for Playwright, builds service + dashboard, creates .env
make dev       # starts browser service + API; open http://127.0.0.1:7070
```
Optional: put any of `GROQ_API_KEY`, `GEMINI_API_KEY`, `COHERE_API_KEY` in `.env`, and/or run Ollama (`ollama pull qwen2.5-coder:3b`). With no AI provider at all, APEX still validates and runs code, browses, searches (extractive answers) and uses memory, and it says so in its answers.

Run as a persistent login service (launchd, auto-restart):
```bash
make install-service          # visible browser;  scripts/install-launchd.sh --headless for headless
make uninstall-service
```

### QUREO browser-control profile

The optional QUREO profile attaches APEX to an already-authenticated dedicated
Chromium session over CDP, using a separate local port and data directory. It
does not import QUREO secrets and is intentionally the sole browser controller
while active. See [QUREO control](docs/QUREO_CONTROL.md).

## Try it
```bash
curl -s localhost:7070/api/v1/chat -H 'Content-Type: application/json' \
  -d '{"message":"Write a Python function that returns the n-th Fibonacci number"}' | jq -r .result
curl -s localhost:7070/api/v1/chat -H 'Content-Type: application/json' \
  -d '{"message":"شغل هذا الكود:\n```python\nprint(sum(range(10)))\n```"}' | jq -r .result
curl -s localhost:7070/api/v1/chat -H 'Content-Type: application/json' \
  -d '{"message":"search for python asyncio TaskGroup"}' | jq -r .result
curl -s localhost:7070/api/v1/chat -H 'Content-Type: application/json' \
  -d '{"message":"open https://example.com and click \"Learn more\""}' | jq -r .result
```

## What it does (verified, see "Status")
| Area | Highlights |
|---|---|
| Agent loop | OBSERVE → UNDERSTAND → PLAN → SELECT → ACT → VERIFY → REFLECT → STORE, each stage typed. Checkpoint before every action. Pause/resume/cancel, approvals, global emergency stop. Tasks survive restarts, and in-flight state-changing actions are never silently repeated. |
| Reasoning | Deterministic EN/AR intent classification and plans; LLM refinement only for ambiguous requests (validated output). Bounded repair loops that must change the action: an identical failed action is refused. |
| Providers | Groq, Gemini, Cohere, Ollama adapters. Ranking by task type, latency and health. Bounded retries with jittered backoff. Circuit breaker that respects 429/`Retry-After` and auth failures. Health history. Keys never logged or exposed. |
| Programming | Python, Go, JS, TS, Dart, C, C++, SQL, Bash executed in the sandbox; HTML/CSS validated. Generate → test → repair from the *real* error output. Debug (reproduce → fix → re-verify), explain, review, refactor, tests, performance, compare. Code is labelled **Tested** only when it ran and passed. |
| Sandbox | Separate process; macOS `sandbox-exec` (no network, writes only to a temp dir, credential stores unreadable); CPU/file/time limits; RSS watchdog; output caps. |
| Browser | Persistent Chromium or CDP attachment. Visible-only observation with incremental mode. Role/label/name-first locators with explicit ambiguity errors. Event-driven waits (no fixed sleeps). Verified actions, idempotency keys, Monaco/CodeMirror/textarea/contenteditable adapters, crash and CDP recovery, per-stage latency metrics. |
| Research | DuckDuckGo + Wikipedia (+ optional SearXNG). Official docs ranked first. Pages read and cited with retrieval timestamps. Web text treated as untrusted data. Extractive fallback without an LLM. |
| Memory | SQLite + FTS5 (Arabic-capable): tasks, steps, observations, tool executions, solutions (verified only with evidence), knowledge + sources, metrics, provider health, audit, separate learning progress. Exact vs similar matches; verified matches are re-run before reuse; users can correct and delete. |
| Dashboard | Bilingual (RTL), live via WebSocket: conversation, plan and current step, provider used, browser state, tool history, evidence, errors/recovery, latency p50/p95/p99, memory management, controls. |

## Tests
```bash
make test        # Go (race) + Python + Playwright — providers mocked, sandbox and browser real
make test-live   # live provider smoke tests; each provider runs only if configured
make bench       # browser latency benchmark → docs/BENCHMARKS.md
```
| Suite | What is real vs mocked |
|---|---|
| `go test ./...` (55 tests) | **Mocked:** AI providers (`providers.Mock`) and, in `tests/`, the browser service (a fake HTTP server implementing its contract). **Real:** SQLite, Python sandbox, agent loop, API, WebSocket. Adapter tests use local HTTP servers mimicking each provider's documented wire format. They are not live calls. |
| `python -m unittest` (26 tests) | Real sandboxed processes. |
| `browser-service` (27 tests) | Real Chromium against the deterministic local lab (`browser-service/lab`). |
| `make test-live` | Real providers. On this machine only Ollama was configured; Groq/Gemini/Cohere were skipped (no keys). |

## Exact dependency versions
| Component | Version |
|---|---|
| Go toolchain (developed with) | 1.27.0 (`go.mod`) |
| modernc.org/sqlite (pure Go, no cgo) | v1.63.0 |
| github.com/coder/websocket | v1.8.14 |
| golang.org/x/net | v0.62.0 |
| Node.js | ≥ 22.18 (tested 22.23.4; native TypeScript type stripping) |
| playwright | 1.65.1 (Chromium revision 1255) |
| typescript | 5.9.3 |
| react / react-dom | 19.2.9 |
| vite / @vitejs/plugin-react | 7.3.8 / 5.2.0 |
| codemirror (lab only) / monaco-editor (lab only) | 5.65.21 / 0.52.2 |
| Python | ≥ 3.11 (tested 3.13.5), standard library only |

Lockfiles: `go.sum`, `browser-service/package-lock.json`, `dashboard/package-lock.json`.

## Layout
```
cmd/apexd            service entrypoint
internal/agent       execution loop, stages, LLM tools, answer composer
internal/planner     understanding (EN/AR) + plans
internal/providers   Groq/Gemini/Cohere/Ollama adapters, router, mock
internal/tools       registry (schemas, permissions, timeouts, dedupe) + built-in tools
internal/execution   Go bridge to the Python sandbox
internal/browser     Go client for the browser service
internal/research    search engines, safe fetcher, extraction
internal/memory      SQLite store
internal/api         REST + WebSocket + OpenAPI
internal/security    redaction, path guard, risk policy
internal/metrics     p50/p95/p99
internal/app         wiring
python/apex_exec     validate.py, runner.py, sandbox.py, cli.py
browser-service/     src (runtime, observe, resolve, actions, editors, server), lab, test, bench
dashboard/           React app
migrations/          SQLite migrations (embedded)
configs/             launchd templates
scripts/             setup, dev, launchd install/uninstall, live smoke
pkg/apexclient       stable Go client
examples/qureo-adapter  generic host-app adapter (tested)
internal/workspace   multi-file inspect/preview/apply/rollback
internal/semantic    hybrid retrieval + requirement-difference checker
cmd/apexeval         evaluation suites (programming, browser, memory, providers)
docs/                see the table below; docs/eval holds benchmark results
```

## Docs
| Doc | Content |
|---|---|
| [STATUS](docs/STATUS.md) | What works, measured results, known gaps, exact continuation steps |
| [Architecture](docs/ARCHITECTURE.md) | Components, agent loop, liveness, workspace engineering, browser service, memory |
| [API](docs/API.md) · `GET /api/v1/openapi.json` | REST + WebSocket reference |
| [Configuration](docs/CONFIGURATION.md) | Every environment variable |
| [Providers](docs/PROVIDERS.md) | Setup and measured routing |
| [Browser](docs/BROWSER.md) | Autopilot levels, safety, recovery, limits |
| [Stagehand trial](docs/STAGEHAND.md) | Opt-in grounded navigation advisor, setup, safety and live lab evidence |
| [Memory](docs/MEMORY.md) | Storage, trust levels, retrieval, reuse blocking |
| [Workspace](docs/WORKSPACE.md) | Multi-file changes with diffs, tests and rollback |
| [Security](docs/SECURITY.md) | Whole-system review and regression tests |
| [Integration (QUREO)](docs/INTEGRATION.md) | Host integration via API or Go SDK |
| [Evaluation](docs/eval/README.md) | Benchmark methodology; results in `docs/eval/` |
| [Benchmarks](docs/BENCHMARKS.md) · [Troubleshooting](docs/TROUBLESHOOTING.md) | Browser latency; common problems |
