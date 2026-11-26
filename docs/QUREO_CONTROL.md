# QUREO control profile

APEX can operate the dedicated, manually-authenticated QUREO Chromium session
through CDP. This is an **exclusive-controller profile**: the QUREO autorun and
APEX must not control the same tab at the same time.

## Start

1. Open the dedicated Chromium with CDP on `http://127.0.0.1:9222` and sign in
   yourself. Do not give APEX a password, OTP, cookie, or session token.
2. Stop the QUREO autorun (`http://127.0.0.1:8092`) if it is running.
3. From the APEX repository:

```bash
cp .env.qureo.example .env.qureo
./scripts/dev-qureo-agent.sh
```

Before starting, enable the evidence bridge with one long random local token.
Put it as `QUREO_SERVICE_TOKEN` in the QUREO Engine's `.env` and the exact same
value as `QUREO_ENGINE_TOKEN` in APEX's `.env.qureo`. It is a localhost service
credential, not a QUREO account password, cookie, or browser session token.
Keep both files private and never paste this value into chat.

The included helper does this without showing the token:

```bash
./scripts/link-qureo-engine.sh
```

4. Open `http://127.0.0.1:7080` and give the agent a clear goal, for example:

```text
On the current QUREO page, inspect the visible Python exercise. Explain the
required code in Arabic, then enter and run it only if the exact values and
required syntax are visible on the page. Verify the displayed result.
```

## Rules

- The agent may use visible, enabled QUREO controls and user-accessible lessons.
- It may research general Python concepts, but not search for QUREO answer keys.
- It must not bypass locked lessons, access controls, CAPTCHAs, or sign-in.
- It must not auto-approve irreversible actions.
- Browser actions are recorded in the APEX SQLite audit trail. A platform
  completion is not evidence of human learning mastery.
- If the evidence token is absent, APEX starts but the QUREO evidence tools stay
  unavailable; it will not silently use a browser session token as a fallback.

## Return to the QUREO autorun

Stop APEX with `Ctrl+C`, then start or resume the QUREO autorun. Never run both
browser controllers against the same authenticated tab concurrently.
