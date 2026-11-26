# APEX — QUREO autonomous worker: status

Updated: 2026-11-26 (milestone 3)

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

Expected results come from one place: `qureo.ExpectedOutputs`, the union of the texts the statement asks the program
to print and the outputs of the exercise's own input-free examples. The panel is read from its own container
(`example_text` on a section read), so the value it shows arrives alone instead of being glued to the numbered hint
list that follows it. `qureo.reveal_example` opens the panel through the real control and never toggles one that is
already showing. Without a visible expected result the exercise is recorded inconclusive — "the platform showed no
pass or fail and the page shows no expected result to compare the output with" — and the session continues.

## Evidence: what is live, what is fixture

Live, on the signed-in QUREO page (`chapter/511004/lecture/511004010`):

- Solved end to end with platform evidence: a comment-plus-print exercise (`platform_output_matches_expected`) and a
  text-with-arithmetic print exercise (`print("Cookies and juice cost " + str(120+80) + " codycoins")`), in one
  session, with no further command.
- One session handled all three exercises of the page back to back and recorded each from the platform's own result
  area, with no re-run and no second command: "the platform already shows Good evening…", "…Cookies and juice cost
  200 codycoins…", "…10…", then stopped with "every exercise on this page is finished or out of attempts, and no next
  lesson is reachable". Final live counters: 3 recorded, 0 attempted, 0 failed.
- Opened the "مثال: النتيجة" panel automatically and read the value it showed (`مثال: النتيجة / 10`).
- Recorded an inconclusive exercise with its exact reason and kept going.
- Reported the lesson's own comprehension check instead of forcing it: after the exercises were done the session
  stopped `blocked` with "the lesson ends with its own comprehension check: it waits for the learner to confirm
  «فهمت» and then answer its questions, which unlocks the next lesson. That confirmation is the learner's own, so this
  session reports it instead of making it".
- Reported locked exercises as locked when the platform made them read-only after they were finished
  ("the editor and its run control are both disabled: this exercise is locked"), rather than inventing an outcome.

Fixture (integration tests, clearly not live platform results): every category runs through the real session
runtime against a scripted platform — solving across a lesson boundary, survey skipping, hidden-example reveal,
inconclusive-then-continue, and a repeating solver being closed rather than resubmitted.

## Category coverage

| Category | Deterministic solver | Session path | Live evidence |
| --- | --- | --- | --- |
| print and comments | `comment-then-print`, `print-literal` | yes | yes |
| variables | `variable-assignment` (Arabic `أسند X إلى name`), including a later `أسند إلى X قيمة X مضافا إليها N` / `أضف N إلى X` update | yes | observed live (solved program produced the panel's `10`); update step proven by fixture |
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
- `cd browser-service && node --test test/browser.test.ts` — 33 tests green.
- `npx tsc --noEmit` in `browser-service` and `dashboard`, `npm run build` in `dashboard` — green.
- Requires `node@22` on PATH for the sandbox and browser tooling.

## Milestone 2: what the live run exposed and what changed

The continuous session's first real multi-exercise run found two defects that fixtures had not:

1. A computed-value exercise has no expected text in its wording — only its "مثال: النتيجة" panel shows one. The
   already-finished check looked only at statement literals, so a console already showing the expected value was
   invisible and the session re-solved work the platform had accepted. Fixed by making `ExpectedOutputs` the single
   source of expected results and using it for the already-finished check.
2. The panel's value was being scraped from the whole section, which glued the numbered hint list onto it
   (`10 / 1 / لإسناد قيمة إلى متغير… / يوجد تلميح 2`), so it could never equal the console's `10`. Fixed in the
   browser service: a section read now reports `example_text` from the panel's own container, and the reveal step
   prefers it. Confirmed on the live page: `مثال: النتيجة / 10`.
3. The variable solver ignored a later step that changes the value ("…قيمة apples مضافا إليها 8" produced
   `apples = 2` only). It now emits the update, so the program computes `10` itself instead of printing a value it
   never computed.

Tests: `TestConsoleShowsExpectedUsesRevealedExampleOutput`, `TestDeterministicUpdatesAVariableAcrossSteps`,
`TestQureoSessionRecognizesAnExerciseItsPanelAlreadyCompletes`,
`TestQureoSessionSolvesAComputedValueAgainstTheRevealedPanel`, and a browser-service test that the panel's own text
excludes the hint list.

## Milestone 3: the platform's own comprehension check

The end of the reachable lecture is not an exercise: it is "تحقق من النقاط الأساسية", a key-points step with a
declaration checkbox and a "فهمت" button, followed by a message that eight questions and seven correct answers unlock
the next lesson. On the live page that button is `disabled` with `pointer-events: none` until the declaration is
ticked, and a click on it times out because the platform refuses it.

That declaration is a statement about a person's understanding, and the questions behind it are the course's
assessment, so the doctrine's `no-bypass` rule applies and this project's own separation of automated work from human
mastery applies twice over. The agent does not tick it.

What changed: `qureo.LearnerGateReason` recognizes the gate (the key-points wording plus a "فهمت" control), and a
session that can no longer advance now ends `blocked` with that reason instead of the vaguer "no next lesson is
reachable". Tests: `TestLearnerGateReasonNamesTheComprehensionCheck` and
`TestQureoSessionStopsAtTheLearnersComprehensionCheck`, which also asserts the gate is never clicked.

## Known limits and next tasks

1. Exercises whose result the platform persists (it keeps showing an old value after a reset) are recorded as already
   completed; a fresh live solve cannot be produced there without erasing the platform's own evidence.
2. Chapters beyond the current one are locked on this account, so live coverage is limited to reachable content;
   the remaining categories are proven against the scripted platform until more lessons unlock. On the one reachable
   page all three exercises are now finished, so its live evidence is the session recognizing them rather than
   solving them fresh.
3. Multiple-choice and read-only/expected-error paths still need a live example on this account, and reaching one
   requires the learner to pass the lesson's own comprehension check first: the agent will not declare it for them.
4. The model ladder's local fallback (Ollama) is slow; sessions can sit a minute per model-derived candidate.
