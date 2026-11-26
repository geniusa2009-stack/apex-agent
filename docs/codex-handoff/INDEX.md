# Codex QUREO bot: original instruction set, preserved

These files are the original Codex-built QUREO bot's instruction and handoff system, copied verbatim from
`~/Documents/Codex/2026-11-25/files-mentioned-by-the-user-qureo/outputs/qureo-intelligence-engine` (snapshot
2026-11-25). They are kept unchanged so the reasoning behind every rule stays auditable. APEX's own unified
doctrine lives in [`../QUREO_DOCTRINE.md`](../QUREO_DOCTRINE.md) and in `internal/qureo/doctrine.go`, which is the
copy the running agent actually follows.

## Which file governs what

| File | Governs |
| --- | --- |
| `original/START_HERE_CLAUDE.md` | Entry point: what the bot is, honest limits, how to run it, development constraints. |
| `original/AGENT_HANDOFF.md` | Architecture ownership (Go core / Node sidecar), hard safety and integrity rules, verification status table. |
| `original/NEXT_AGENT_PROMPT.md` | Behavioural contract for a continuing agent: invariants, priority order, engineering rules, honesty about unverified work. |
| `original/HANDOFF_AR.md` | The same contract in Arabic, including the "never break these rules" list. |
| `original/OPERATIONS.md` | Dedicated browser profile, CDP diagnostics, provider pacing and failure handling. |
| `original/CONTINUATION_PLAN.md` | Acceptance gates and safe sequencing. |
| `original/AUDIT.md` | Recorded findings that shaped the policy (readiness, lock detection, extraction stability). |
| `original/autorun-policy.mjs` | Exercise-state policy: active exercise detection, read-only example runs, expected-error demos, unanswered choices. |
| `original/autorun-exercises.mjs` | Exercise execution: source-copy exercises, visible fill-in-the-blank support, normal run controls, attempt logging. |
| `original/autorun-code-plan.mjs` | Source-supported print transformations and preserve-untouched-lines behaviour. |
| `original/autorun-local-model.mjs` | Local model prompt, syntax-only validation, source-hash-keyed confirmed-solution memory. |

## Integrity

SHA-256 of every preserved file is listed in `MANIFEST.sha256`. Nothing in `original/` may be edited; APEX-side
changes belong in the doctrine and the code that implements it.

## How the original instructions are integrated (and what changed)

- **Preserved unchanged:** the safety and integrity rules, the evidence-first stance, the distinction between
  automated attempts and human mastery, source-grounded solving, bounded retries, and the prohibition on reading
  hidden answers or bypassing locks. They are restated in `internal/qureo/doctrine.go` and enforced by the tools.
- **Conflicts resolved:** the original bot controlled the browser itself through `scripts/autorun*.mjs`. APEX is the
  single browser controller, so those scripts are archived as policy reference only and are **not** run; their rules
  are re-implemented against APEX's browser service (section-scoped reading, section-scoped clicks, one controller).
- **Superseded:** the original local-model memory keyed by source hashes is replaced by APEX's fingerprint-based
  solution memory, because APEX reads the exercise statement rather than a course-source index.
- **Kept from APEX:** platform-output verification (`platform_output_matches_expected`), section scoping, the
  continuous session runtime, and the QUREO engine integration.
