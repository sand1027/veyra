#!/usr/bin/env bash
# Runs veyra-server and the Next.js dashboard together for local
# development, without Docker. Ctrl-C stops both.
#
# Usage: scripts/dev.sh
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

cleanup() {
  echo
  echo "Stopping..."
  [[ -n "${BACKEND_PID:-}" ]] && kill "$BACKEND_PID" 2>/dev/null || true
  [[ -n "${FRONTEND_PID:-}" ]] && kill "$FRONTEND_PID" 2>/dev/null || true
  wait 2>/dev/null || true
}
trap cleanup EXIT INT TERM

echo "Starting veyra-server on :8080 ..."
(cd "$ROOT_DIR" && go run ./cmd/veyra-server) &
BACKEND_PID=$!

if [[ ! -d "$ROOT_DIR/dashboard/nextjs/node_modules" ]]; then
  echo "Installing dashboard dependencies (first run only)..."
  (cd "$ROOT_DIR/dashboard/nextjs" && npm install)
fi

echo "Starting dashboard on :3000 ..."
(cd "$ROOT_DIR/dashboard/nextjs" && VEYRA_API_BASE_URL=http://127.0.0.1:8080 npm run dev) &
FRONTEND_PID=$!

echo
echo "veyra-server: http://localhost:8080/healthz"
echo "dashboard:    http://localhost:3000"
echo "Press Ctrl-C to stop both."

wait
