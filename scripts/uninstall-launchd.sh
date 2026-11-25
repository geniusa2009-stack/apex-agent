#!/usr/bin/env bash
set -euo pipefail
for svc in agent browser; do
  launchctl bootout "gui/$(id -u)/com.apex.$svc" 2>/dev/null || true
  rm -f "$HOME/Library/LaunchAgents/com.apex.$svc.plist"
  echo "removed com.apex.$svc"
done
