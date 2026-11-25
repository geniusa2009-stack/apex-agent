#!/usr/bin/env bash
# One-command development startup: browser service + Go API (+ dashboard build if missing).
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
[ -f .env ] || { cp .env.example .env; echo "Created .env from .env.example (add API keys if you have them)."; }
[ -d browser-service/node_modules ] || (cd browser-service && npm ci --no-audit --no-fund)
[ -f dashboard/dist/index.html ] || make dashboard
mkdir -p bin data
go build -o bin/apexd ./cmd/apexd

set -a; source .env; set +a
pids=()
cleanup() { echo; echo "Stopping…"; for p in "${pids[@]}"; do kill "$p" 2>/dev/null || true; done; wait 2>/dev/null || true; }
trap cleanup EXIT INT TERM

(cd browser-service && exec node src/server.ts) &
pids+=($!)
for _ in $(seq 1 50); do curl -sf "http://127.0.0.1:${BROWSER_PORT:-7071}/v1/health" >/dev/null && break; sleep 0.2; done

./bin/apexd &
pids+=($!)
for _ in $(seq 1 50); do curl -sf "http://${APEX_ADDR:-127.0.0.1:7070}/api/v1/health" >/dev/null && break; sleep 0.2; done
echo
echo "  APEX dashboard:  http://${APEX_ADDR:-127.0.0.1:7070}"
echo "  API:             http://${APEX_ADDR:-127.0.0.1:7070}/api/v1/health"
echo "  Browser service: http://127.0.0.1:${BROWSER_PORT:-7071}/v1/health"
echo "  Ctrl+C to stop."
wait
