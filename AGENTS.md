# APEX Agent — working instructions

APEX is an autonomous agent that observes a real browser, plans, acts, verifies and records what it did. Read this
file before changing behaviour.

## QUREO mode

`docs/QUREO_DOCTRINE.md` is the instruction system for QUREO mode; `internal/qureo/doctrine.go` is its executable
copy and `internal/agent/qureo.go` puts it in front of every model call. The original Codex bot's instructions are
preserved verbatim in `docs/codex-handoff/original/` — treat them as reference, never edit them.

Non-negotiable rules in that mode:

- APEX is the only browser controller. Never start a second browser client, and never enable the QUREO autorun.
- Use only visibly rendered content and normal controls: no hidden answer fields, cookies, storage or private APIs.
- Never claim success without platform evidence, and keep "output matches the expected result" distinct from a
  platform verdict.
- Automated completion is recorded separately from human mastery.
- Continuous sessions keep going until stopped, exhausted, or genuinely blocked — and a blocker is reported with the
  exact reason.

## Engineering

- Verify with the repository's own checks: `go test ./...`, `cd browser-service && node --test test/browser.test.ts`,
  `npx tsc --noEmit` in `browser-service` and `dashboard`, `npm run build` in `dashboard`.
- Fix the cause, keep tests honest, and never weaken a test to make it pass.
