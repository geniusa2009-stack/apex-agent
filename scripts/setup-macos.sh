#!/usr/bin/env bash
# One-time setup for Apple Silicon macOS. Safe to re-run.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
need() { command -v "$1" >/dev/null || { echo "✗ $1 not found. $2"; exit 1; }; }
[ "$(uname -s)" = "Darwin" ] || echo "! Not macOS: the sandbox will fall back to rlimits only."
command -v brew >/dev/null || echo "! Homebrew not found (https://brew.sh) — install Go/Node yourself if missing."
command -v go >/dev/null || brew install go
command -v node >/dev/null || brew install node@22
need python3 "Install Python 3.11+ (brew install python)."
node -e 'const [a,b]=process.versions.node.split(".").map(Number); if (a<22||(a===22&&b<18)) {console.error("✗ Node >= 22.18 required (TypeScript type stripping)"); process.exit(1)}'
python3 -c 'import sys; assert sys.version_info >= (3,11), "Python >= 3.11 required"'
echo "✓ go $(go version | awk '{print $3}'), node $(node -v), $(python3 --version)"
go mod download
(cd browser-service && npm ci --no-audit --no-fund && npx playwright install chromium)
(cd dashboard && npm ci --no-audit --no-fund && npm run build)
mkdir -p bin data && go build -trimpath -o bin/apexd ./cmd/apexd
[ -f .env ] || cp .env.example .env
if command -v ollama >/dev/null; then
  echo "✓ Ollama found. Recommended local model: ollama pull qwen2.5-coder:3b (or a larger coder model if RAM allows)."
else
  echo "! Ollama not installed (optional): https://ollama.com — without it, configure at least one cloud key in .env."
fi
echo "✓ Setup complete. Start with: make dev   (or install the service: make install-service)"
