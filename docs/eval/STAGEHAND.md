# Stagehand trial — 27 November 2026

## Result

Stagehand 4.5.0 is integrated as an **opt-in** advisor and optional ambiguous-navigation fallback in APEX.
The existing browser controller remains authoritative. No live QUREO course content was changed in this trial.
This is not evidence of general superiority over the existing engine.

## Actual local-model trials

Real Stagehand, isolated Chromium and local `qwen2.5-coder:3b`; no mock model in these trials.
Expected controls and destination URLs were independently authored before running.

| Natural-language objective | Selection and destination | Total time | Known-name baseline |
|---|---|---:|---:|
| Find installation guide, not release notes | Verified | 27.095s | 0.663s |
| Arabic: open loops, not variables | Verified | 48.341s | 1.710s |
| Environment configuration, not account settings | Verified | 12.137s | 0.631s |

**3/3 correct, three model calls**, 1,359 input tokens and 155 output tokens as reported by the SDK.
A separate final-worker smoke test also selected the expected installation link in **9.920s** with the final profile-cleanup code: [final smoke](stagehand-final-smoke.json).
Raw trajectories and exact destination evidence: [stagehand-live.json](stagehand-live.json).
The baseline was supplied the exact accessible name; Stagehand was supplied a natural-language objective.
They are different workloads, not an apples-to-apples intelligence or performance comparison.
Sample size three is insufficient for meaningful p95/p99 or general completion-rate claims.
Startup and teardown of the isolated mirror add substantial latency; ordinary navigation retains the existing fast path.

## Regression evidence for the selected commit

Tests ran against a separate export of the Git index, excluding all pre-existing uncommitted Capy source changes.
Every selected source file was byte-compared with the tested export before committing.

- Browser suite: **138 passed, 0 failed**; real Chromium with mock selectors for deterministic advisor tests.
- New focused advisor tests: **15 passed**, including unknown outcomes, no duplicate clicks, stale/rerendered targets,
  explicit postconditions, assessment/login exclusions, controller lease, queue cancellation and inference cancellation.
- `go test -p 1 -timeout 300s ./...`: passed in the selected snapshot.
- `go test -race -p 1 -timeout 300s ./...`: passed in the selected snapshot.
- Browser TypeScript check: passed in the selected snapshot.
- Python: **26 passed** with Node 22 on PATH.
- Dashboard TypeScript and production build: passed.
- Actual worker hard-timeout trial: `advisor_timeout` in **3.652s** for a 3s budget, **0 newly retained mirror profiles**.

Raw regression output: [browser TAP](stagehand-tests/browser.tap), [Go](stagehand-tests/go.txt),
[race detector](stagehand-tests/race.txt), [Python](stagehand-tests/python.txt),
[worker timeout](stagehand-tests/timeout.json).

## Failures preserved and not hidden

The default Node 26 cannot start on this Mac because `libsimdjson.33.dylib` is missing.
Initial whole-tree Go/Python runs failed, including browser startup and JavaScript execution failures.
Using installed Node 22 fixes those environment-dependent execution failures without changing global installations.

The desktop working tree **with pre-existing uncommitted changes** still fails
`TestQureoSessionSkipsASurveyAndSolvesTheNextExercise`: the session repeatedly skips the same confidence survey
instead of progressing within 40s. The same test passes in the selected clean snapshot. Those other source changes
were not staged, discarded or repaired as part of this feature. Do not describe the full modified desktop tree as green.

Disk availability briefly fell below 300MiB during compilation and recovered after test/build processes completed.
No user files/caches were deleted and no safety threshold was lowered to force tests to run.

## Repository / operational status

Existing local checkpoints `b44ea3b`, `0c02158`, `17d33e2`, `1246efb`, `e7b3144` remain ancestors.
An additional pre-change branch `checkpoint/pre-stagehand-20261127-151124` preserves the starting HEAD.
Pre-change diffs and manifests were backed up under `/private/tmp/apex-stagehand-checkpoint-20261127-151124`.

The initial GitHub push to `geniusa2009-stack/apex-agent` failed with `Repository not found` using the current
configured account. No account switch or credential change was performed. Authentication/access must be corrected
before claiming any upload. The original Downloads backup and learning state files were not modified.

APEX and its automatic QUREO controller remain stopped. The experiment does not enable the existing session
supervisor, which can restart explicitly stopped sessions. See [setup and limitations](../STAGEHAND.md).
