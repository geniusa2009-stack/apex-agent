# Live autonomous-browser benchmark (P2)

Generated 2026-11-26T07:42:46+02:00 from `BROWSER-smoke.json`. Real Go agent → real browser service (Playwright 1.65.1, headless Chromium) → local lab sites; model `qwen2.5-coder:3b` via Ollama (seed 42). The agent receives only the natural-language request; correctness is judged from the final answer and/or server-side lab state.

Groups: **familiar** = Phase-2 lab sites the autopilot was developed against; **new** = sites written for Phase 2.1 and not used to tune the autopilot; **heldout** = TaskTrackr, written after the autopilot was frozen.

| Group | Tasks | Completed | Correct | Unnecessary actions (mean) | Autopilot LLM escalations | Total LLM calls | Recovered failures | Timeouts | p50 s | p95 s |
|---|---:|---:|---:|---:|---:|---:|---:|---:|---:|---:|
| familiar | 1 | 1 | 0 (0%) | 0.00 | 0 | 1 | 0 | 0 | 14.7 | 14.7 |
| new | 1 | 1 | 1 (100%) | 0.00 | 0 | 1 | 0 | 0 | 0.9 | 0.9 |
| heldout | 1 | 0 | 0 (0%) | 0.00 | 0 | 0 | 0 | 0 | 300.0 | 300.0 |
| all | 3 | 2 | 1 (33%) | 0.00 | 0 | 2 | 0 | 0 | 14.7 | 271.5 |

Decision levels across all trajectories: extract=1, heuristic=3

## Per task

| Task | Group | Lang | State | Autopilot | Correct | Steps | Levels | LLM (autopilot/total) | Approval | Seconds | Why not correct |
|---|---|---|---|---|---|---:|---|---|---|---:|---|
| shop_add_cable | familiar | en | completed | done | ❌ | 2 | heuristic:2 | 0/1 | false | 14.7 | state: CB-05 not in [] |
| crash_recovery | new | en | completed | done | ✅ | 2 | extract:1 heuristic:1 | 0/1 | false | 0.9 |  |
| ho_assignee | heldout | en | failed |  | ❌ | 0 |  | 0/0 | false | 300.0 | answer lacks lina; task failed |

Definitions: *unnecessary actions* = unverified/failed steps + revisits of an already-visited URL; *recovered failures* = a failed step followed by a verified one; *LLM escalations* = autopilot decisions that needed the model (Level 5); *total LLM calls* includes the final answer synthesis. Full trajectories are in the JSON file.
