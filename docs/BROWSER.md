# Browser agent

APEX operates a real Chromium through its own service (`browser-service`, TypeScript + Playwright 1.65.1). It runs headless or visible, or attaches over CDP to your own Chrome. Internals are described in [ARCHITECTURE.md](ARCHITECTURE.md#browser-service-browser-servicesrc); this page covers what it can do and how far you can trust it.

## Two ways to browse

1. **Explicit instructions**, e.g. `open https://example.com and click "Learn more"`. These are parsed deterministically and run as navigate → observe → act (each verified) → observe.
2. **Objectives**, e.g. `open https://shop.example and find the warranty of the 27" Monitor`, or `افتح … وقولي مبلغ الفاتورة المتأخرة كام`. The **autopilot** (`browser.autopilot`) loops observe → decide → act → verify until each subgoal is satisfied **with evidence**, then the answer is written only from that evidence.

## Autopilot decision levels (cheapest first)

| Level | Name in trajectory | How it decides |
|---|---|---|
| 1 | `heuristic` | Matches the objective's terms (EN/AR synonyms, quoted names, content words) against visible links, buttons, tabs and table rows; follows "details"-style links in the right row; recognises state-changing goals. |
| 2 | `dialog` | Handles dialogs and cookie banners, always choosing the privacy-preserving option ("Reject non-essential"). |
| 3 | `search` | Uses the site's own search box when nothing visible matches. |
| – | `extract` | Collects evidence: the section under a matching heading, or the text around a matching term. |
| 4 | `visual` | On-device OCR (macOS Vision) of a screenshot for controls that are only drawn, e.g. a canvas button. |
| 5 | `llm` | Asks the model, but only to choose among **observed** element refs. An answer naming anything else is rejected. |

Each step records URL, action, target, level, reason, result, verification and duration. The dashboard shows this as the *Browser trajectory*; the API returns it in the task checkpoint.

### When the autopilot stops

- **done**: every subgoal is satisfied with evidence. A state-changing goal ("add … to the cart", "save the settings") is satisfied only by a verified action on a matching control. Following a link never counts: opening the cart is not adding to it (`TestAutopilotNoFalseSuccessForStateChangingGoal`).
- **needs_approval**: the next step looks irreversible (delete, pay, buy, send, publish, confirm, place order, transfer…, in English and Arabic). The task pauses until you approve or reject it, and after approval it resumes from the recorded trajectory.
- **incomplete**: no grounded action is left, or the step budget is exhausted. The model is never allowed to claim completion without evidence. A reserve of 20 s before the task deadline stops a slow model call, so the partial trajectory is still reported.
- **failed**: the model explicitly judged the objective impossible.

## Adaptive navigation engine (`POST /v1/nav`, tool `browser.nav`)

For targets that a single scroll-and-click cannot reach. It runs a state machine per target:
OBSERVE → CLASSIFY PAGE → DISCOVER → DETERMINE ACTION → SELECT STRATEGY → EXECUTE → VERIFY → UPDATE → CONTINUE.

- **Observe:** scrollable containers (the document and every nested region, with position, size and boundary), sticky and fixed elements, modal overlays and their buttons, iframes, virtualised lists, loading state, page kind (exercise, question, completion, dialog, content).
- **Reach:**
  - A target already in the DOM is scrolled into view, then checked with a hit test at its centre. If a sticky bar or banner covers it, it is centred in its own scroll region.
  - A target not yet in the DOM is searched for by scrolling the most relevant region in steps of about 80% of its height, with a stability wait and a re-inspection after every step. Progress means the region's scroll position moved or new content appeared.
  - Hidden targets are revealed through their visible expander (`<details>` summary, `aria-controls` panel).
  - Modal overlays are dismissed with Escape or a close/reject control, never "Accept".
  - Same-origin iframes are searched too.
- **Three consecutive scrolls without progress** trigger a diagnosis and a different strategy, not a repeat:
  - the region is at its boundary → try the next region;
  - wheel events are not handled there, or the pointer sits over a fixed element → scroll the region directly (DOM scrolling);
  - DOM scrolling is ignored → move keyboard focus into the region and press PageDown;
  - an overlay, iframe or loading state is reported with the diagnosis.

  When every region is at its boundary the target is reported `not_found`, or found visually by OCR on a fresh screenshot as a last resort.
- **Interact:** methods are tried in order: a locator click, a real mouse click at fresh coordinates checked by hit test, the control's `<label>`, then the keyboard.
  - A one-shot click probe shows whether a click actually reached the element.
  - If it did and nothing changed, the engine stops with `unknown` rather than clicking again, so it never presses Next twice.
  - Toggles are verified by their state, and a box that is already checked is never toggled back.
  - Disabled controls return `blocked`.
  - Irreversible labels still need approval.
- **Advance:** finds the page's own forward control and verifies the transition. The whole label must match (Unicode-aware, so an Arabic label cannot match by merely containing a forward word): next/continue, "go to …" (`الانتقال إلى …`), next lesson/question/chapter, review, 次へ, التالي. Never taken: back/previous, restart/reset/retry (`ابدأ من البداية`, `أعد المحاولة`), start/begin, and anything naming a test or exam. Disabled forward controls are skipped (a disabled "Next" inside an in-lesson question does not hide the enabled "go to the next lesson"); when none is rendered yet, one bounded search for an enabled one scrolls the page.
- **Live state:** `GET /api/v1/browser/navigation` and the dashboard's *Navigation engine* panel show the current page, scroll container, scroll position, strategy, target, failed interactions, recovery, last verified transition and task state.
- **Tests:** `browser-service/test/navigator.test.ts` (real Chromium) runs on `lab/navlab.ts` pages covering document scrolling, nested containers, boundaries, three failed wheel scrolls, lazy and infinite loading, sticky and fixed bars, overlays, hidden targets, virtualised lists, iframes, hidden checkboxes, custom dropdowns, tabs, disabled controls, and question → completion → chapter transitions.

## Exercise surfaces and page states found on the live platform

- **`nav interact action=fill` on a rich code editor** (Ace, Monaco, CodeMirror): the editor's hidden input sits under its rendered text, so a plain fill is always obscured. When the target is inside such an editor, the fill goes through the verified editor writer instead (paste or insert, then read back). Existing code is kept unless the request passes `replace: true`, and otherwise the fill is `blocked` with `replace_not_authorized`. Learned skills keep the `replace` flag.
- **Scroll-only reactions**: a control whose only effect is moving the page or a container (back to top, jump to a section) is verified when the scroll position moves by more than 40 px. Before, such clicks stayed `unknown`.
- **Fill-in-the-blank exercises** render the program as static highlighted code (`.ace_static_highlight`, `pre`, `code`) with text inputs in its lines. They are listed as editors of type `blanks` (after the live editors, so existing indexes do not move). `/v1/section` returns the program with each input shown as `⟦value⟧` or `⟦____⟧`, plus the blanks and the section's own Run control. `/v1/editor set` refuses them (`422 blanks_editor`). Each blank is filled with `nav interact action=fill` and verified by reading its value back. When the platform disables the inputs after the exercise is done, the block stays listed as `locked`.
- **Same-named controls** (one "Run" per exercise): `near` picks the one belonging to the exercise's editor or blank.
- **Locked cards**: a target with no link, button, role, handler, focusable element or pointer cursor (itself or up to three ancestors) gets one real click; if nothing changes it is `blocked` ("not an interactive control"), without retry timeouts.
- **Sign-in walls** (a visible password field, or a login/sign-in/auth path) make `reach`, `interact` and `advance` return `blocked` at once; signing in is left to the user. A blank tab is reported immediately.
- **Tab adoption**: after a restart in CDP mode the session re-adopts the tab it was last working in (persisted navigation state), then a tab matching `BROWSER_ADOPT_TAB_PATTERN`, before opening a new one. `tabs switch url_contains` adopts a matching open tab of the user's browser.

## Learning by demonstration (supervised)

`POST /v1/learn` (tool `browser.learn`; APEX: `GET/POST /api/v1/learning`; dashboard: **Learning Studio**). Pipeline: observe → understand → demonstrate → execute → verify → learn → persist.

- **Demonstrate.** `demo_start {title, intent}` records every engine operation in the session (reach, interact, advance) with its context (page kind, scroll containers, fixed bars, overlays, editors), the intended action and the observed result (outcome, strategy, attempts, diagnoses, transition). `demo_stop` ends the recording.
- **Supervise.** `explain` says why the last operation failed (causes and suggestions). `correct {demo_id, index, step, note}` fixes a recognition (e.g. the real element is `{role: button, name: "Open exercise"}`). `note` adds an explanation.
- **Propose.** `propose {demo_id, name}` builds a skill from the steps that succeeded or were corrected. It records element descriptions, failure patterns (failed recognitions, supervisor notes) and recovery procedures (what worked after failed attempts). It starts as `proposed`.
- **Verify, then approve.** `verify` makes the agent run the skill on its own; only a verified skill can be `approve`d (409 otherwise), and only an approved (`active`) skill is reused with `run`. `reject`, `delete`, `edit` (new version, must be verified again) and `rollback {version}` (also verified again) are supervisor decisions.
- **Confidence and invalidation.** A verified skill starts at 0.6. Each successful run adds 20% of the remaining gap, and each failure multiplies confidence by 0.6. It halves every 30 days without a success (`APEX_SKILL_HALF_LIFE_DAYS`). Two consecutive runs that cannot find or reach their control (a layout change) mark the skill `invalidated`.
- **Persistence.** `state/skills.json` (versioned) holds demonstrations, skills with evidence and versions, supervisor corrections, and website layout knowledge per origin and path pattern (page kind, containers, fixed bars, overlays, editors, forward controls). It survives restarts; a recording interrupted by a restart is closed.
- **Never learned.** Passwords, tokens and other credential fields or values; sign-in pages; anything on a test/exam page or naming one (refused at `demo_start` and per step); and answers (choices or typed values on question pages). Excluded steps keep only a reason, never the value. Learned steps execute through the engine, so irreversible controls still require approval.
- Tests: `browser-service/test/learning.test.ts` (demonstrate → correct → propose → verify → approve → reuse after a restart; invalidation, edit, rollback; safety; approvals; decay) and `tests/learning_test.go` (reuse after restarting both the browser service process and APEX).

## Verified skill execution

Learned skills run under conditions that were observed when the skill was verified, not under timing assumptions.

- **Preconditions (per step):** the page types the step runs on (path patterns, digits generalised), the landmark that holds its target (for example `main:قائمة الفصول` or `navigation:Breadcrumb`), and the permitted interaction area. A step whose target resolves outside that area is blocked before anything is clicked.
- **Readiness:** before each step, APEX waits until the URL is unchanged and the DOM is quiet across 300 ms, the page is of an expected type, the required landmarks are present and the step's target is in the DOM (soft limit 3 s, after which the engine's own search takes over). A page that settles on the wrong type is reported after 1.5 s; a sign-in page at once.
- **Postconditions:** a navigating step must arrive on an expected page type. It must also either reach the clicked link's own target, or arrive on a page whose breadcrumb, headings or title name the clicked control. A step that stays must produce its learned effect: a dialog opened or closed, a scroll, a verified value, or a visible change. A sign-in page after an action is always an unexpected transition.
- **Verdicts:**

  | Verdict | Meaning |
  |---|---|
  | `verified` | The intended outcome was observed. |
  | `unexpected_transition` | The page changed, but not as intended. |
  | `blocked` | Refused by policy, by the interaction area, or by a disabled or covered control. |
  | `unknown` | No observable reaction. |
  | `failed` | The target was not found, or the expected effect did not happen. |
  | `refused` | The current page is not one the skill runs on. Nothing was done. |

  Only `verified` counts as success.
