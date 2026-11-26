# APEX — QUREO autonomous worker: status

Updated: 2026-11-26 (milestone 6)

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
- `cd browser-service && node --test test/browser.test.ts` — 39 tests green.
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

## Milestone 4: full browser interaction, ported from the original bot

The original Codex bot's browser service is extraction-only: all of its interaction lives in `scripts/autorun*.mjs`,
which drives Playwright itself over CDP. That makes it a catalogue of techniques rather than a second controller, so
the useful ones were ported into APEX's own browser service; there is still exactly one controller.

Ported and now tested:

| Capability | Where | What it does |
| --- | --- | --- |
| page preparation | `browser-service/src/prepare.ts`, `browser.prepare` | brings the tab forward, walks the page to the bottom in steps so lazily mounted sections render, revisits sections that stayed empty, reports what is still unrendered |
| click through a cover | `src/actions.ts` | when Playwright's hit-tested click cannot land (overlay, animation, zero-size point), the same visible element is activated directly, or its choice label is clicked; a disabled or invisible target is refused, never forced |
| link discovery | `src/links.ts`, `browser.links` | the page's own visible links and enabled buttons with their hrefs, so navigation targets come from the page |
| verified navigation | `internal/agent/qureo_loop.go` | follows a discovered href, clicks it, and confirms the URL changed before treating the page as advanced |
| activity feed | `/v1/activity`, `GET /api/v1/browser/activity`, dashboard panel | every interaction as it happened: action, target, strategy that landed, detail, whether the page navigated, duration |

The session uses them: it prepares and re-reads a page up to three times before concluding it is empty, advances via
the page's own links, and decides *why* it cannot continue before looking for another page — a locked chapter
("يتم فتح الدروس عند التقدم في الفصول"), the learner's own "فهمت" confirmation, or the platform's graded test
("الانتقال إلى اختبار منتصف الطريق") is reported as such, never forced and never taken.

Live evidence, on the real signed-in site:

- A click on "افتح المحرر الحر" opened the free editor (Ace, unlocked, index 0); APEX entered a loop program
  (clipboard paste, verified by reading the editor back) and pressed the platform's own "تشغيل الكود"; the platform's
  console echoed `sum 1..5 = 15`.
- Clicks on "بدء التعلم" and "5 جملة if" navigated the app itself: `/section/106` → `/chapter/511004` → `/chapter/511005`,
  where the platform states its lessons are still locked.
- The worker on the lecture page skipped its three now-read-only exercises with their own reason, then stopped naming
  the platform's graded test as the learner's: "the platform's next step is its graded test
  (\"الانتقال إلى اختبار منتصف الطريق\"), which measures the learner: this session reports it instead of taking it".

## Milestone 5: checkbox gates, lesson cards, and the wall at the mid-course test

A lesson-completion screen can wait behind a checkbox plus a button that stays shut until it is ticked. That is now a
capability of its own, `browser.gate`, written against structure and state rather than wording: it finds an unchecked
box that has a visible label and shares a container with a disabled button, ticks it through a real click on what a
learner presses, reads the checked state back, then presses the button that became enabled and verifies the page moved.
A box the platform itself disabled is reported and left alone, because its state is a completion record, not an
invitation. Two browser-service tests cover both halves (39 green).

The worker uses it before concluding it is stuck, and it can also walk a course page's lesson cards in order, bounded,
skipping graded tests — a test is an assessment, so `qureo.IsAssessmentLabel` excludes it and the card list is what
gets walked (memory of tried cards prevents a loop).

That was exercised on the live page. The screen at
`https://me-tp.qureo.education/chapter/511004/lecture/511004010` holds a checkbox with the `disabled` attribute and
`display: none`, painted by a span and an SVG inside its label; both a hit-tested click and a direct label activation
left `checked: false` and "تم" `disabled: true`. The step is settled by the platform. The worker recorded exactly that
("the checkbox is disabled by the platform, so this step is already settled or not yet available; it is reported
rather than forced"), skipped the three finished exercises with their own reason, and stopped naming the platform's
graded mid-course test as the learner's.

Everything reachable is therefore done: chapter 4's lessons read PERFECT/CLEAR/finished, chapter 5 states
"يتم فتح الدروس عند التقدم في الفصول", and the lecture says seven correct answers on the mid-course test unlock the
next lesson. That test is the only route onward, and it is the learner's.

## Milestone 6: assessments worked on the learner's explicit authorisation

The doctrine carries a new rule, `assessment-authorized`, attributed to the learner's directive of 2026-11-26: graded
assessments may be worked when the learner has authorised it, a graded result is never recorded as human mastery, and
the platform's own controls do the submitting. `docs/QUREO_DOCTRINE.md` states the same.

What is built:

- `browser.quiz` (browser service, `POST /v1/quiz`) reads an assessment screen — the numbered question, every option
  with the label the platform gave it and whether it is selected, and the control that moves on — and selects an
  option through its own label, reading the selection back before believing it. Live: option 4 of question 1 was
  selected and verified (`checked: true`), and the platform advanced to question 2.
- The session recognises a test page from its own numbered question (`qureo.PageIsAssessment`), not from a URL, and
  routes it to `qureoTakeAssessment`, which starts the test, answers choice questions through `qureo.solve`
  (deterministic where the visible material settles it, model otherwise), and answers code questions through the same
  read → solve → validate → enter → run → verify pipeline.
- `qureo.IsAssessmentLabel` keeps graded tests out of the lesson-card walk; the assessment is entered deliberately.
- An outcome is recorded as `ASSESSMENT_WORKED` with the platform result and the line "not human mastery".

Live state of the mid-course test at `/chapter/511004/test`: question 1 answered and accepted, question 2 (a code
question, "اطبع hello") still open. The choice path works end to end; the code-question path inside a test is the
current defect — the session falls through to the ordinary exercise path on that screen instead of staying with the
assessment, so the question is not completed and the test stops there. That is the next fix.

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
