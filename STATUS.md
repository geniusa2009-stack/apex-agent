# APEX — QUREO autonomous worker: status

Updated: 2026-11-26

## What runs today

APEX is the single browser controller for a signed-in QUREO session. QUREO mode is a supervised, continuous worker:
it reads one exercise at a time from the page, decides what that section needs according to the doctrine, solves,
validates, enters, runs once, verifies against the platform's own response, records the outcome, and moves to the next
exercise — and to the next lesson when the page is finished. It stops only when stopped, when nothing eligible is
reachable, or when a real blocker is recorded with its reason.

- Continuous session API: `POST /api/v1/qureo/session/start`, `POST /api/v1/qureo/session/stop`, `GET /api/v1/qureo/session`.
- Doctrine API: `GET /api/v1/qureo/doctrine` (15 rules, each with its origin).
- Dashboard: the "Continuous QUREO session" panel shows state, current step and exercise, attempts, verified successes,
  failures, skips, runtime, last success and the blocked reason, with start/stop controls.
- Session state is durable (`data/qureo-session.json`); a restart resumes with the same record and an honest
  "stopped: the process restarted while the session was running" note.

## Instruction system

`docs/QUREO_DOCTRINE.md` is the human-readable set, `internal/qureo/doctrine.go` the executable one, and
`docs/codex-handoff/original/` holds the original Codex bot's instruction files verbatim (SHA-256 in
`docs/codex-handoff/MANIFEST.sha256`). The doctrine is put in front of every model call by `llm.qureo_solve`.

Section policy, applied before anything is typed (`qureo.ClassifySection`):

| Section | Action |
| --- | --- |
| code exercise | solve → validate → enter → run once → verify |
| multiple choice | choose the visible option, run/verify |
| read-only example run | press the run control on the page's own program |
| expected-error demonstration | run it unchanged; completion is the platform showing the error |
| fill-in-the-blank | fill only a value the page's own shown program uniquely determines |
| self-confidence survey | skip and move on |
| locked / not an exercise | skip and report |

Expected results: the statement's own quoted text, its example block, or the exercise's "مثال: النتيجة" panel, which
`qureo.reveal_example` opens through the real control and reads (never toggling an already-open panel). Without a
visible expected result the exercise is recorded inconclusive — "the platform showed no pass or fail and the page
shows no expected result to compare the output with" — and the session continues.

## Evidence: what is live, what is fixture

Live, on the signed-in QUREO page (`chapter/511004/lecture/511004010`):

- Solved end to end with platform evidence: a comment-plus-print exercise (`platform_output_matches_expected`) and a
  text-with-arithmetic print exercise (`print("Cookies and juice cost " + str(120+80) + " codycoins")`), in one
  session, with no further command.
- Detected already-finished exercises from the platform's own result area and skipped them without re-running.
- Opened the "مثال: النتيجة" panel automatically and read the value it showed.
- Recorded an inconclusive exercise with its exact reason and kept going.

Fixture (integration tests, clearly not live platform results): every category runs through the real session
runtime against a scripted platform — solving across a lesson boundary, survey skipping, hidden-example reveal,
inconclusive-then-continue, and a repeating solver being closed rather than resubmitted.

## Category coverage

| Category | Deterministic solver | Session path | Live evidence |
| --- | --- | --- | --- |
| print and comments | `comment-then-print`, `print-literal` | yes | yes |
| variables | `variable-assignment` (Arabic `أسند X إلى name`) | yes | fixture |
| arithmetic | `print-arithmetic`, `print-text-arithmetic` | yes | yes |
| conditions | `condition-threshold-ar` (Arabic comparisons translated to Python operators) | yes | fixture |
| loops | `loop-range`, `loop-sum` (Arabic `من A إلى B`) | yes | fixture |
| functions | `function` (including a function that prints a visible text) | yes | fixture |
| lists | `list-sum`, `list-max`, `list-min`, `list-length`, `list-first` | yes | fixture |
| fill-in-the-blank | `qureo.fill_blanks` (only from a unique visible program) | yes | fixture |
| multiple choice | `deterministicChoice` when the statement states the value | yes | — |
| read-only example | doctrine `run_as_is` | yes | — |
| expected-error demo | doctrine `show_error` | yes | — |

A statement whose values are not visible is escalated, never guessed: `Deterministic` declines, and a conditional
statement is never answered with a flat print.

## Checks

- `go test ./...` — green.
- `cd browser-service && node --test test/browser.test.ts` — 32 tests green.
- `npx tsc --noEmit` in `browser-service` and `dashboard`, `npm run build` in `dashboard` — green.
- Requires `node@22` on PATH for the sandbox and browser tooling.

## Known limits and next tasks

1. Exercises whose result the platform persists (it keeps showing an old value after a reset) are recorded as already
   completed; a fresh live solve cannot be produced there without erasing the platform's own evidence.
2. Chapters beyond the current one are locked on this account, so live coverage is limited to reachable content;
   the remaining categories are proven against the scripted platform until more lessons unlock.
3. Multiple-choice and read-only/expected-error paths still need a live example on this account.
4. The model ladder's local fallback (Ollama) is slow; sessions can sit a minute per model-derived candidate.