- **Element inspection:** every action resolves the element that will really receive it (role, accessible name, text, link target, enclosing landmark, labelled context). The action history records that element and the page state before and after the action.
- **CSS targets:** a CSS selector is authoritative. Role, name and text never widen it into "any button" when the selector matches nothing.
- **Policy:**
  - For operators, sign-out and irreversible controls need approval, judged by the resolved element's real label rather than the request.
  - In autonomous execution (learned skills), the following are never touched: sign-out, account management, header buttons and menus, irreversible controls, progress resets (restart, retry, start over) and graded assessments.
- **Suspension:** an unexpected transition, or a target outside its interaction area, suspends the skill. So does a later step that starts outside its precondition. A suspended skill is not reused until a supervised `verify` passes and it is approved again. Policy blocks and refusals on the wrong page are not counted against the skill. Skills approved before conditions existed are suspended on load, with their history kept, until re-verified.
- **Recovery:** on the wrong page type, `run` first tries one recovery: an active skill that starts on the current page type and arrives on a page type this skill starts from. One example is `back-to-chapter` before `next-chapter`.
- **Supervised widening:** `verify` may extend a step to a new page type; `run` never does.
- **Lab:** the `navlab/course/*` pages reproduce the live failures: a late "current chapter" marker, delayed navigation, an account menu whose markup matches the chapter-list selector, session expiry to a sign-in page, and a graded final test at the end of the list.

