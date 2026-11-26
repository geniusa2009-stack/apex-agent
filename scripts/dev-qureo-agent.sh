#!/usr/bin/env bash
# Start APEX as the sole browser controller for an already-authenticated QUREO
# Chromium session.  The existing QUREO autorun must remain stopped while this
# profile is active, otherwise two Playwright clients could race on one tab.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"

if [[ ! -f .env.qureo ]]; then
  cp .env.qureo.example .env.qureo
  echo "Created .env.qureo. Review it, then run this command again."
  exit 0
fi

set -a
[[ -f .env ]] && source .env
source .env.qureo
set +a

if [[ -z "${QUREO_ENGINE_TOKEN:-}" ]]; then
  echo "QUREO_ENGINE_TOKEN is missing: browser control will start, but curriculum evidence tools are disabled." >&2
  echo "Set it to the same local value as QUREO_SERVICE_TOKEN in the QUREO Engine .env, then restart." >&2
fi

if ! curl -fsS --max-time 3 http://127.0.0.1:9222/json/version >/dev/null; then
  echo "QUREO Chromium CDP is not reachable at ${BROWSER_CDP_URL}. Start and sign in to the dedicated browser first." >&2
  exit 1
fi

if curl -fsS --max-time 2 http://127.0.0.1:8092/status >/dev/null; then
  echo "QUREO autorun appears active on :8092. Stop it before using APEX as the browser controller." >&2
  exit 1
fi

[[ -d browser-service/node_modules ]] || (cd browser-service && npm ci --no-audit --no-fund)
[[ -f dashboard/dist/index.html ]] || make dashboard
mkdir -p bin "$APEX_DATA_DIR"
go build -o bin/apexd ./cmd/apexd

pids=()
cleanup() {
  echo
  echo "Stopping QUREO Agent…"
  # Stop in reverse start order: apexd first, so it can hand back the browser lease while the browser service is still
  # running; then the browser service.
  for ((i=${#pids[@]}-1; i>=0; i--)); do
    kill "${pids[$i]}" 2>/dev/null || true
    for _ in $(seq 1 50); do kill -0 "${pids[$i]}" 2>/dev/null || break; sleep 0.1; done
  done
  wait 2>/dev/null || true
}
trap cleanup EXIT INT TERM

(cd browser-service && exec node src/server.ts) &
pids+=("$!")
for _ in $(seq 1 50); do
  curl -fsS --max-time 2 "http://127.0.0.1:${BROWSER_PORT}/v1/health" >/dev/null && break
  sleep 0.2
done
curl -fsS --max-time 2 "http://127.0.0.1:${BROWSER_PORT}/v1/health" >/dev/null

./bin/apexd &
pids+=("$!")
for _ in $(seq 1 50); do
  curl -fsS --max-time 2 "http://${APEX_ADDR}/api/v1/health" >/dev/null && break
  sleep 0.2
done
curl -fsS --max-time 2 "http://${APEX_ADDR}/api/v1/health" >/dev/null

echo "QUREO Agent is ready: http://${APEX_ADDR}"
echo "Use normal visible QUREO controls only; locked lessons and sign-in remain user-owned."
wait
