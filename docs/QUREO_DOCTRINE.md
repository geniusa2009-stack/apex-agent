# QUREO doctrine (unified instructions)

This is the instruction system the running APEX agent follows in QUREO mode. It merges the original Codex-built
bot's rules (preserved verbatim in [`codex-handoff/original/`](codex-handoff/original/) with checksums in
[`codex-handoff/MANIFEST.sha256`](codex-handoff/MANIFEST.sha256)) with the rules APEX's architecture requires. The
executable copy is `internal/qureo/doctrine.go`; `internal/agent/qureo.go` puts it in front of every model call, and
`qureo.doctrine` returns the same text with each rule's origin.

## Rules

| Rule | Statement | Origin |
| --- | --- | --- |
| evidence-first | Only report an exercise as done when the platform's own visible response supports it. | Codex |
| no-hidden-answers | Use only visibly rendered content and normal controls; never read hidden answers, cookies, storage or private APIs. | Codex |
| no-bypass | Never bypass sign-in, locked lessons or assessments; a locked exercise is skipped and reported. | Codex |
| source-grounded | Solve from the exercise's own visible statement and example; no invented syntax, values or lines. | Codex |
| preserve-lines | Keep any line the statement says not to change exactly as shown. | Codex |
| readonly-example | A read-only editor that asks only to run the shown program is executed as-is, never rewritten. | Codex |
| expected-error | An exercise asking to find an error is complete when the platform shows that error for the unchanged program. | Codex |
| fill-in-blank | Fill-in-the-blank inputs are filled only when the visible source example uniquely determines the value. | Codex |
| survey-skip | Self-confidence surveys and non-graded questions are not answered; the session moves on. | Codex |
| bounded-retries | Retries are bounded, a failed candidate is never submitted twice, and repeated failure ends the exercise, not the session. | Codex |
| automated-not-mastery | Automated completion never counts as human mastery. | Codex |
| verify-before-cache | A solution is remembered only after platform feedback verified it. | Codex |
| output-match-is-not-a-verdict | Echoed output equal to the exercise's visible expected result is reported as that basis, never as a platform verdict. | APEX |
| single-controller | APEX is the only browser controller; no second client and no QUREO autorun while APEX holds the session. | APEX |
| continuous-until-blocked | Keep solving across exercises and lessons until stopped, nothing is reachable, or a real blocker is recorded with its reason. | APEX |

## Section policy

Every section read is classified before anything is typed (`qureo.ClassifySection`):

| Kind | Action |
| --- | --- |
| `code` | solve, validate, enter, run once, verify |
| `multiple_choice` | choose the visible option, run/verify |
| `readonly_example_run` | press the run control, compare the result area with the exercise's expected output |
| `expected_error_demo` | run the unchanged program; completion is the platform showing the error |
| `fill_in_blank` | fill only from a unique visible source match |
| `survey` | skip and move on |
| `locked` | skip and report the lock |
| `not_exercise` | skip |

## Conflicts resolved during integration

- The original bot drove the browser itself (`scripts/autorun*.mjs`); APEX is the single controller, so those scripts
  are archived as policy reference and their rules are re-implemented against APEX's browser service.
- The original solution memory was keyed by source hashes from the course index; APEX keys it by exercise
  fingerprint, because it reads the statement from the page rather than from a stored course index.
- The original "20-step / 30-minute batch" cap is replaced by APEX's session limits (attempts per exercise, duration,
  cycle pause) plus a no-progress guard, because the stopping condition must not be an arbitrary exercise count.
