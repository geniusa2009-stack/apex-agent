#!/usr/bin/env bash
# Install APEX as per-user launchd agents (start at login, restart on crash).
# Usage: scripts/install-launchd.sh [--headless]
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
LA="$HOME/Library/LaunchAgents"
LOGS="$HOME/Library/Logs/apex-agent"
HEADLESS=false; [ "${1:-}" = "--headless" ] && HEADLESS=true
NODE="$(command -v node)"
[ -x "$ROOT/bin/apexd" ] || { echo "Build first: make build"; exit 1; }
[ -n "$NODE" ] || { echo "node not found on PATH"; exit 1; }
mkdir -p "$LA" "$LOGS"
render() {
  sed -e "s|__ROOT__|$ROOT|g" -e "s|__LOGS__|$LOGS|g" -e "s|__NODE__|$NODE|g" -e "s|__HEADLESS__|$HEADLESS|g" \
      -e "s|__PATH__|$(dirname "$NODE"):/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin|g" "$1" > "$2"
  plutil -lint "$2" >/dev/null
}
for svc in browser agent; do
  dst="$LA/com.apex.$svc.plist"
  render "$ROOT/configs/com.apex.$svc.plist.tmpl" "$dst"
  launchctl bootout "gui/$(id -u)/com.apex.$svc" 2>/dev/null || true
  launchctl bootstrap "gui/$(id -u)" "$dst"
  launchctl enable "gui/$(id -u)/com.apex.$svc"
  echo "installed com.apex.$svc → $dst"
done
echo "Logs: $LOGS"
echo "Check: curl -s http://127.0.0.1:7070/api/v1/health"