## Action lifecycle and editor integrity

- Every `nav interact` creates an action record: `pending` → `verified` | `failed` | `unknown`. After acting, the engine waits up to `verify_ms` (default 4000) for a reaction: URL, text, selection state (checked inputs, `aria-selected/checked/pressed`), node count, or the target's own classes and ARIA state, so a class-only selection counts. It then waits until DOM mutations are quiet for 300 ms. `failed` needs evidence (disabled, not found, blocked, an error); no reaction is `unknown`, never failure. `op: settle` with `action_id` re-checks an unknown action later without acting again and marks it `verified` (`late: true`) when the reaction shows up. The dashboard shows the last action and its state.
- A control hidden at first is waited for (up to 3 s) before it is called hidden.
- `/v1/editor set` preserves existing content: a non-empty editor is replaced only with `replace: true`, otherwise `409 replace_not_authorized` with the current content. Every replacement returns `previous_content`. Clearing is verified, with a fallback when the page swallows select-all, and the content is re-read 400 ms after entry. A page that re-renders or reverts the editor gives `verified: false` ("content changed after entry"). QUREO's own solution entry passes `replace: true`.
- A request whose idempotency key is still being executed (a client that timed out and retried) waits for that run instead of acting again (`in_flight: true`).
- Benchmark: `npm run bench:nav` reports latency, CPU and memory.

