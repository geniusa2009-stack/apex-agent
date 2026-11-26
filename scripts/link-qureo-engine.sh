#!/usr/bin/env bash
# Configure the shared localhost-only QUREO service token without printing it.
# This never reads browser cookies, QUREO account credentials, or OTPs.
set -euo pipefail

APEX_ROOT="$(cd "$(dirname "$0")/.." && pwd)"
QUREO_ROOT="${QUREO_ENGINE_HOME:-/Users/ahmedibrahim/Documents/Codex/2026-11-25/files-mentioned-by-the-user-qureo/outputs/qureo-intelligence-engine}"
APEX_ENV="$APEX_ROOT/.env.qureo"
QUREO_ENV="$QUREO_ROOT/.env"

if [[ ! -d "$QUREO_ROOT" ]]; then
  echo "QUREO Engine directory was not found: $QUREO_ROOT" >&2
  exit 1
fi
[[ -f "$APEX_ENV" ]] || cp "$APEX_ROOT/.env.qureo.example" "$APEX_ENV"
touch "$QUREO_ENV"

existing="$(sed -n 's/^QUREO_SERVICE_TOKEN=//p' "$QUREO_ENV" | tail -n 1)"
if [[ -n "$existing" && ${#existing} -lt 32 ]]; then
  echo "Existing QUREO_SERVICE_TOKEN is too short; refusing to use it." >&2
  exit 1
fi
token="$existing"
if [[ -z "$token" ]]; then
  token="$(openssl rand -hex 32)"
fi

replace_secret() {
  local file="$1" key="$2" value="$3" tmp
  tmp="$(mktemp)"
  grep -vE "^${key}=" "$file" > "$tmp" || true
  printf '%s=%s\n' "$key" "$value" >> "$tmp"
  chmod 600 "$tmp"
  mv "$tmp" "$file"
}

replace_secret "$QUREO_ENV" "QUREO_SERVICE_TOKEN" "$token"
replace_secret "$APEX_ENV" "QUREO_ENGINE_TOKEN" "$token"
unset token existing

echo "QUREO evidence bridge configured locally. Restart the QUREO Engine and APEX Agent."
