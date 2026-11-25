#!/usr/bin/env bash
# LIVE smoke tests against real providers. Each provider is tested only if configured; nothing is mocked.
set -uo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
[ -f .env ] && { set -a; source .env; set +a; }
go test -count=1 -tags live -run 'TestLive' -v ./tests/live/ 2>&1 | grep -E '^(=== RUN|--- |\s+live_test|PASS|FAIL|ok)' 