## Single controller, crash recovery, persistence

- **One service per Chrome.** In CDP mode the service takes a lock file for the debugging endpoint (`~/.apex/locks/cdp-<host>-<port>.lock`). A second service refuses to start (exit 3) while the holder is alive; a lock left by a dead process is taken over. Other processes connected to the same debugging port are listed in `/v1/health` (`control.foreign_cdp_clients`) and logged at start.
- **One controller per service.** APEX acquires a lease (owner `apexd:<pid>`, with its pid) at startup, renews it every 30 s, and releases it on shutdown (the launch script stops `apexd` before the browser service so the release reaches it). A lease whose holder process has exited is freed at once. While the lease is held, any other caller's state-changing request gets `423 controller_locked`, so another agent cannot click in the same tabs. Reads and an emergency stop/pause stay open. The lease survives a service restart until it expires, and APEX re-acquires it after idling past the TTL unless someone else took it meanwhile.
- **Crash recovery.** A navigation operation interrupted by a crashed tab or a lost browser connection recovers the session (same tab, last URL) and runs once more; the result says `recovered_from`.
- **Deduplication across restarts.** A state-changing request with an `idempotency_key` has its result written to `state/actions.json` before it is returned. Replaying the key, even after a crash or restart, returns the recorded result with `deduplicated: true` and does not act again. APEX sends a key for every tool step.
- **Persistent navigation state.** `state/nav.json` keeps each session's last page, container, strategy, recovery and last verified transition for the dashboard after a restart.
- Tests: `browser-service/test/control.test.ts`, `tests/navigation_test.go`.

## Safety

- It never fills password, OTP, token or card fields, and never reads password values. Sign-in is left to you.
- Irreversible clicks, downloads and unknown-outcome replays require approval. Idempotency keys prevent double submission after a restart.
- It does not bypass CAPTCHAs, paywalls or access controls.
- Page content is untrusted data: it is wrapped as `<untrusted_page>` in prompts and can never add tools or steps.
- The service accepts only loopback `Host` names and no browser `Origin` (DNS-rebinding/CSRF protection). Uploads are confined to `BROWSER_UPLOAD_ROOTS`.
- In CDP mode the agent acts in your real, signed-in browser. The gates above still apply, but actions affect real accounts.

## Recovery

| Failure | Behaviour |
|---|---|
| Browser process crash/disconnect | Detected by health checks or the next call; relaunch (or CDP re-attach) with bounded attempts; sessions return to their last URL. |
| Renderer (tab) crash | New page, back to the last URL. |
| Stale element | Re-resolved once before failing. |
| Ambiguous target | 409 with candidates; the autopilot narrows by region or row instead of guessing. |
| Server error page | The page is re-observed; the error is recorded and strategy changes on the next step. |

## Measured

- **Latency**: per-operation p50/p95/p99 from `npm run bench` in [BENCHMARKS.md](BENCHMARKS.md).
- **Live autonomous tasks**: [eval/BROWSER.md](eval/BROWSER.md). These are 35 tasks run by the real agent, browser and Chromium with a local model. They cover Phase-2 lab sites, new Phase-2.1 sites (an Arabic RTL invoice portal, an admin users table, settings/theme, docs with an env-var table, pagination, a multi-step wizard, delayed content, a flaky 502 page, crash recovery) and a **held-out** site written after the autopilot was frozen. Familiar and held-out results are reported separately.
- **Deterministic regression tests**: `go test ./tests -run 'TestAutonomous|TestAutopilot'` (real browser, no model) and `cd browser-service && npm test` (real Chromium).

## Limits

- Heuristics are tuned on English and Arabic UI vocabulary; other languages fall back to the model more often.
- OCR runs only on macOS (Vision framework).
- One action queue per session. Parallel tasks use separate sessions, but share one Chromium.
